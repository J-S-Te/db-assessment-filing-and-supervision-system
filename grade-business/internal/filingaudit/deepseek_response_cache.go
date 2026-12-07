package filingaudit

import "sync"

// cachedModelResponse 保存一次已完成请求的原始回包及校验结论。
type cachedModelResponse struct {
	raw   []byte
	valid bool
}

// inflightModelCall 表示同一请求正文的一次在途发送，等待方共享其最终回包。
type inflightModelCall struct {
	done  chan struct{}
	entry cachedModelResponse
}

// modelResponseCache 在单次预审内合并并发的相同请求，并阻断已返回空正文的同请求重发。
// 已完成的非空结果不跨调用复用，避免阻断需要重新取样的重试。
type modelResponseCache struct {
	mu       sync.Mutex
	inflight map[string]*inflightModelCall
	empty    map[string]bool
}

// newModelResponseCache 用途 建立单次预审的并发请求合并表。
// 返回值 已初始化的空缓存。
func newModelResponseCache() *modelResponseCache {
	return &modelResponseCache{
		inflight: make(map[string]*inflightModelCall),
		empty:    make(map[string]bool),
	}
}

// begin 用途 查询相同请求是否在途，或登记本次发送资格。
// 参数 key 为实际请求正文摘要。
// 返回值 在途调用及是否由当前调用实际发送。
func (cache *modelResponseCache) begin(key string) (*inflightModelCall, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if call, ok := cache.inflight[key]; ok {
		return call, false
	}
	call := &inflightModelCall{done: make(chan struct{})}
	cache.inflight[key] = call
	return call, true
}

// finish 用途 登记回包并唤醒等待同一请求的调用。
// 参数 key、call 为请求摘要与在途调用，entry 为最终回包。
// 返回值 无。结果只供本轮等待方共享，不再留给后续新请求。
func (cache *modelResponseCache) finish(key string, call *inflightModelCall, entry cachedModelResponse) {
	cache.mu.Lock()
	call.entry = entry
	delete(cache.inflight, key)
	close(call.done)
	cache.mu.Unlock()
}

// markEmpty 用途 记录某请求已返回空正文，避免原样重发。
// 参数 key 为实际请求正文摘要。
// 返回值 无。
func (cache *modelResponseCache) markEmpty(key string) {
	cache.mu.Lock()
	cache.empty[key] = true
	cache.mu.Unlock()
}

// requestedEmpty 用途 判断相同请求是否已返回过空正文。
// 参数 key 为实际请求正文摘要。
// 返回值 已返回空正文时为真。
func (cache *modelResponseCache) requestedEmpty(key string) bool {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.empty[key]
}
