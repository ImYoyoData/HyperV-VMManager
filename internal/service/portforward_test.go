package service

import (
	"errors"
	"testing"

	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/portforward"
)

func TestResolvePortForwardTargetByVM(t *testing.T) {
	vms := []hyperv.VM{
		{
			Name:  "vm-win11",
			State: "Running",
			Networks: []hyperv.NetworkAdapter{
				{IPAddresses: []string{"169.254.10.2", "fe80::1", "192.168.100.12"}},
				{IPAddresses: []string{"192.168.100.12", "10.10.10.2"}},
			},
		},
	}
	rule := portforward.Rule{VMName: "VM-WIN11"}
	ip, vmState, message, state := resolvePortForwardTarget(rule, vms)
	if ip != "192.168.100.12" {
		t.Fatalf("应优先返回私有 IPv4，实际 %q", ip)
	}
	if vmState != "Running" || state != portforward.StateApplied || message != "" {
		t.Fatalf("运行中的虚拟机应直接生效: %q %q %q", vmState, state, message)
	}
}

func TestResolvePortForwardTargetWaitsForStoppedVM(t *testing.T) {
	vms := []hyperv.VM{{Name: "vm1", State: "Off"}}
	_, vmState, message, state := resolvePortForwardTarget(portforward.Rule{VMName: "vm1"}, vms)
	if state != portforward.StateWaiting || vmState != "Off" || message == "" {
		t.Fatalf("关机虚拟机应返回等待状态: %q %q %q", vmState, state, message)
	}
}

func TestResolvePortForwardTargetMissingVM(t *testing.T) {
	_, _, _, state := resolvePortForwardTarget(portforward.Rule{VMName: "missing"}, nil)
	if state != portforward.StateError {
		t.Fatalf("找不到虚拟机应返回错误状态，实际 %q", state)
	}
}

func TestResolvePortForwardTargetFixedIP(t *testing.T) {
	ip, vmState, message, state := resolvePortForwardTarget(portforward.Rule{InternalIPAddress: "10.0.0.5"}, nil)
	if ip != "10.0.0.5" || vmState != "" || message != "" || state != portforward.StateApplied {
		t.Fatalf("固定 IP 规则应直接生效: %q %q %q %q", ip, vmState, message, state)
	}
}

func TestPlanPortForwardsCleansDisabledRuleMapping(t *testing.T) {
	rules := []portforward.Rule{{ID: "a", Name: "rdp", Enabled: false, VMName: "vm1", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389}}
	current := []hyperv.PortProxyRule{{Protocol: "TCP", ExternalIPAddress: "0.0.0.0", ExternalPort: 13389, InternalIPAddress: "192.168.100.2", InternalPort: 3389}}
	plan := planPortForwards(rules, nil, nil, current, nil, false, "now", 0)
	if len(plan.apply) != 0 {
		t.Fatalf("停用规则不应写入映射: %+v", plan.apply)
	}
	if len(plan.removePorts) != 1 || plan.removePorts[0] != 13389 {
		t.Fatalf("停用规则应清理旧映射，实际 %v", plan.removePorts)
	}
}

func TestPlanPortForwardsCleansWaitingVMMapping(t *testing.T) {
	rules := []portforward.Rule{{ID: "a", Name: "rdp", Enabled: true, VMName: "vm1", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389}}
	vms := []hyperv.VM{{Name: "vm1", State: "Off"}}
	current := []hyperv.PortProxyRule{{Protocol: "TCP", ExternalIPAddress: "0.0.0.0", ExternalPort: 13389, InternalIPAddress: "192.168.100.2", InternalPort: 3389}}
	plan := planPortForwards(rules, vms, nil, current, nil, false, "now", 0)
	if len(plan.removePorts) != 1 || plan.removePorts[0] != 13389 {
		t.Fatalf("虚拟机未运行时应清理旧映射，实际 %v", plan.removePorts)
	}
	if plan.statuses["a"].State != portforward.StateWaiting {
		t.Fatalf("状态应为 waiting，实际 %q", plan.statuses["a"].State)
	}
}

func TestPlanPortForwardsReappliesNonDefaultListenAddress(t *testing.T) {
	rules := []portforward.Rule{{ID: "a", Name: "rdp", Enabled: true, InternalIPAddress: "10.0.0.5", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389}}
	current := []hyperv.PortProxyRule{{Protocol: "TCP", ExternalIPAddress: "127.0.0.1", ExternalPort: 13389, InternalIPAddress: "10.0.0.5", InternalPort: 3389}}
	plan := planPortForwards(rules, nil, nil, current, nil, false, "now", 0)
	if len(plan.apply) != 1 || plan.apply[0].ExternalPort != 13389 {
		t.Fatalf("非 0.0.0.0 的旧映射应重写，实际 %+v", plan.apply)
	}
}

func TestPlanPortForwardsKeepsFixedRuleWhenVMListFails(t *testing.T) {
	rules := []portforward.Rule{
		{ID: "fixed", Name: "web", Enabled: true, InternalIPAddress: "10.0.0.6", Protocol: "TCP", ExternalPort: 18080, InternalPort: 80},
		{ID: "vm", Name: "rdp", Enabled: true, VMName: "vm1", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389},
	}
	plan := planPortForwards(rules, nil, errors.New("boom"), nil, nil, false, "now", 0)
	if len(plan.apply) != 1 || plan.apply[0].ExternalPort != 18080 {
		t.Fatalf("固定 IP 规则应继续生效，实际 %+v", plan.apply)
	}
	if plan.statuses["vm"].State != portforward.StateError {
		t.Fatalf("绑定虚拟机的规则应报错，实际 %q", plan.statuses["vm"].State)
	}
}

func TestPlanPortForwardsNoopWhenMappingMatches(t *testing.T) {
	rules := []portforward.Rule{{ID: "a", Name: "rdp", Enabled: true, InternalIPAddress: "10.0.0.5", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389}}
	current := []hyperv.PortProxyRule{{Protocol: "TCP", ExternalIPAddress: "0.0.0.0", ExternalPort: 13389, InternalIPAddress: "10.0.0.5", InternalPort: 3389}}
	plan := planPortForwards(rules, nil, nil, current, nil, false, "now", 0)
	if len(plan.apply) != 0 || len(plan.removePorts) != 0 {
		t.Fatalf("映射一致时不应改动: apply=%v remove=%v", plan.apply, plan.removePorts)
	}
	if plan.statuses["a"].State != portforward.StateApplied {
		t.Fatalf("状态应为 applied，实际 %q", plan.statuses["a"].State)
	}
}

func TestResolvePortForwardTargetFollowsSelectedNetwork(t *testing.T) {
	vms := []hyperv.VM{{
		Name:  "vm1",
		State: "Running",
		Networks: []hyperv.NetworkAdapter{
			{SwitchName: "External-Bridge", IPAddresses: []string{"192.168.31.42"}},
			{SwitchName: "NAT-Internal", IPAddresses: []string{"192.168.100.12"}},
		},
	}}
	ip, _, _, state := resolvePortForwardTarget(portforward.Rule{VMName: "vm1", NetworkName: "nat-internal"}, vms)
	if ip != "192.168.100.12" || state != portforward.StateApplied {
		t.Fatalf("应按指定网卡选择 IP，实际 ip=%q state=%q", ip, state)
	}
}

func TestResolvePortForwardTargetWaitsForMissingNetwork(t *testing.T) {
	vms := []hyperv.VM{{
		Name:  "vm1",
		State: "Running",
		Networks: []hyperv.NetworkAdapter{
			{SwitchName: "External-Bridge", IPAddresses: []string{"192.168.31.42"}},
		},
	}}
	_, _, message, state := resolvePortForwardTarget(portforward.Rule{VMName: "vm1", NetworkName: "NAT-Internal"}, vms)
	if state != portforward.StateWaiting || message == "" {
		t.Fatalf("指定网卡没有 IP 时应在等待状态，实际 state=%q message=%q", state, message)
	}
}

func TestPlanPortForwardsCleansReservedWebPort(t *testing.T) {
	rules := []portforward.Rule{{ID: "web", Name: "web", Enabled: true, InternalIPAddress: "10.0.0.6", Protocol: "TCP", ExternalPort: 17890, InternalPort: 80}}
	current := []hyperv.PortProxyRule{{Protocol: "TCP", ExternalIPAddress: "0.0.0.0", ExternalPort: 17890, InternalIPAddress: "10.0.0.6", InternalPort: 80}}
	plan := planPortForwards(rules, nil, nil, current, nil, false, "now", 17890)
	if len(plan.apply) != 0 {
		t.Fatalf("保留端口不应写入映射: %+v", plan.apply)
	}
	if len(plan.removePorts) != 1 || plan.removePorts[0] != 17890 {
		t.Fatalf("保留端口的旧映射应被清理，实际 %v", plan.removePorts)
	}
	if plan.statuses["web"].State != portforward.StateError {
		t.Fatalf("保留端口应报错，实际 %q", plan.statuses["web"].State)
	}
}
