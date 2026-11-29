package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/portforward"
)

const (
	portForwardInterval = 20 * time.Second
	portForwardTimeout  = 60 * time.Second
)

// ListPortForwards 返回全部持久化的端口转发规则。
func (s *HyperVService) ListPortForwards() []portforward.Rule {
	return s.forwardStore.List()
}

// GetPortForwardStatuses 返回端口转发规则的运行状态，按规则 ID 索引。
func (s *HyperVService) GetPortForwardStatuses() map[string]portforward.Status {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	result := make(map[string]portforward.Status, len(s.forwardStatuses))
	for id, status := range s.forwardStatuses {
		result[id] = status
	}
	return result
}

// ReconcilePortForwards 立即重新解析虚拟机 IP 并更新宿主机端口转发。
func (s *HyperVService) ReconcilePortForwards() map[string]portforward.Status {
	s.reconcilePortForwards(context.Background(), false)
	return s.GetPortForwardStatuses()
}

// SavePortForward 新增或更新一条端口转发规则，并立即尝试生效。
func (s *HyperVService) SavePortForward(rule portforward.Rule) ([]portforward.Rule, error) {
	s.forwardSaveMu.Lock()
	defer s.forwardSaveMu.Unlock()

	rules := s.forwardStore.List()
	rule = portforward.Normalize(rule)
	now := portforward.Now()

	var previous *portforward.Rule
	if rule.ID == "" {
		rule.ID = portforward.NewID()
		rule.CreatedAt = now
	} else {
		for i := range rules {
			if rules[i].ID == rule.ID {
				copied := rules[i]
				previous = &copied
				break
			}
		}
		if previous == nil {
			return nil, errors.New("端口转发规则不存在，可能已被删除")
		}
		rule.CreatedAt = previous.CreatedAt
	}
	rule.UpdatedAt = now
	if rule.Name == "" {
		if rule.VMName != "" {
			rule.Name = rule.VMName
		} else {
			rule.Name = rule.InternalIPAddress
		}
	}

	next := make([]portforward.Rule, 0, len(rules)+1)
	replaced := false
	for _, item := range rules {
		if item.ID == rule.ID {
			next = append(next, rule)
			replaced = true
			continue
		}
		next = append(next, item)
	}
	if !replaced {
		next = append(next, rule)
	}
	if err := portforward.Validate(next); err != nil {
		return nil, err
	}
	if webPort := s.settings.Get().Web.Port; webPort > 0 && rule.ExternalPort == webPort {
		return nil, fmt.Errorf("宿主机端口 %d 保留给网页服务端，请换一个端口", rule.ExternalPort)
	}
	if err := s.forwardStore.Put(next); err != nil {
		return nil, err
	}

	// 端口或启用状态变化时，先清掉旧端口，避免留下指向旧目标的规则。
	if previous != nil && (previous.ExternalPort != rule.ExternalPort || (previous.Enabled && !rule.Enabled)) {
		s.removePortForwardPort(previous.ExternalPort)
	}
	s.reconcilePortForwards(context.Background(), true)
	return s.forwardStore.List(), nil
}

// RemovePortForward 删除一条端口转发规则，并清理对应的宿主机端口。
func (s *HyperVService) RemovePortForward(id string) ([]portforward.Rule, error) {
	s.forwardSaveMu.Lock()
	defer s.forwardSaveMu.Unlock()

	id = strings.TrimSpace(id)
	rules := s.forwardStore.List()
	next := make([]portforward.Rule, 0, len(rules))
	var removed *portforward.Rule
	for _, rule := range rules {
		if rule.ID == id {
			copied := rule
			removed = &copied
			continue
		}
		next = append(next, rule)
	}
	if removed == nil {
		return nil, errors.New("端口转发规则不存在")
	}
	if err := s.forwardStore.Put(next); err != nil {
		return nil, err
	}
	if removed.Enabled {
		s.removePortForwardPort(removed.ExternalPort)
	}
	s.reconcilePortForwards(context.Background(), false)
	return s.forwardStore.List(), nil
}

// RestartPortForward 强制重新写入一条端口转发（用于外部改动后恢复）。
func (s *HyperVService) RestartPortForward(id string) ([]portforward.Rule, error) {
	id = strings.TrimSpace(id)
	found := false
	for _, rule := range s.forwardStore.List() {
		if rule.ID == id && rule.Enabled {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("端口转发规则不存在或未启用")
	}
	s.reconcilePortForwards(context.Background(), true)
	return s.forwardStore.List(), nil
}

func (s *HyperVService) startPortForwardWatcher() {
	ctx, cancel := context.WithCancel(context.Background())
	s.forwardCancel = cancel
	s.forwardWG.Add(1)
	go func() {
		defer s.forwardWG.Done()
		s.reconcilePortForwards(ctx, false)
		ticker := time.NewTicker(portForwardInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.reconcilePortForwards(ctx, false)
			}
		}
	}()
}

func (s *HyperVService) stopPortForwardWatcher() {
	if s.forwardCancel != nil {
		s.forwardCancel()
	}
	s.forwardWG.Wait()
}

// reconcilePortForwards 读取虚拟机当前 IP，与 portproxy 现有规则对比，
// 仅在目标 IP、端口或启用状态变化时写入，避免每轮都重启 netsh。
func (s *HyperVService) reconcilePortForwards(parent context.Context, force bool) {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()

	rules := s.forwardStore.List()
	if len(rules) == 0 {
		s.forwardStatuses = map[string]portforward.Status{}
		return
	}

	ctx, cancel := context.WithTimeout(parent, portForwardTimeout)
	defer cancel()
	client := s.currentClient()
	now := portforward.Now()

	// 只有绑定虚拟机的启用规则才需要读取虚拟机列表；读取失败时
	// 固定 IP 规则仍然应该继续生效。
	var vms []hyperv.VM
	var vmErr error
	for _, rule := range rules {
		if rule.Enabled && strings.TrimSpace(rule.VMName) != "" {
			vms, vmErr = client.ListVMSummaries(ctx)
			break
		}
	}

	current, listErr := client.ListPortProxyRules(ctx)
	plan := planPortForwards(rules, vms, vmErr, current, listErr, force, now, s.settings.Get().Web.Port)
	if len(plan.apply) > 0 || len(plan.removePorts) > 0 {
		if err := client.ApplyPortProxyRules(ctx, hyperv.ApplyPortProxyRequest{
			Rules:       plan.apply,
			RemovePorts: plan.removePorts,
		}); err != nil {
			message := err.Error()
			for _, request := range plan.apply {
				for _, rule := range rules {
					if rule.ExternalPort != request.ExternalPort {
						continue
					}
					plan.statuses[rule.ID] = portforward.Status{
						State:     portforward.StateError,
						TargetIP:  request.InternalIPAddress,
						Message:   message,
						UpdatedAt: now,
					}
				}
			}
		}
	}
	s.forwardStatuses = plan.statuses
}

// portForwardPlan 是一轮对账的计算结果，独立出来便于测试。
type portForwardPlan struct {
	statuses    map[string]portforward.Status
	apply       []hyperv.PortProxyRuleRequest
	removePorts []int
}

// planPortForwards 对比规则、虚拟机与宿主机现有映射，算出要写入和要清理的端口。
// 关键点：所有规则的宿主机端口都视为本应用管理的端口，停用、等待中、
// 目标失效或规则已删除时，对应旧映射会被清理，避免端口继续指向旧 IP。
func planPortForwards(
	rules []portforward.Rule,
	vms []hyperv.VM,
	vmErr error,
	current []hyperv.PortProxyRule,
	listErr error,
	force bool,
	now string,
	reservedPort int,
) portForwardPlan {
	plan := portForwardPlan{statuses: make(map[string]portforward.Status, len(rules))}

	managed := make(map[int]bool, len(rules))
	for _, rule := range rules {
		managed[rule.ExternalPort] = true
	}

	if listErr != nil {
		for _, rule := range rules {
			if !rule.Enabled {
				continue
			}
			plan.statuses[rule.ID] = portforward.Status{
				State:     portforward.StateError,
				Message:   "无法读取宿主机端口转发：" + listErr.Error(),
				UpdatedAt: now,
			}
		}
		return plan
	}

	currentByPort := make(map[int]hyperv.PortProxyRule, len(current))
	for _, item := range current {
		currentByPort[item.ExternalPort] = item
	}

	desired := make(map[int]bool, len(rules))
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if reservedPort > 0 && rule.ExternalPort == reservedPort {
			plan.statuses[rule.ID] = portforward.Status{
				State:     portforward.StateError,
				Message:   fmt.Sprintf("宿主机端口 %d 保留给网页服务端，请换一个端口", reservedPort),
				UpdatedAt: now,
			}
			continue
		}
		var targetIP, vmState, message, state string
		if strings.TrimSpace(rule.VMName) != "" && vmErr != nil {
			message = "无法读取虚拟机列表：" + vmErr.Error()
			state = portforward.StateError
		} else {
			targetIP, vmState, message, state = resolvePortForwardTarget(rule, vms)
		}
		if targetIP == "" {
			plan.statuses[rule.ID] = portforward.Status{
				State:     state,
				VMState:   vmState,
				Message:   message,
				UpdatedAt: now,
			}
			continue
		}
		desired[rule.ExternalPort] = true
		existing, exists := currentByPort[rule.ExternalPort]
		if !force && exists &&
			existing.ExternalIPAddress == "0.0.0.0" &&
			existing.InternalIPAddress == targetIP &&
			existing.InternalPort == rule.InternalPort {
			plan.statuses[rule.ID] = portforward.Status{
				State:     portforward.StateApplied,
				TargetIP:  targetIP,
				VMState:   vmState,
				UpdatedAt: now,
			}
			continue
		}
		plan.apply = append(plan.apply, hyperv.PortProxyRuleRequest{
			Protocol:          "TCP",
			ExternalPort:      rule.ExternalPort,
			InternalIPAddress: targetIP,
			InternalPort:      rule.InternalPort,
		})
		plan.statuses[rule.ID] = portforward.Status{
			State:     portforward.StateApplied,
			TargetIP:  targetIP,
			VMState:   vmState,
			UpdatedAt: now,
		}
	}

	seenPorts := map[int]bool{}
	for _, item := range current {
		if !managed[item.ExternalPort] || desired[item.ExternalPort] || seenPorts[item.ExternalPort] {
			continue
		}
		seenPorts[item.ExternalPort] = true
		plan.removePorts = append(plan.removePorts, item.ExternalPort)
	}
	return plan
}

// resolvePortForwardTarget 返回规则当前应该使用的目标 IP。
func resolvePortForwardTarget(rule portforward.Rule, vms []hyperv.VM) (ip string, vmState string, message string, state string) {
	if strings.TrimSpace(rule.VMName) == "" {
		return rule.InternalIPAddress, "", "", portforward.StateApplied
	}
	for _, vm := range vms {
		if !strings.EqualFold(vm.Name, rule.VMName) {
			continue
		}
		vmState = vm.State
		if vm.State != "Running" && vm.State != "Paused" && vm.State != "Saved" {
			return "", vmState, "虚拟机当前未运行（" + vm.State + "），启动并获取 IP 后会自动恢复转发", portforward.StateWaiting
		}
		candidates := collectVMIPv4ForNetwork(vm, rule.NetworkName)
		if len(candidates) == 0 {
			if strings.TrimSpace(rule.NetworkName) != "" {
				return "", vmState, "虚拟机正在运行，但网卡「" + rule.NetworkName + "」暂时没有 IPv4 地址", portforward.StateWaiting
			}
			return "", vmState, "虚拟机正在运行，但暂时没有获取到 IPv4 地址，请检查集成服务或虚拟机内网络", portforward.StateWaiting
		}
		return candidates[0], vmState, "", portforward.StateApplied
	}
	return "", "", "找不到虚拟机：" + rule.VMName, portforward.StateError
}

// collectVMIPv4ForNetwork 按虚拟交换机筛选网卡，未指定时退化为全部网卡。
func collectVMIPv4ForNetwork(vm hyperv.VM, network string) []string {
	network = strings.TrimSpace(network)
	if network == "" {
		return collectVMIPv4(vm)
	}
	filtered := vm
	filtered.Networks = nil
	for _, adapter := range vm.Networks {
		if strings.EqualFold(strings.TrimSpace(adapter.SwitchName), network) {
			filtered.Networks = append(filtered.Networks, adapter)
		}
	}
	return collectVMIPv4(filtered)
}

// collectVMIPv4 汇总虚拟机内的 IPv4，优先返回私有地址。
func collectVMIPv4(vm hyperv.VM) []string {
	seen := map[string]bool{}
	private := make([]string, 0, 2)
	other := make([]string, 0, 2)
	for _, adapter := range vm.Networks {
		for _, raw := range adapter.IPAddresses {
			ip := net.ParseIP(strings.TrimSpace(raw)).To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
				continue
			}
			text := ip.String()
			if seen[text] {
				continue
			}
			seen[text] = true
			if ip.IsPrivate() {
				private = append(private, text)
			} else {
				other = append(other, text)
			}
		}
	}
	return append(private, other...)
}

// removePortForwardPort 尽力删除宿主机上的 portproxy 规则。
func (s *HyperVService) removePortForwardPort(port int) {
	if port < 1 || port > 65535 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.currentClient().ApplyPortProxyRules(ctx, hyperv.ApplyPortProxyRequest{RemovePorts: []int{port}}); err != nil {
		applog.Warn("清理端口转发 %d 失败: %v", port, err)
	}
}
