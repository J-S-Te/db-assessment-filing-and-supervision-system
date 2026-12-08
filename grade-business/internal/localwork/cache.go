// Package localwork 管理本机重型任务的进程优先级和有界结果共享。
package localwork

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"time"
)

// Cache 合并相同输入的在途任务，并在有限内存中保存近期成功的结果。
// 输入键必须包含工具、参数和内容身份；引用类型的结果由调用方视为只读。
type Cache[K comparable, V any] struct {
	mu       sync.Mutex
	ready    map[K]*list.Element
	inFlight map[K]*cacheWork[V]
	order    list.List
	bytes    int
	maxBytes int
	maxItems int
	ttl      time.Duration
}

type cacheEntry[K comparable, V any] struct {
	key     K
	value   V
	bytes   int
	expires time.Time
}

var errWorkerInterrupted = errors.New("本机处理异常退出")

type cacheWork[V any] struct {
	done  chan struct{}
	value V
	err   error
}

// NewCache 用途 为一个本机处理职责建立有界结果缓存。
// 参数 maxBytes、maxItems、ttl 为缓存字节上限、条目上限和有效期。
// 返回值 可供多个 Worker 共享的进程内缓存。
func NewCache[K comparable, V any](maxBytes, maxItems int, ttl time.Duration) *Cache[K, V] {
	return &Cache[K, V]{ready: make(map[K]*list.Element), inFlight: make(map[K]*cacheWork[V]),
		maxBytes: maxBytes, maxItems: maxItems, ttl: ttl}
}

// Compute 用途 读取可用结果或与发起方共享执行；等待者取消时不终止发起方。
// 参数 ctx 为当前等待期限，key 为确定性输入，run 同步返回结果、计费字节及错误。
// 返回值 同一输入的结果或执行、等待错误。字节数非正或失败的结果不缓存。
func (cache *Cache[K, V]) Compute(ctx context.Context, key K, run func() (V, int, error)) (V, error) {
	var zero V
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	cache.mu.Lock()
	if item := cache.ready[key]; item != nil {
		entry := item.Value.(cacheEntry[K, V])
		if time.Now().Before(entry.expires) {
			cache.order.MoveToFront(item)
			cache.mu.Unlock()
			return entry.value, nil
		}
		cache.remove(item)
	}
	if running := cache.inFlight[key]; running != nil {
		cache.mu.Unlock()
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-running.done:
			return running.value, running.err
		}
	}
	work := &cacheWork[V]{done: make(chan struct{}), err: errWorkerInterrupted}
	cache.inFlight[key] = work
	cache.mu.Unlock()

	var bytes int
	defer func() { cache.finish(key, work, bytes) }()
	work.value, bytes, work.err = run()
	return work.value, work.err
}

// finish 用途 发布执行结果，唤醒等待者并立即回收超出上限的条目。
// 参数 key、work、bytes 为原始输入身份、结清结果及缓存占用。
// 返回值 无。
func (cache *Cache[K, V]) finish(key K, work *cacheWork[V], bytes int) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	delete(cache.inFlight, key)
	if work.err == nil && bytes > 0 && bytes <= cache.maxBytes {
		entry := cacheEntry[K, V]{key: key, value: work.value, bytes: bytes,
			expires: time.Now().Add(cache.ttl)}
		cache.ready[key] = cache.order.PushFront(entry)
		cache.bytes += bytes
		for cache.bytes > cache.maxBytes || cache.order.Len() > cache.maxItems {
			cache.remove(cache.order.Back())
		}
	}
	close(work.done)
}

// remove 用途 在持锁状态移除一个缓存条目并归还其空间额度。
// 参数 item 为缓存已知的顺序节点。
// 返回值 无。
func (cache *Cache[K, V]) remove(item *list.Element) {
	entry := cache.order.Remove(item).(cacheEntry[K, V])
	delete(cache.ready, entry.key)
	cache.bytes -= entry.bytes
}
