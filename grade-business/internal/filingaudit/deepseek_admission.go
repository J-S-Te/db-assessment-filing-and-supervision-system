package filingaudit

import (
	"context"
	"crypto/rand"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type providerJobKey struct{}
type providerLeaseKey struct{}
type providerRequestLimitKey struct{}
type modelAdmissionObserverKey struct{}

// ModelAdmissionEvent 保存一次客户端共享名额排队和实际归还的观测。
type ModelAdmissionEvent struct {
	ID           string `json:"id"`
	Stage        string `json:"stage,omitempty"`
	QueuedMS     int64  `json:"queuedUnixMs"`
	QueueEndedMS int64  `json:"queueEndedUnixMs"`
	AcquiredMS   int64  `json:"acquiredUnixMs,omitempty"`
	ReleasedMS   int64  `json:"releasedUnixMs,omitempty"`
	Outcome      string `json:"outcome"`
}

type providerTicket struct {
	job      uint64
	limit    int
	ready    chan struct{}
	granted  bool
	queued   time.Time
	acquired time.Time
	released time.Time
}

type providerAdmission struct {
	limit     int
	caseLimit int
	mu        sync.Mutex
	pending   []*providerTicket
	active    map[uint64]int
	running   int
	serial    atomic.Uint64
}

// newProviderAdmissionForCase 用途 建立同时限制全局与单案在途请求的容量限制器。
// 参数 limit 为进程全局上限，caseLimit 为单笔备案上限，零表示该层不限制。
// 返回值 可按案件公平领取的容量限制器；两层都未启用时为空。
func newProviderAdmissionForCase(limit, caseLimit int) *providerAdmission {
	if limit <= 0 && caseLimit <= 0 {
		return nil
	}
	if limit <= 0 {
		// 仅限制单案时保留全局层不受限，避免把配置的 0 误当成禁止发送。
		limit = math.MaxInt
	}
	return &providerAdmission{limit: limit, caseLimit: max(caseLimit, 0),
		active: make(map[uint64]int)}
}

// providerJobContext 用途 为同一批次的独立审核、跨材料和终审绑定统一限额身份。
// 参数 ctx 为当前任务上下文。
// 返回值 共享限额启用时携带批次身份的上下文。
func (d *DeepSeek) providerJobContext(ctx context.Context) context.Context {
	if d.provider == nil {
		return ctx
	}
	return context.WithValue(ctx, providerJobKey{}, d.provider.serial.Add(1))
}

// WithModelAdmissionObserver 用途 订阅当前批次的共享模型名额事件。
// 参数 ctx、observe 为请求上下文及线程安全的事件回调。
// 返回值 带共享名额事件观察器的上下文。
func WithModelAdmissionObserver(ctx context.Context, observe func(ModelAdmissionEvent)) context.Context {
	return context.WithValue(ctx, modelAdmissionObserverKey{}, observe)
}

// observeModelAdmission 用途 按实际调度器时点记录排队和名额归还。
// 参数 ctx、id、ticket、outcome 为阶段上下文、关联标识、名额记录及客户端结束原因。
// 返回值 无。事件中的释放表示客户端名额归还。
func observeModelAdmission(ctx context.Context, id string, ticket *providerTicket, outcome string) {
	observe, _ := ctx.Value(modelAdmissionObserverKey{}).(func(ModelAdmissionEvent))
	if observe == nil {
		return
	}
	stage, _ := ctx.Value(usageStageKey).(string)
	event := ModelAdmissionEvent{ID: id, Stage: stage, QueuedMS: ticket.queued.UnixMilli(),
		QueueEndedMS: time.Now().UnixMilli(), Outcome: outcome}
	if !ticket.acquired.IsZero() {
		event.AcquiredMS = ticket.acquired.UnixMilli()
		event.QueueEndedMS = event.AcquiredMS
	}
	if !ticket.released.IsZero() {
		event.ReleasedMS = ticket.released.UnixMilli()
	}
	observe(event)
}

// withProviderRequestLimit 用途 为当前阶段绑定单案在途请求上限，与全局及单案名额叠加。
// 参数 ctx、limit 为阶段上下文和本阶段允许的单案请求数，零表示沿用原名额。
// 返回值 携带阶段上限的上下文。
func withProviderRequestLimit(ctx context.Context, limit int) context.Context {
	if limit <= 0 {
		return ctx
	}
	return context.WithValue(ctx, providerRequestLimitKey{}, limit)
}

// providerRequestLimit 用途 读取当前阶段绑定的单案请求上限。
// 参数 ctx 为模型请求上下文。
// 返回值 已绑定的阶段上限，未绑定时为零。
func providerRequestLimit(ctx context.Context) int {
	limit, _ := ctx.Value(providerRequestLimitKey{}).(int)
	return limit
}

// providerAdmit 用途 在模型调用前按案件公平等待全局名额，并在领到后再次检查租约。
// 参数 ctx 为当前请求，store 为可选租约源，缺省使用路由注册的租约校验。
// 返回值 带全局等待时间的上下文、归还名额的回调及取消或租约错误。
func (d *DeepSeek) providerAdmit(ctx context.Context, store ReviewCheckpoints) (context.Context, func(), error) {
	if d.provider == nil {
		return ctx, func() {}, nil
	}
	job, _ := ctx.Value(providerJobKey{}).(uint64)
	if job == 0 {
		job = d.provider.serial.Add(1)
	}
	var id string
	if ctx.Value(modelAdmissionObserverKey{}) != nil {
		id = rand.Text()
	}
	ticket, err := d.provider.acquireWithLimit(ctx, job, providerRequestLimit(ctx))
	if err != nil {
		observeModelAdmission(ctx, id, ticket, "cancelled_before_request")
		return ctx, nil, err
	}
	if store == nil {
		store, _ = ctx.Value(providerLeaseKey{}).(ReviewCheckpoints)
	}
	if store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			d.provider.release(ticket)
			observeModelAdmission(ctx, id, ticket, "lease_rejected")
			return ctx, nil, err
		}
	}
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.GlobalWaitMS = ticket.acquired.Sub(ticket.queued).Milliseconds()
	trace.GlobalSlotUnixMS = ticket.acquired.UnixMilli()
	trace.GlobalAdmissionID = id
	return context.WithValue(ctx, usageTraceKey, trace), func() {
		d.provider.release(ticket)
		observeModelAdmission(ctx, id, ticket, "released")
	}, nil
}

// withProviderLease 用途 将租约来源交给模型实际发送前的全局准入检查。
// 参数 ctx、store 分别为本次调用上下文和既有检查点服务。
// 返回值 启用全局上限时附带原租约来源的上下文。
func (d *DeepSeek) withProviderLease(ctx context.Context, store ReviewCheckpoints) context.Context {
	if d.provider == nil || store == nil {
		return ctx
	}
	return context.WithValue(ctx, providerLeaseKey{}, store)
}

// acquire 用途 排入等待队列，取消时原子移除请求或归还已取得的名额。
// 参数 ctx、job 为请求上下文和核验批次身份。
// 返回值 名额记录及等待取消错误。取消请求仍保留实际排队记录。
func (queue *providerAdmission) acquire(ctx context.Context, job uint64) (*providerTicket, error) {
	return queue.acquireWithLimit(ctx, job, 0)
}

// acquireWithLimit 用途 在单案名额内额外遵守当前阶段的并发上限。
// 参数 ctx、job、limit 为请求上下文、核验批次身份及阶段上限，零表示沿用单案名额。
// 返回值 名额记录及等待取消错误。
func (queue *providerAdmission) acquireWithLimit(ctx context.Context, job uint64, limit int) (*providerTicket, error) {
	ticket := &providerTicket{job: job, limit: max(limit, 0), ready: make(chan struct{}), queued: time.Now()}
	if err := ctx.Err(); err != nil {
		return ticket, err
	}
	queue.mu.Lock()
	queue.pending = append(queue.pending, ticket)
	queue.grantAvailable()
	queue.mu.Unlock()
	select {
	case <-ticket.ready:
		if err := ctx.Err(); err != nil {
			queue.release(ticket)
			return ticket, err
		}
		return ticket, nil
	case <-ctx.Done():
		queue.release(ticket)
		return ticket, ctx.Err()
	}
}

// release 用途 归还已领取名额或移除已取消的等候请求，并唤醒下一批次。
// 参数 ticket 为当前模型请求的名额记录。
// 返回值 无。
func (queue *providerAdmission) release(ticket *providerTicket) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if ticket.granted {
		ticket.granted = false
		ticket.released = time.Now()
		queue.running--
		queue.active[ticket.job]--
		if queue.active[ticket.job] == 0 {
			delete(queue.active, ticket.job)
		}
	} else {
		queue.pending = slices.DeleteFunc(queue.pending, func(candidate *providerTicket) bool {
			return candidate == ticket
		})
	}
	queue.grantAvailable()
}

// grantAvailable 用途 优先服务尚无在途请求且未达单案上限的案件，同优先条件按到达顺序。
// 参数 无，调用方持有队列锁。
// 返回值 无。
func (queue *providerAdmission) grantAvailable() {
	for queue.running < queue.limit {
		index := queue.nextEligible()
		if index < 0 {
			return
		}
		ticket := queue.pending[index]
		queue.pending = slices.Delete(queue.pending, index, index+1)
		queue.active[ticket.job]++
		queue.running++
		ticket.granted = true
		ticket.acquired = time.Now()
		close(ticket.ready)
	}
}

// nextEligible 用途 在单案名额内选出下一张可放行请求，先服务当前空闲的案件。
// 参数 无，调用方持有队列锁。
// 返回值 待放行请求的位置；所有等待案件均已达单案上限时返回 -1。
func (queue *providerAdmission) nextEligible() int {
	eligible := func(ticket *providerTicket) bool {
		limit := ticket.limit
		if queue.caseLimit > 0 && (limit <= 0 || queue.caseLimit < limit) {
			limit = queue.caseLimit
		}
		return limit <= 0 || queue.active[ticket.job] < limit
	}
	if index := slices.IndexFunc(queue.pending, func(ticket *providerTicket) bool {
		return queue.active[ticket.job] == 0 && eligible(ticket)
	}); index >= 0 {
		return index
	}
	return slices.IndexFunc(queue.pending, eligible)
}
