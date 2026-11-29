package service

import (
	"context"
	"errors"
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
	statuses := make(map[string]portforward.Status, len(rules))
	enabled := make([]portforward.Rule, 0, len(rules))
	for _, rule := range rules {
		if rule.Enabled {
			enabled = append(enabled, rule)
		}
	}
	if len(enabled) == 0 {
		s.forwardStatuses = statuses
		return
	}

	ctx, cancel := context.WithTimeout(parent, portForwardTimeout)
	defer cancel()
	client := s.currentClient()
	now := portforward.Now()

	needVMs := false
	for _, rule := range enabled {
		if strings.TrimSpace(rule.VMName) != "" {
			needVMs = true
			break
		}
	}
	var vms []hyperv.VM
	if needVMs {
		var vmErr error
		vms, vmErr = client.ListVMSummaries(ctx)
		if vmErr != nil {
			message := "无法读取虚拟机列表：" + vmErr.Error()
			for _, rule := range enabled {
				statuses[rule.ID] = portforward.Status{State: portforward.StateError, Message: message, UpdatedAt: now}
			}
			s.forwardStatuses = statuses
			return
		}
	}
	current, err := client.ListPortProxyRules(ctx)
	if err != nil {
		message := "无法读取宿主机端口转发：" + err.Error()
		for _, rule := range enabled {
			statuses[rule.ID] = portforward.Status{State: portforward.StateError, Message: message, UpdatedAt: now}
		}
		s.forwardStatuses = statuses
		return
	}
	currentByPort := make(map[int]hyperv.PortProxyRule, len(current))
	for _, item := range current {
		currentByPort[item.ExternalPort] = item
	}

	apply := make([]hyperv.PortProxyRuleRequest, 0, len(enabled))
	removePorts := make([]int, 0)
	for _, rule := range enabled {
		targetIP, vmState, message, state := resolvePortForwardTarget(rule, vms)
		if targetIP == "" {
			statuses[rule.ID] = portforward.Status{
				State:     state,
				VMState:   vmState,
				Message:   message,
				UpdatedAt: now,
			}
			// 目标不可用时移除旧映射，避免端口继续指向可能已被
			// 重新分配给其他机器的旧 IP。
			if _, exists := currentByPort[rule.ExternalPort]; exists {
				removePorts = append(removePorts, rule.ExternalPort)
			}
			continue
		}
		existing, exists := currentByPort[rule.ExternalPort]
		if !force && exists && existing.InternalIPAddress == targetIP && existing.InternalPort == rule.InternalPort {
			statuses[rule.ID] = portforward.Status{
				State:     portforward.StateApplied,
				TargetIP:  targetIP,
				VMState:   vmState,
				UpdatedAt: now,
			}
			continue
		}
		apply = append(apply, hyperv.PortProxyRuleRequest{
			Protocol:          "TCP",
			ExternalPort:      rule.ExternalPort,
			InternalIPAddress: targetIP,
			InternalPort:      rule.InternalPort,
		})
		statuses[rule.ID] = portforward.Status{
			State:     portforward.StateApplied,
			TargetIP:  targetIP,
			VMState:   vmState,
			UpdatedAt: now,
		}
	}

	if len(apply) > 0 || len(removePorts) > 0 {
		if err := client.ApplyPortProxyRules(ctx, hyperv.ApplyPortProxyRequest{Rules: apply, RemovePorts: removePorts}); err != nil {
			message := err.Error()
			for _, request := range apply {
				for _, rule := range enabled {
					if rule.ExternalPort != request.ExternalPort {
						continue
					}
					statuses[rule.ID] = portforward.Status{
						State:     portforward.StateError,
						TargetIP:  request.InternalIPAddress,
						Message:   message,
						UpdatedAt: now,
					}
				}
			}
		}
	}
	s.forwardStatuses = statuses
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
		candidates := collectVMIPv4(vm)
		if len(candidates) == 0 {
			return "", vmState, "虚拟机正在运行，但暂时没有获取到 IPv4 地址，请检查集成服务或虚拟机内网络", portforward.StateWaiting
		}
		return candidates[0], vmState, "", portforward.StateApplied
	}
	return "", "", "找不到虚拟机：" + rule.VMName, portforward.StateError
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
