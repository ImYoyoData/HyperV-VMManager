package service

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hypervvmmanager/internal/lease"
)

func newTestLeaseStore(t *testing.T) *lease.Store {
	t.Helper()
	return lease.NewStore(filepath.Join(t.TempDir(), "leases.json"))
}

// 状态推演必须和时间一致：巡检依赖它来决定是否停机/删除。
func TestLeaseReconcileDerivation(t *testing.T) {
	now := time.Now()
	store := newTestLeaseStore(t)

	// 已过宽容期且开启自动删除 → reclaiming
	expired, err := store.Save(lease.Lease{
		VMName:     "expired",
		ExpiresAt:  now.AddDate(0, 0, -10).Format(time.RFC3339),
		GraceDays:  3,
		AutoDelete: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := expired.DerivedStatus(now); got != lease.StatusReclaiming {
		t.Fatalf("过期且超宽容期应为 reclaiming，实际 %s", got)
	}

	// 已过期但在宽容期内 → grace
	grace, err := store.Save(lease.Lease{
		VMName:     "grace",
		ExpiresAt:  now.AddDate(0, 0, -1).Format(time.RFC3339),
		GraceDays:  7,
		AutoDelete: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := grace.DerivedStatus(now); got != lease.StatusGrace {
		t.Fatalf("过期但未超宽容期应为 grace，实际 %s", got)
	}

	// 未开启自动删除，超期后仍停在 grace，绝不能删除
	noDelete, err := store.Save(lease.Lease{
		VMName:     "no-delete",
		ExpiresAt:  now.AddDate(0, 0, -100).Format(time.RFC3339),
		GraceDays:  1,
		AutoDelete: false,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := noDelete.DerivedStatus(now); got != lease.StatusGrace {
		t.Fatalf("未开启自动删除不应进入 reclaiming，实际 %s", got)
	}
}

// 巡检层面故障要能被前端读到：否则自动回收悄悄失效，用户毫无感知。
func TestLeaseHealthRecorded(t *testing.T) {
	store := newTestLeaseStore(t)
	if store.Health() != "" {
		t.Fatal("初始状态应为健康")
	}
	store.SetHealth("租期巡检无法读取虚拟机列表，请检查 Hyper-V")
	if store.Health() == "" {
		t.Fatal("故障说明应被记录")
	}
	store.SetHealth("")
	if store.Health() != "" {
		t.Fatal("清除后应恢复为空")
	}
}

// 故障提示不能把 PowerShell 原文甩给用户。
func TestLeaseFailureHintIsActionable(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`无法将"Get-VM"项识别为 cmdlet、函数、脚本文件或可运行程序的名称。`, "环境检查"},
		{"Access is denied.", "管理员"},
		{"context deadline exceeded 超时", "稍后会自动重试"},
	}
	for _, tc := range cases {
		got := leaseFailureHint(errString(tc.input))
		if got == "" {
			t.Fatalf("输入 %q 应给出说明", tc.input)
		}
		if !strings.Contains(got, tc.want) {
			t.Fatalf("输入 %q 的说明应包含 %q，实际 %q", tc.input, tc.want, got)
		}
		if got == tc.input {
			t.Fatalf("不应原样返回底层报错: %q", got)
		}
	}
}

// 判断虚拟机是否已停止：中文与英文状态都要认。
func TestIsStoppedState(t *testing.T) {
	stopped := []string{"Off", "off", "Stopped", "Saved", "Paused", "已关闭", "已停止", "已保存", "已暂停"}
	for _, state := range stopped {
		if !isStoppedState(state) {
			t.Fatalf("%q 应判断为已停止", state)
		}
	}
	running := []string{"Running", "running", "Starting", "运行中", ""}
	for _, state := range running {
		if isStoppedState(state) {
			t.Fatalf("%q 不应判断为已停止", state)
		}
	}
}

func TestRenewRejectsInvalidDays(t *testing.T) {
	s := &HyperVService{leaseStore: newTestLeaseStore(t)}
	for _, days := range []int{0, -1, 3651} {
		if _, err := s.RenewLease("any", days); err == nil {
			t.Fatalf("天数 %d 应被拒绝", days)
		}
	}
}

// ---------- 测试辅助 ----------

type errString string

func (e errString) Error() string { return string(e) }

// 手工删除虚拟机后租期记录应被清掉；租期回收触发的删除则要保留，
// 以便前端展示 reclaimed 状态。
func TestLeaseRecordCleanupSemantics(t *testing.T) {
	store := newTestLeaseStore(t)
	now := time.Now()

	// 手工删除：模拟 handler 里 !ByLease 分支的行为。
	manual, err := store.Save(lease.Lease{
		VMName: "manual-delete", ExpiresAt: now.AddDate(0, 0, 30).Format(time.RFC3339),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveByVM(manual.VMName); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetByVM(manual.VMName); ok {
		t.Fatal("手工删除后租期记录应被清理")
	}

	// 租期回收：记录保留并标记 reclaimed。
	recycled, err := store.Save(lease.Lease{
		VMName: "lease-delete", ExpiresAt: now.AddDate(0, 0, -10).Format(time.RFC3339),
		GraceDays: 1, AutoDelete: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Update(recycled.ID, now, func(l *lease.Lease) {
		l.Status = lease.StatusReclaimed
		l.ReclaimedAt = now.Format(time.RFC3339)
	}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetByVM(recycled.VMName)
	if !ok {
		t.Fatal("租期回收后记录应保留")
	}
	if got.Status != lease.StatusReclaimed {
		t.Fatalf("回收后状态应为 reclaimed，实际 %s", got.Status)
	}
}
