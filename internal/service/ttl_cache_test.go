package service

import (
	"testing"
	"time"
)

func TestTTLCacheReusesValueUntilInvalidated(t *testing.T) {
	var cache ttlCache[int]
	cache.ttl = time.Minute

	calls := 0
	load := func() (int, error) {
		calls++
		return calls, nil
	}

	first, err := cache.get(load)
	if err != nil || first != 1 || calls != 1 {
		t.Fatalf("第一次读取不对: value=%d calls=%d err=%v", first, calls, err)
	}
	second, err := cache.get(load)
	if err != nil || second != 1 || calls != 1 {
		t.Fatalf("缓存期内应复用结果: value=%d calls=%d err=%v", second, calls, err)
	}

	cache.invalidate()
	third, err := cache.get(load)
	if err != nil || third != 2 || calls != 2 {
		t.Fatalf("失效后应重新加载: value=%d calls=%d err=%v", third, calls, err)
	}
}
