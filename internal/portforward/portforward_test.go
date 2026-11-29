package portforward

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeBindsVMRule(t *testing.T) {
	rule := Normalize(Rule{
		ID:                " pf-1 ",
		Name:              " RDP ",
		VMName:            " vm-win11 ",
		NetworkName:       " NAT-Internal ",
		InternalIPAddress: "192.168.100.2",
		Protocol:          " tcp ",
		ExternalPort:      13389,
		InternalPort:      3389,
	})
	if rule.Protocol != "TCP" {
		t.Fatalf("协议应统一为 TCP，实际 %q", rule.Protocol)
	}
	if rule.VMName != "vm-win11" || rule.NetworkName != "NAT-Internal" || rule.Name != "RDP" || rule.ID != "pf-1" {
		t.Fatalf("字段未清理: %+v", rule)
	}
	if rule.InternalIPAddress != "" {
		t.Fatalf("绑定虚拟机时应忽略固定 IP，实际 %q", rule.InternalIPAddress)
	}
}

func TestValidateRejectsDuplicateExternalPort(t *testing.T) {
	rules := []Rule{
		{ID: "a", Name: "RDP", Enabled: true, VMName: "vm1", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389},
		{ID: "b", Name: "SSH", Enabled: true, InternalIPAddress: "192.168.100.3", Protocol: "TCP", ExternalPort: 13389, InternalPort: 22},
	}
	if err := Validate(rules); err == nil {
		t.Fatal("重复的宿主机端口应被拒绝")
	}
}

func TestValidateAllowsDisabledRule(t *testing.T) {
	rules := []Rule{
		{ID: "a", Name: "RDP", Enabled: false, VMName: "vm1", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389},
	}
	// 停用的规则同样要求目标与端口合法，避免启用后才发现问题。
	if err := Validate(rules); err != nil {
		t.Fatalf("停用规则应通过校验: %v", err)
	}
}

func TestValidateRequiresTarget(t *testing.T) {
	rules := []Rule{
		{ID: "a", Name: "bad", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389},
	}
	if err := Validate(rules); err == nil {
		t.Fatal("没有虚拟机也没有目标 IP 的规则应被拒绝")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portforwards.json")
	store := NewStore(path)
	rules := []Rule{{ID: "pf-1", Name: "RDP", Enabled: true, VMName: "vm1", Protocol: "TCP", ExternalPort: 13389, InternalPort: 3389}}
	if err := store.Put(rules); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("规则文件未生成: %v", err)
	}
	reloaded := NewStore(path)
	got := reloaded.List()
	if len(got) != 1 || got[0].ID != "pf-1" || got[0].ExternalPort != 13389 {
		t.Fatalf("重新读取规则错误: %+v", got)
	}
}
