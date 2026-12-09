package hyperv

import "testing"

func TestNaturalCompareVMNames(t *testing.T) {
	names := []string{
		"虚拟机win10-10",
		"虚拟机win10-2",
		"虚拟机win10-1",
		"虚拟机win10-11",
		"虚拟机win10-3",
	}
	vms := make([]VM, len(names))
	for i, name := range names {
		vms[i] = VM{Name: name}
	}
	sortVMsByName(vms)
	want := []string{
		"虚拟机win10-1",
		"虚拟机win10-2",
		"虚拟机win10-3",
		"虚拟机win10-10",
		"虚拟机win10-11",
	}
	for i := range want {
		if vms[i].Name != want[i] {
			t.Fatalf("第 %d 个名称是 %q，期望 %q", i, vms[i].Name, want[i])
		}
	}
}

func TestNaturalCompareCaseInsensitive(t *testing.T) {
	if naturalCompare("VM-2", "vm-10") >= 0 {
		t.Fatal("大小写不同的名称也应按数字自然排序")
	}
}
