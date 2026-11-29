package service

import (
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
