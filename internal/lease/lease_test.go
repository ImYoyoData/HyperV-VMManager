package lease_test

import (
	"path/filepath"
	"testing"
	"time"

	"hypervvmmanager/internal/lease"
)

func fixedNow() time.Time {
	return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
}

func newLease(expiresAt string, graceDays int, autoDelete bool) lease.Lease {
	return lease.Lease{
		VMName:     "vm-1",
		ExpiresAt:  expiresAt,
		GraceDays:  graceDays,
		AutoDelete: autoDelete,
	}
}

// 状态推导是整个回收流程的基础，按时间轴逐点验证。
func TestDerivedStatusTimeline(t *testing.T) {
	now := fixedNow()
	// 到期时间：now + 1 小时；宽容期 2 天。
	item := newLease(now.Add(time.Hour).Format(time.RFC3339), 2, true)

	cases := []struct {
		name   string
		offset time.Duration
		want   string
	}{
		{"到期前", 30 * time.Minute, lease.StatusActive},
		{"刚到期", 61 * time.Minute, lease.StatusGrace},
		{"宽容期内", 24 * time.Hour, lease.StatusGrace},
		{"宽容期最后一刻", time.Hour + 47*time.Hour, lease.StatusGrace},
		{"宽容期结束", time.Hour + 49*time.Hour, lease.StatusReclaiming},
		{"很久之后", 30 * 24 * time.Hour, lease.StatusReclaiming},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := item.DerivedStatus(now.Add(tc.offset)); got != tc.want {
				t.Fatalf("offset=%s 状态 = %s，期望 %s", tc.offset, got, tc.want)
			}
		})
	}
}

// 关闭自动删除时，宽容期结束后应停在 grace，由人工处理，绝不能变成 reclaiming。
func TestDerivedStatusNoAutoDelete(t *testing.T) {
	now := fixedNow()
	item := newLease(now.Add(-time.Hour).Format(time.RFC3339), 1, false)

	if got := item.DerivedStatus(now.Add(48 * time.Hour)); got != lease.StatusGrace {
		t.Fatalf("未开启自动删除时不应进入回收，实际 %s", got)
	}
}

// 已达终态的记录不再被时间推进。
func TestDerivedStatusTerminalStates(t *testing.T) {
	now := fixedNow()
	for _, terminal := range []string{lease.StatusReclaimed, lease.StatusReclaiming, lease.StatusCanceled} {
		item := newLease(now.Add(-100*24*time.Hour).Format(time.RFC3339), 0, true)
		item.Status = terminal
		if got := item.DerivedStatus(now); got != terminal {
			t.Fatalf("%s 状态不应被改变，实际 %s", terminal, got)
		}
	}
}

func TestNormalizeRejectsBadExpiry(t *testing.T) {
	now := fixedNow()
	bad := []lease.Lease{
		{VMName: "", ExpiresAt: now.Format(time.RFC3339)},
		{VMName: "a", ExpiresAt: "2026/03/01"},
		{VMName: "a", ExpiresAt: ""},
		{VMName: "a", ExpiresAt: now.Format(time.RFC3339), GraceDays: -1},
		{VMName: "a", ExpiresAt: now.Format(time.RFC3339), GraceDays: 400},
	}
	for i, item := range bad {
		if err := item.Normalize(now); err == nil {
			t.Fatalf("第 %d 条非法记录应被拒绝: %+v", i, item)
		}
	}
}

func TestStoreSaveAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "leases.json")
	now := fixedNow()
	store := lease.NewStore(path)

	saved, err := store.Save(newLease(now.Add(24*time.Hour).Format(time.RFC3339), 3, true), now)
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if saved.ID == "" || saved.Status != lease.StatusActive {
		t.Fatalf("保存结果不完整: %+v", saved)
	}

	// 重新打开确认持久化。
	reopened := lease.NewStore(path)
	items := reopened.List()
	if len(items) != 1 || items[0].VMName != "vm-1" {
		t.Fatalf("持久化后记录不正确: %+v", items)
	}
}

// 同一台虚拟机重复保存应更新原记录，而不是产生两条互相矛盾的租期。
func TestStoreSaveIsUniquePerVM(t *testing.T) {
	store := lease.NewStore(filepath.Join(t.TempDir(), "leases.json"))
	now := fixedNow()

	first, err := store.Save(newLease(now.Add(24*time.Hour).Format(time.RFC3339), 1, true), now)
	if err != nil {
		t.Fatal(err)
	}
	// 不带 ID 再存一次同名记录。
	second, err := store.Save(lease.Lease{
		VMName:     "vm-1",
		ExpiresAt:  now.Add(48 * time.Hour).Format(time.RFC3339),
		GraceDays:  1,
		AutoDelete: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("同名虚拟机应复用同一条记录，ID 从 %s 变成 %s", first.ID, second.ID)
	}
	if len(store.List()) != 1 {
		t.Fatalf("不应产生重复记录，实际 %d 条", len(store.List()))
	}
}

func TestStoreGetByVM(t *testing.T) {
	store := lease.NewStore(filepath.Join(t.TempDir(), "leases.json"))
	now := fixedNow()
	if _, err := store.Save(newLease(now.Add(time.Hour).Format(time.RFC3339), 1, true), now); err != nil {
		t.Fatal(err)
	}

	if _, ok := store.GetByVM("vm-1"); !ok {
		t.Fatal("GetByVM 应命中已保存的记录")
	}
	if _, ok := store.GetByVM("not-exist"); ok {
		t.Fatal("不存在的虚拟机不应命中")
	}
}

// 续费应把状态恢复为 active 并清空历史错误。
func TestStoreRenew(t *testing.T) {
	store := lease.NewStore(filepath.Join(t.TempDir(), "leases.json"))
	now := fixedNow()

	saved, err := store.Save(newLease(now.Add(-time.Hour).Format(time.RFC3339), 1, true), now)
	if err != nil {
		t.Fatal(err)
	}
	// 先推进到 grace 并写入错误。
	if _, _, err := store.Update(saved.ID, now, func(item *lease.Lease) {
		item.Status = lease.StatusGrace
		item.LastError = "停机失败"
	}); err != nil {
		t.Fatal(err)
	}

	renewed, err := store.Renew(saved.ID, now.Add(30*24*time.Hour), now)
	if err != nil {
		t.Fatalf("续费失败: %v", err)
	}
	if renewed.Status != lease.StatusActive {
		t.Fatalf("续费后状态应为 active，实际 %s", renewed.Status)
	}
	if renewed.LastError != "" {
		t.Fatalf("续费后应清空历史错误，实际 %q", renewed.LastError)
	}
	if newExpire := renewed.ExpireTime(); !newExpire.After(now.Add(29 * 24 * time.Hour)) {
		t.Fatalf("到期时间未延长: %s", newExpire)
	}
}

func TestStoreRemoveByVM(t *testing.T) {
	store := lease.NewStore(filepath.Join(t.TempDir(), "leases.json"))
	now := fixedNow()
	if _, err := store.Save(newLease(now.Add(time.Hour).Format(time.RFC3339), 1, true), now); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveByVM("vm-1"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if len(store.List()) != 0 {
		t.Fatal("删除后不应有记录")
	}
	// 不存在时不应报错，避免删除虚拟机后清理失败。
	if err := store.RemoveByVM("vm-1"); err != nil {
		t.Fatalf("重复删除不应报错: %v", err)
	}
}

func TestRemainingSeconds(t *testing.T) {
	now := fixedNow()
	item := newLease(now.Add(2*time.Hour).Format(time.RFC3339), 0, true)
	if got := item.RemainingSeconds(now); got != 7200 {
		t.Fatalf("剩余秒数 = %d，期望 7200", got)
	}
	expired := newLease(now.Add(-time.Hour).Format(time.RFC3339), 0, true)
	if got := expired.RemainingSeconds(now); got >= 0 {
		t.Fatalf("已过期时剩余秒数应为负数，实际 %d", got)
	}
}

// 回收失败达到上限后应停在 reclaim-failed，不再被时间推进回 reclaiming。
func TestReclaimFailedIsTerminal(t *testing.T) {
	now := fixedNow()
	item := newLease(now.AddDate(0, 0, -30).Format(time.RFC3339), 1, true)
	item.Status = lease.StatusReclaimFailed
	if got := item.DerivedStatus(now); got != lease.StatusReclaimFailed {
		t.Fatalf("回收失败状态不应被时间推进，实际 %s", got)
	}
}

// 续费必须清零回收失败计数，否则下一次到期会直接判定失败。
func TestRenewResetsReclaimAttempts(t *testing.T) {
	store := lease.NewStore(filepath.Join(t.TempDir(), "leases.json"))
	now := fixedNow()
	saved, err := store.Save(lease.Lease{
		VMName: "vm-1", ExpiresAt: now.AddDate(0, 0, -30).Format(time.RFC3339),
		GraceDays: 1, AutoDelete: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Update(saved.ID, now, func(l *lease.Lease) {
		l.Status = lease.StatusReclaimFailed
		l.ReclaimAttempts = 5
	}); err != nil {
		t.Fatal(err)
	}

	renewed, err := store.Renew(saved.ID, now.AddDate(0, 0, 30), now)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.ReclaimAttempts != 0 {
		t.Fatalf("续费后失败计数应清零，实际 %d", renewed.ReclaimAttempts)
	}
	if renewed.Status != lease.StatusActive {
		t.Fatalf("续费后状态应为 active，实际 %s", renewed.Status)
	}
}
