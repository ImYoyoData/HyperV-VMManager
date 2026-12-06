package tasks_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hypervvmmanager/internal/tasks"
)

func waitStatus(t *testing.T, queue *tasks.Queue, id string, status string, timeout time.Duration) tasks.Task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := queue.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status == status {
			return *task
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, _ := queue.Get(id)
	t.Fatalf("任务 %s 未在 %s 内进入状态 %s，当前状态 %s，错误 %s", id, timeout, status, task.Status, task.Error)
	return tasks.Task{}
}

func TestQueueRunsTaskAndPersists(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "tasks.json")
	queue, err := tasks.NewQueue(storePath)
	if err != nil {
		t.Fatal(err)
	}

	queue.Register("demo", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		rep.Progress(30, "第一步")
		rep.Log("收到参数：%s", string(payload))
		time.Sleep(30 * time.Millisecond)
		rep.Progress(80, "第二步")
		return map[string]any{"ok": true}, nil
	})

	queue.Start(context.Background())
	defer queue.Stop()

	task, err := queue.Submit("demo", "target-1", map[string]string{"name": "测试"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != tasks.StatusQueued {
		t.Fatalf("提交后状态应为 queued，实际 %s", task.Status)
	}

	finished := waitStatus(t, queue, task.ID, tasks.StatusSucceeded, 5*time.Second)
	if finished.Progress != 100 {
		t.Fatalf("成功任务进度应为 100，实际 %d", finished.Progress)
	}
	if len(finished.Logs) < 3 {
		t.Fatalf("日志数量不足: %+v", finished.Logs)
	}
	if finished.Result["ok"] != true {
		t.Fatalf("任务结果不正确: %+v", finished.Result)
	}

	// 重新打开队列，验证历史持久化与状态恢复。
	queue.Stop()
	reloaded, err := tasks.NewQueue(storePath)
	if err != nil {
		t.Fatal(err)
	}
	items := reloaded.List(10)
	if len(items) != 1 {
		t.Fatalf("持久化任务数量应为 1，实际 %d", len(items))
	}
	if items[0].Status != tasks.StatusSucceeded {
		t.Fatalf("重启后任务状态应保持 succeeded，实际 %s", items[0].Status)
	}
}

// 同一虚拟机的任务必须按提交顺序串行执行，避免配置互相踩踏。
func TestQueueRunsSeriallyPerTarget(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}

	order := make(chan string, 4)
	queue.Register("serial", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		order <- strings.Trim(string(payload), "\"")
		time.Sleep(30 * time.Millisecond)
		return nil, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	// 同一个目标（vm-a）的两个任务。
	first, _ := queue.Submit("serial", "vm-a", "a1")
	second, _ := queue.Submit("serial", "vm-a", "a2")
	waitStatus(t, queue, first.ID, tasks.StatusSucceeded, 5*time.Second)
	waitStatus(t, queue, second.ID, tasks.StatusSucceeded, 5*time.Second)

	close(order)
	var received []string
	for value := range order {
		received = append(received, value)
	}
	if len(received) != 2 || received[0] != "a1" || received[1] != "a2" {
		t.Fatalf("同一虚拟机的任务未按 FIFO 串行执行: %v", received)
	}
}

func TestQueueCancelRunningTask(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	queue.Register("slow", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	queue.Start(context.Background())
	defer queue.Stop()

	task, _ := queue.Submit("slow", "slow-target", map[string]string{})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("任务未开始")
	}

	if err := queue.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	canceled := waitStatus(t, queue, task.ID, tasks.StatusCanceled, 5*time.Second)
	if canceled.Error != "" {
		t.Fatalf("取消的任务错误信息应为空，实际 %q", canceled.Error)
	}
}

func TestQueueCancelQueuedTask(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}

	block := make(chan struct{})
	queue.Register("block", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		<-block
		return nil, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	// 同一台虚拟机的两个任务：第二个会排队等待第一个完成，
	// 因此可以在它开始前取消。
	first, _ := queue.Submit("block", "vm-a", map[string]string{})
	second, _ := queue.Submit("block", "vm-a", map[string]string{})

	waitStatus(t, queue, first.ID, tasks.StatusRunning, 3*time.Second)
	if second.Status != tasks.StatusQueued {
		t.Fatalf("同目标的第二个任务应处于排队状态，实际 %s", second.Status)
	}
	if err := queue.Cancel(second.ID); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, queue, second.ID, tasks.StatusCanceled, 3*time.Second)
	close(block)
	waitStatus(t, queue, first.ID, tasks.StatusSucceeded, 3*time.Second)
}

func TestQueueFailedTask(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue.Register("fail", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		return nil, errors.New("模拟失败")
	})
	queue.Start(context.Background())
	defer queue.Stop()

	task, _ := queue.Submit("fail", "target", map[string]string{})
	failed := waitStatus(t, queue, task.ID, tasks.StatusFailed, 3*time.Second)
	if failed.Error != "模拟失败" {
		t.Fatalf("失败原因不正确: %q", failed.Error)
	}
}

func TestQueueClearFinished(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue.Register("ok", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		return nil, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	task, _ := queue.Submit("ok", "target", map[string]string{})
	waitStatus(t, queue, task.ID, tasks.StatusSucceeded, 3*time.Second)
	removed := queue.ClearFinished()
	if removed != 1 {
		t.Fatalf("清理数量应为 1，实际 %d", removed)
	}
	if len(queue.List(10)) != 0 {
		t.Fatal("清理后任务列表应为空")
	}
}

func TestQueueListTrimsLogs(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue.Register("logs", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		for i := 0; i < 40; i++ {
			rep.Log("日志 %d", i)
		}
		return nil, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	task, _ := queue.Submit("logs", "target", map[string]string{})
	waitStatus(t, queue, task.ID, tasks.StatusSucceeded, 3*time.Second)

	items := queue.List(10)
	if len(items) != 1 {
		t.Fatalf("任务数量应为 1，实际 %d", len(items))
	}
	if len(items[0].Logs) != 20 {
		t.Fatalf("列表日志应裁剪到 20 条，实际 %d", len(items[0].Logs))
	}
	full, err := queue.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Logs) < 40 {
		t.Fatalf("任务详情应保留完整日志，实际 %d", len(full.Logs))
	}
}

// 不同虚拟机的任务必须并行执行：10 台机器关机不应该等第 1 台做完。
func TestQueueRunsDifferentTargetsInParallel(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue.MaxParallel = 10

	const total = 6
	release := make(chan struct{})
	started := make(chan struct{}, total)
	queue.Register("parallel", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		started <- struct{}{}
		<-release
		return nil, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	ids := make([]string, 0, total)
	for i := 0; i < total; i++ {
		task, err := queue.Submit("parallel", "vm-"+string(rune('a'+i)), "payload")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}

	// 串行调度时最多只能收到 1 个 started，随后超时失败。
	for i := 0; i < total; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatalf("只有 %d 个任务同时开始，不同虚拟机未并行执行", i)
		}
	}
	close(release)

	for _, id := range ids {
		waitStatus(t, queue, id, tasks.StatusSucceeded, 5*time.Second)
	}
}

// 并发上限生效：超过 MaxParallel 的任务必须等待。
func TestQueueRespectsMaxParallel(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue.MaxParallel = 2

	started := make(chan struct{}, 4)
	release := make(chan struct{})
	queue.Register("limited", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		started <- struct{}{}
		<-release
		return nil, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	for i := 0; i < 4; i++ {
		if _, err := queue.Submit("limited", "vm-"+string(rune('a'+i)), "x"); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("第 %d 个任务未启动", i+1)
		}
	}
	select {
	case <-started:
		t.Fatal("超过 MaxParallel 的任务不应启动")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
}

// 并发提交同名任务时，只有一个能成功入队。
//
// 这覆盖的是真实的重复提交场景：用户连点两次"批量部署"，
// 或者两台设备同时点同一个"开机"按钮。旧实现是"先查后加"，
// 两个请求都能通过检查，最终产生两条同名任务。
func TestQueueSubmitUniqueRejectsConcurrentDuplicate(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	queue.Register("demo", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		<-release
		return nil, nil
	})

	queue.Start(context.Background())
	defer func() {
		close(release)
		queue.Stop()
	}()

	const workers = 12
	var wg sync.WaitGroup
	var success, failed atomic.Int32
	errs := make([]string, workers)

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			if _, err := queue.SubmitUnique("", "demo", "same-vm", map[string]string{"n": "1"}); err != nil {
				failed.Add(1)
				errs[idx] = err.Error()
				return
			}
			success.Add(1)
		}(i)
	}
	wg.Wait()

	if success.Load() != 1 {
		t.Fatalf("并发提交同名任务应只成功 1 个，实际成功 %d 个，失败 %d 个", success.Load(), failed.Load())
	}
	if failed.Load() != workers-1 {
		t.Fatalf("其余 %d 个请求都应被拒绝，实际拒绝 %d 个", workers-1, failed.Load())
	}
	for _, text := range errs {
		if text == "" {
			continue
		}
		if !strings.Contains(text, "已有未完成的同类任务") {
			t.Fatalf("拒绝原因应说明已有同类任务，实际：%s", text)
		}
	}

	// 不同目标不应被互相阻塞。
	if _, err := queue.SubmitUnique("", "demo", "other-vm", map[string]string{"n": "2"}); err != nil {
		t.Fatalf("不同目标应允许提交，实际：%v", err)
	}
	// 同类任务结束后，同一目标应能再次提交。
	close(release)
	release = make(chan struct{})
	if _, err := queue.SubmitUnique("", "demo", "third-vm", nil); err != nil {
		t.Fatalf("不同目标应允许提交，实际：%v", err)
	}
}

// SubmitUnique 不应把"已结束的同名任务"当作冲突。
func TestQueueSubmitUniqueAllowsAfterFinish(t *testing.T) {
	queue, err := tasks.NewQueue(filepath.Join(t.TempDir(), "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue.Register("demo", func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		return map[string]any{"ok": true}, nil
	})
	queue.Start(context.Background())
	defer queue.Stop()

	first, err := queue.SubmitUnique("", "demo", "vm-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, queue, first.ID, tasks.StatusSucceeded, 5*time.Second)

	// 前一个任务已结束，同名提交必须放行。
	if _, err := queue.SubmitUnique("", "demo", "vm-a", nil); err != nil {
		t.Fatalf("前序任务结束后应允许再次提交，实际：%v", err)
	}
}
