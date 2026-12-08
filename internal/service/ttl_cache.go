package service

import (
	"sync"
	"time"
)

// ttlCache 是一个很小的读缓存：在 TTL 内复用结果，过期后才重新执行加载函数。
//
// 虚拟机相关的列表查询每次都要启动 PowerShell；用户在不同页面之间来回切换时，
// 交换机、物理网卡、NAT 这类变化不频繁的数据没必要重复读取。写操作后调用
// invalidate 立即失效，保证新增/删除后能看到最新结果。
type ttlCache[T any] struct {
	mu    sync.Mutex
	ttl   time.Duration
	at    time.Time
	value T
	valid bool
}

func (c *ttlCache[T]) get(load func() (T, error)) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid && time.Since(c.at) < c.ttl {
		return c.value, nil
	}
	value, err := load()
	if err != nil {
		return value, err
	}
	c.value = value
	c.at = time.Now()
	c.valid = true
	return value, nil
}

func (c *ttlCache[T]) invalidate() {
	c.mu.Lock()
	c.valid = false
	var zero T
	c.value = zero
	c.mu.Unlock()
}
