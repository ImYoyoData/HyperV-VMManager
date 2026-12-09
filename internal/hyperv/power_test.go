package hyperv

import (
	"errors"
	"testing"
)

func TestIsVMStateError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{errors.New("当对象处于其当前状态时无法执行此操作"), true},
		{errors.New("The operation cannot be performed while the object is in its current state"), true},
		{errors.New("invalid state"), true},
		{errors.New("网络连接失败"), false},
		{nil, false},
	}
	for _, item := range cases {
		if got := isVMStateError(item.err); got != item.want {
			t.Fatalf("isVMStateError(%v) = %v, want %v", item.err, got, item.want)
		}
	}
}
