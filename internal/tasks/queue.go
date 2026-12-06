package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxTasks = 500
	maxLogs  = 300
)

type entry struct {
	task            *Task
	payload         json.RawMessage
	created         time.Time
	execCtx         context.Context
	cancel          context.CancelFunc
	cancelRequested bool
}

// Queue 是按目标分组的任务队列。
//
// 调度规则：
//   - 不同虚拟机之间的任务并行执行。同时对 10 台虚拟机执行关机，
//     10 个任务同时开始，而不是排队等前一台做完。
//   - 同一虚拟机的任务串行执行。对同一台机器的多个写操作按提交顺序执行，
//     避免磁盘/网络/电源配置互相踩踏（例如克隆还没完成就开始改内存）。
//   - 最多 MaxParallel 个任务同时运行，避免一次性启动过多 PowerShell 进程。
type Queue struct {
	mu        sync.Mutex
	entries   []*entry
	byID      map[string]*entry
	handlers  map[string]Handler
	wake      chan struct{}
	storePath string
	emit      func(Task)
	ctx       context.Context
	cancel    context.CancelFunc
	started   bool

	// 正在运行的任务：target -> entry。同一 target 同时最多一个。
	running  map[string]*entry
	inflight int
	// MaxParallel 是并发上限，默认 defaultMaxParallel。
	MaxParallel int
	// groupWait 用于 Stop 时等待所有任务协程退出。
	groupWG sync.WaitGroup

	// 任务进度和日志变化非常频繁。直接每次同步重写整个历史文件会拖慢
	// 克隆/新建任务，因此合并为短时间窗口内的一次写盘。
	dirty     bool
	saveTimer *time.Timer
	saveMu    sync.Mutex
}

// defaultMaxParallel 是默认并发上限。Hyper-V 的克隆/新建是磁盘密集型，
// 并发过高会互相拖慢，因此限制在 4 个。
const defaultMaxParallel = 4

// NewQueue 创建队列并加载持久化历史。
func NewQueue(storePath string) (*Queue, error) {
	q := &Queue{
		byID:        map[string]*entry{},
		handlers:    map[string]Handler{},
		wake:        make(chan struct{}, 1),
		storePath:   storePath,
		running:     map[string]*entry{},
		MaxParallel: defaultMaxParallel,
	}
	if err := q.load(); err != nil {
		return nil, err
	}
	return q, nil
}

// Register 注册任务类型的执行器。
func (q *Queue) Register(kind string, handler Handler) {
	q.mu.Lock()
	q.handlers[kind] = handler
	q.mu.Unlock()
}

// SetEmitter 设置任务更新回调。回调在锁外执行。
func (q *Queue) SetEmitter(fn func(Task)) {
	q.mu.Lock()
	q.emit = fn
	q.mu.Unlock()
}

// Start 启动调度循环。
func (q *Queue) Start(parent context.Context) {
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return
	}
	q.started = true
	q.ctx, q.cancel = context.WithCancel(parent)
	q.mu.Unlock()

	go q.worker()
	q.signal()
}

// Stop 停止队列，并终止正在执行的任务。
func (q *Queue) Stop() {
	q.mu.Lock()
	started := q.started
	q.started = false
	cancel := q.cancel
	if q.saveTimer != nil {
		q.saveTimer.Stop()
		q.saveTimer = nil
	}
	q.mu.Unlock()

	if started {
		if cancel != nil {
			cancel()
		}
		// 等待所有在跑的任务协程退出（可能同时有 MaxParallel 个）。
		q.groupWG.Wait()
	}
	// 退出前把尚未落盘的任务历史写完。
	q.flushSave()
}

// Submit 提交任务（默认本机），返回排队中的任务快照。
func (q *Queue) Submit(kind, target string, payload any) (*Task, error) {
	return q.SubmitForHost("", kind, target, payload)
}

// SubmitForHost 提交绑定到指定主机的任务。
func (q *Queue) SubmitForHost(hostID, kind, target string, payload any) (*Task, error) {
	return q.submit(hostID, kind, target, payload, false)
}

// SubmitUnique 提交任务，并在同一把锁内拒绝同一目标上已有未完成的同类任务。
//
// 先查后加（ensureNoActiveTask + SubmitForHost）在并发下会同时通过检查，
// 典型场景是用户连点两次批量部署：两次都会通过检查，最终提交两批同名任务，
// 后一批必然在 PowerShell 层因“已存在同名虚拟机”失败。
// 这里把检查放进与入队相同的临界区，保证原子性。
//
// 检查范围覆盖全部任务记录，不受 List 的 200 条窗口限制。
func (q *Queue) SubmitUnique(hostID, kind, target string, payload any) (*Task, error) {
	return q.submit(hostID, kind, target, payload, true)
}

func (q *Queue) submit(hostID, kind, target string, payload any, unique bool) (*Task, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("无法序列化任务参数: %w", err)
	}

	q.mu.Lock()
	if _, ok := q.handlers[kind]; !ok {
		q.mu.Unlock()
		return nil, fmt.Errorf("未知的任务类型: %s", kind)
	}
	if unique {
		if existing := q.activeLocked(kind, target); existing != "" {
			q.mu.Unlock()
			return nil, fmt.Errorf("该目标已有未完成的同类任务（%s），请等待完成后再提交", existing)
		}
	}

	now := time.Now()
	task := &Task{
		ID:        q.newIDLocked(now),
		Kind:      kind,
		HostID:    hostID,
		Target:    target,
		Status:    StatusQueued,
		Step:      "排队等待执行",
		CreatedAt: now.Format(time.RFC3339),
		Logs: []TaskLog{{
			Time:    now.Format(time.RFC3339),
			Level:   "info",
			Message: "任务已加入队列",
		}},
	}
	e := &entry{task: task, payload: raw, created: now}
	q.entries = append(q.entries, e)
	q.byID[task.ID] = e
	q.trimLocked()
	q.saveLocked()
	snapshot := task.CloneSnapshot()
	q.mu.Unlock()

	q.emitSafe(snapshot)
	q.signal()
	return &snapshot, nil
}

// Get 按 ID 查询任务。
func (q *Queue) Get(id string) (*Task, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	e := q.byID[id]
	if e == nil {
		return nil, fmt.Errorf("任务不存在: %s", id)
	}
	snapshot := e.task.CloneSnapshot()
	return &snapshot, nil
}

// List 返回最近的 limit 条任务，最新的在前。
// 列表只保留每条任务最后 20 条日志，详情页会通过 Get 读取完整日志，
// 避免网页控制台轮询时传输大量历史日志。
func (q *Queue) List(limit int) []Task {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	result := make([]Task, 0, min(limit, len(q.entries)))
	for i := len(q.entries) - 1; i >= 0 && len(result) < limit; i-- {
		snapshot := q.entries[i].task.CloneSnapshot()
		if len(snapshot.Logs) > 20 {
			snapshot.Logs = snapshot.Logs[len(snapshot.Logs)-20:]
		}
		result = append(result, snapshot)
	}
	return result
}

// Cancel 取消任务。排队中的任务立即取消，运行中的任务请求终止。
func (q *Queue) Cancel(id string) error {
	q.mu.Lock()
	e := q.byID[id]
	if e == nil {
		q.mu.Unlock()
		return fmt.Errorf("任务不存在: %s", id)
	}

	switch e.task.Status {
	case StatusQueued:
		e.task.Status = StatusCanceled
		e.task.Step = "已取消（排队中）"
		e.task.FinishedAt = nowString()
		q.appendLogLocked(e.task, "warn", "任务在排队阶段被取消")
		q.saveLocked()
		snapshot := e.task.CloneSnapshot()
		q.mu.Unlock()
		q.emitSafe(snapshot)
		return nil
	case StatusRunning:
		e.cancelRequested = true
		if e.cancel != nil {
			e.cancel()
		}
		q.appendLogLocked(e.task, "warn", "已请求取消任务，正在终止当前操作...")
		q.saveLocked()
		snapshot := e.task.CloneSnapshot()
		q.mu.Unlock()
		q.emitSafe(snapshot)
		return nil
	default:
		q.mu.Unlock()
		return fmt.Errorf("任务已结束，无法取消")
	}
}

// ClearFinished 删除所有已结束的任务，返回删除数量。
func (q *Queue) ClearFinished() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := make([]*entry, 0, len(q.entries))
	removed := 0
	for _, e := range q.entries {
		if e.task.Status == StatusQueued || e.task.Status == StatusRunning {
			kept = append(kept, e)
			continue
		}
		delete(q.byID, e.task.ID)
		removed++
	}
	q.entries = kept
	q.saveLocked()
	return removed
}

// Stats 汇总任务状态数量。
type Stats struct {
	Total     int `json:"total"`
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Canceled  int `json:"canceled"`
}

func (q *Queue) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	stats := Stats{Total: len(q.entries)}
	for _, e := range q.entries {
		switch e.task.Status {
		case StatusQueued:
			stats.Queued++
		case StatusRunning:
			stats.Running++
		case StatusSucceeded:
			stats.Succeeded++
		case StatusFailed:
			stats.Failed++
		case StatusCanceled:
			stats.Canceled++
		}
	}
	return stats
}

// worker 是调度循环：不断挑选“目标空闲、且未超过并发上限”的任务启动。
func (q *Queue) worker() {
	for {
		if !q.dispatch() {
			// 没有可启动的任务：等待新任务或退出信号。
			select {
			case <-q.wake:
				continue
			case <-q.ctx.Done():
				return
			}
		}
	}
}

// dispatch 启动所有可启动的任务，返回是否启动过任务。
//
// 可启动条件：
//   - 状态为 queued；
//   - 该任务的目标当前没有正在运行的任务（同机串行）；
//   - 并发数未达到上限。
func (q *Queue) dispatch() bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	// 队列已停止时不再启动新任务。
	if !q.started || q.ctx == nil || q.ctx.Err() != nil {
		return false
	}

	started := false
	for _, e := range q.entries {
		if q.inflight >= q.MaxParallel {
			break
		}
		if e.task.Status != StatusQueued {
			continue
		}
		key := queueKey(e.task)
		if _, busy := q.running[key]; busy {
			// 同一目标已有任务在跑，跳过，等它结束后再启动。
			continue
		}

		q.running[key] = e
		q.inflight++
		q.groupWG.Add(1)
		q.markRunningLocked(e)
		go q.runEntry(e, key)
		started = true
	}
	return started
}

// queueKey 返回任务的分组键。没有目标的任务（极少数全局任务）共用一个串行组。
func queueKey(task *Task) string {
	target := strings.TrimSpace(task.Target)
	if target == "" {
		return "global"
	}
	return task.Kind + "\x00" + target
}

// markRunningLocked 把任务切换到运行状态，并建立可取消的执行 context。
func (q *Queue) markRunningLocked(e *entry) {
	ctx, cancel := context.WithCancel(q.ctx)
	e.execCtx = ctx
	e.cancel = cancel
	e.task.Status = StatusRunning
	e.task.Progress = 1
	e.task.Step = "开始执行"
	e.task.StartedAt = nowString()
	_ = ctx
	q.appendLogLocked(e.task, "info", "开始执行任务")
	q.saveLocked()
}

// runEntry 执行一个任务，结束后释放并发名额并让调度循环继续。
func (q *Queue) runEntry(e *entry, key string) {
	defer q.groupWG.Done()

	q.mu.Lock()
	handler := q.handlers[e.task.Kind]
	execCtx := e.execCtx
	snapshot := e.task.CloneSnapshot()
	q.mu.Unlock()
	q.emitSafe(snapshot)

	var (
		result map[string]any
		runErr error
	)
	if handler == nil {
		runErr = fmt.Errorf("任务类型未注册: %s", e.task.Kind)
	} else if execCtx == nil {
		runErr = fmt.Errorf("任务上下文缺失")
	} else {
		func() {
			defer func() {
				if r := recover(); r != nil {
					runErr = fmt.Errorf("任务执行发生异常: %v", r)
				}
			}()
			result, runErr = handler(execCtx, &Reporter{queue: q, entry: e}, e.payload)
		}()
	}

	q.mu.Lock()
	// 从运行表中移除，让同目标的下一个任务可以启动。
	delete(q.running, key)
	if q.inflight > 0 {
		q.inflight--
	}
	// 先判断取消状态，再释放 ctx。否则 ctx.Err() 会永远是 Canceled。
	canceled := runErr != nil && (e.cancelRequested || errors.Is(runErr, context.Canceled))
	if e.cancel != nil {
		e.cancel()
	}
	e.cancel = nil
	e.execCtx = nil
	switch {
	case canceled:
		e.task.Status = StatusCanceled
		e.task.Step = "已取消"
		e.task.Error = ""
		q.appendLogLocked(e.task, "warn", "任务已取消")
	case runErr != nil:
		e.task.Status = StatusFailed
		e.task.Step = "执行失败"
		e.task.Error = runErr.Error()
		q.appendLogLocked(e.task, "error", runErr.Error())
	default:
		e.task.Status = StatusSucceeded
		e.task.Progress = 100
		e.task.Step = "执行完成"
		e.task.Result = result
		q.appendLogLocked(e.task, "info", "任务执行成功")
	}
	e.task.FinishedAt = nowString()
	q.saveLocked()
	snapshot = e.task.CloneSnapshot()
	q.mu.Unlock()

	q.emitSafe(snapshot)
	// 释放名额后立刻尝试启动下一批任务（包括同目标排队的）。
	q.signal()
}

// next 已被 dispatch 取代，保留给测试与兼容。
func (q *Queue) next() *entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.entries {
		if e.task.Status == StatusQueued {
			return e
		}
	}
	return nil
}

func (q *Queue) updateProgress(e *entry, percent int, step string) {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}

	q.mu.Lock()
	if e.task.Status != StatusRunning {
		q.mu.Unlock()
		return
	}
	changed := false
	if percent > e.task.Progress {
		e.task.Progress = percent
		changed = true
	}
	if step != "" && step != e.task.Step {
		e.task.Step = step
		q.appendLogLocked(e.task, "info", step)
		changed = true
	}
	if !changed {
		q.mu.Unlock()
		return
	}
	q.saveLocked()
	snapshot := e.task.CloneSnapshot()
	q.mu.Unlock()

	q.emitSafe(snapshot)
}

func (q *Queue) appendLog(e *entry, level, message string) {
	q.mu.Lock()
	if e.task.Status != StatusRunning {
		q.mu.Unlock()
		return
	}
	q.appendLogLocked(e.task, level, message)
	q.saveLocked()
	snapshot := e.task.CloneSnapshot()
	q.mu.Unlock()

	q.emitSafe(snapshot)
}

func (q *Queue) appendLogLocked(task *Task, level, message string) {
	task.Logs = append(task.Logs, TaskLog{
		Time:    nowString(),
		Level:   level,
		Message: message,
	})
	if len(task.Logs) > maxLogs {
		task.Logs = task.Logs[len(task.Logs)-maxLogs:]
	}
}

func (q *Queue) newIDLocked(t time.Time) string {
	for {
		buf := make([]byte, 3)
		_, _ = rand.Read(buf)
		id := "T" + t.Format("20060102150405") + strings.ToUpper(hex.EncodeToString(buf))
		if q.byID[id] == nil {
			return id
		}
	}
}

func (q *Queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue) emitSafe(task Task) {
	q.mu.Lock()
	fn := q.emit
	q.mu.Unlock()
	if fn == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	fn(task)
}

// activeLocked 返回同一目标上未完成的同类任务 ID，没有则返回空字符串。
// 调用方必须已持有 q.mu。
//
// 只扫描任务记录本身就是完整的：任务被裁掉代表已经是很久以前的记录，
// 不可能仍在排队或运行。
func (q *Queue) activeLocked(kind, target string) string {
	for _, e := range q.entries {
		if e.task.Kind != kind || e.task.Target != target {
			continue
		}
		if e.task.Status == StatusQueued || e.task.Status == StatusRunning {
			return e.task.ID
		}
	}
	return ""
}

func (q *Queue) trimLocked() {
	for len(q.entries) > maxTasks {
		removed := false
		for i, e := range q.entries {
			if e.task.Status == StatusRunning || e.task.Status == StatusQueued {
				continue
			}
			q.entries = append(q.entries[:i], q.entries[i+1:]...)
			delete(q.byID, e.task.ID)
			removed = true
			break
		}
		if !removed {
			return
		}
	}
}

type persistedQueue struct {
	Version int    `json:"version"`
	Tasks   []Task `json:"tasks"`
}

func (q *Queue) load() error {
	data, err := os.ReadFile(q.storePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	var persisted persistedQueue
	if err := json.Unmarshal(data, &persisted); err != nil {
		// 文件损坏时备份并忽略，避免应用无法启动。
		_ = os.Rename(q.storePath, q.storePath+".corrupt")
		return nil
	}

	for i := range persisted.Tasks {
		task := persisted.Tasks[i]
		if task.Logs == nil {
			task.Logs = []TaskLog{}
		}
		switch task.Status {
		case StatusRunning:
			task.Status = StatusFailed
			task.Error = "应用退出导致任务中断"
			task.Step = "任务中断"
			task.FinishedAt = nowString()
			task.Logs = append(task.Logs, TaskLog{Time: nowString(), Level: "error", Message: "应用退出导致任务中断"})
		case StatusQueued:
			task.Status = StatusCanceled
			task.Step = "应用重启，排队任务已取消"
			task.FinishedAt = nowString()
			task.Logs = append(task.Logs, TaskLog{Time: nowString(), Level: "warn", Message: "应用重启，排队任务已取消"})
		}
		e := &entry{task: &task}
		q.entries = append(q.entries, e)
		q.byID[task.ID] = e
	}
	q.dirty = true
	q.flushSave()
	return nil
}

func (q *Queue) saveLocked() {
	if q.storePath == "" {
		return
	}
	q.dirty = true
	if q.saveTimer != nil {
		return
	}
	q.saveTimer = time.AfterFunc(400*time.Millisecond, q.flushSave)
}

// flushSave 把当前任务历史写入磁盘。调用方不需要持有锁。
func (q *Queue) flushSave() {
	if q.storePath == "" {
		return
	}
	// 串行化写盘，保证后一次快照不会先于前一次落盘。
	q.saveMu.Lock()
	defer q.saveMu.Unlock()

	q.mu.Lock()
	if q.saveTimer != nil {
		q.saveTimer.Stop()
		q.saveTimer = nil
	}
	if !q.dirty {
		q.mu.Unlock()
		return
	}
	q.dirty = false
	tasks := make([]Task, 0, len(q.entries))
	for _, e := range q.entries {
		tasks = append(tasks, e.task.CloneSnapshot())
	}
	q.mu.Unlock()

	data, err := json.MarshalIndent(persistedQueue{Version: 1, Tasks: tasks}, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(q.storePath), 0o755); err != nil {
		return
	}
	tmp := q.storePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, q.storePath)
}
