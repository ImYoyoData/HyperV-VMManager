package hyperv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVMRoot(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{`D:\VMs\VM1\Virtual Machines\GUID.vmcx`, `D:\VMs\VM1`},
		{`D:\VMs\VM1\GUID.vmcx`, `D:\VMs\VM1`},
	}
	for _, testCase := range cases {
		if got := VMRoot(testCase.path); got != testCase.want {
			t.Fatalf("VMRoot(%q) = %q，期望 %q", testCase.path, got, testCase.want)
		}
	}

	// Path 本身就是虚拟机目录时直接返回该目录。
	dir := filepath.Join(t.TempDir(), "VM2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := VMRoot(dir); got != dir {
		t.Fatalf("VMRoot(%q) = %q，期望目录本身", dir, got)
	}
	if got := VMRoot("   "); got != "" {
		t.Fatalf("空路径应返回空字符串，实际 %q", got)
	}
}

func TestIsPathInside(t *testing.T) {
	cases := []struct {
		child string
		root  string
		want  bool
	}{
		{`D:\VMs\VM1`, `D:\VMs\VM1`, true},
		{`D:\VMs\VM1\Virtual Machines`, `D:\VMs\VM1`, true},
		{`D:\VMs\VM1`, `D:\VMs`, true},
		{`D:\VMs`, `D:\VMs\VM1`, false},
		{`D:\VMs\VM10`, `D:\VMs\VM1`, false},
	}
	for _, testCase := range cases {
		if got := isPathInside(testCase.child, testCase.root); got != testCase.want {
			t.Fatalf("isPathInside(%q, %q) = %v，期望 %v", testCase.child, testCase.root, got, testCase.want)
		}
	}
}

func TestValidateCloneTarget(t *testing.T) {
	source := `D:\VMs\VM1\Virtual Machines\GUID.vmcx`
	for _, target := range []string{`D:\VMs\VM1`, `D:\VMs\VM1\sub`} {
		if err := ValidateCloneTarget(source, target); err == nil {
			t.Fatalf("目标目录 %q 位于源机内部，应被拒绝", target)
		}
	}
	for _, target := range []string{`D:\VMs`, `D:\VMs\VM2`} {
		if err := ValidateCloneTarget(source, target); err != nil {
			t.Fatalf("目标目录 %q 应允许: %v", target, err)
		}
	}
}
