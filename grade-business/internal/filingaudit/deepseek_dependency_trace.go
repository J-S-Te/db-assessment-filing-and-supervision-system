package filingaudit

import (
	"context"
	"slices"
	"sync"
)

type auditTraceKey struct{}
type auditDependencyKey struct{}
type auditConversationKey struct{}

type auditTraceCompletion struct {
	stage, material, call string
}

type auditTraceState struct {
	mu   sync.Mutex
	done []auditTraceCompletion
}

type auditConversationTrace struct {
	previous string
}

// withAuditDependencyCapture 用途 将供应商调用的真实依赖和已完成物理尝试关联到现有计量。
// 参数 ctx 为包含预审用量写入器的批次上下文。
// 返回值 带独立轨迹记录的上下文。没有计量回调时直接沿用输入。
func withAuditDependencyCapture(ctx context.Context) context.Context {
	observe, _ := ctx.Value(usageObserverKey).(func(context.Context, Usage))
	if observe == nil {
		return ctx
	}
	state := &auditTraceState{}
	ctx = context.WithValue(ctx, auditTraceKey{}, state)
	return WithUsageObserver(ctx, func(callCtx context.Context, usage Usage) {
		state.finish(usage)
		observe(callCtx, usage)
	})
}

// withAuditTraceMaterial 用途 在不记录原件名称的情况下关联同一材料的阶段调用。
// 参数 ctx、doc 为任务上下文和当前材料。
// 返回值 含已脱敏材料摘要的上下文。
func withAuditTraceMaterial(ctx context.Context, doc Document) context.Context {
	if ctx.Value(auditTraceKey{}) == nil {
		return ctx
	}
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.MaterialDigest = auditTraceMaterial(doc)
	return context.WithValue(ctx, usageTraceKey, trace)
}

// auditTraceMaterial 用途 计算不含原文的材料位置摘要用于运行轨迹。
// 参数 doc 为具有当前附件和材料范围身份的文件。
// 返回值 稳定的材料位置摘要。
func auditTraceMaterial(doc Document) string {
	key, _ := fingerprint(doc.AttachmentID, doc.FileName, doc.ScopeID)
	return key
}

// withAuditBarrier 用途 在真实阶段边界登记已发生的前置请求，不根据时序推断并行依赖。
// 参数 ctx、stages、materials 为批次上下文、此前完成的阶段以及可选的具体所依赖原件。
// 返回值 仅包含来自指定阶段和材料的物理前置调用编号的上下文。
func withAuditBarrier(ctx context.Context, stages []string, materials ...Document) context.Context {
	state, _ := ctx.Value(auditTraceKey{}).(*auditTraceState)
	if state == nil {
		return ctx
	}
	digests := make([]string, 0, len(materials))
	for _, doc := range materials {
		digests = append(digests, auditTraceMaterial(doc))
	}
	state.mu.Lock()
	calls := make([]string, 0, len(state.done))
	for _, completed := range state.done {
		if slices.Contains(stages, completed.stage) &&
			(len(digests) == 0 || slices.Contains(digests, completed.material)) {
			calls = append(calls, completed.call)
		}
	}
	state.mu.Unlock()
	return context.WithValue(ctx, auditDependencyKey{}, calls)
}

// withAuditConversationTrace 用途 给同一顺序模型会话的首发及其重试分配独立的物理前驱记录。
// 参数 ctx 为即将启动一个独立请求会话的上下文。
// 返回值 带会话内物理调用关系的上下文，未启用计量时直接返回输入。
func withAuditConversationTrace(ctx context.Context) context.Context {
	if ctx.Value(usageObserverKey) == nil {
		return ctx
	}
	return context.WithValue(ctx, auditConversationKey{}, &auditConversationTrace{})
}

// addAuditTraceDependencies 用途 关联任务明确的阶段前置调用和同义务的前次物理尝试。
// 参数 ctx、trace 为调用生命周期和实际计量记录。
// 返回值 无，不把尚未完成计量的请求视为已知前置。
func addAuditTraceDependencies(ctx context.Context, trace *ModelCallTrace) {
	barrier, _ := ctx.Value(auditDependencyKey{}).([]string)
	trace.Dependencies = slices.Clone(barrier)
	if conversation, _ := ctx.Value(auditConversationKey{}).(*auditConversationTrace); conversation != nil {
		if conversation.previous != "" && !slices.Contains(trace.Dependencies, conversation.previous) {
			trace.Dependencies = append(trace.Dependencies, conversation.previous)
		}
		conversation.previous = trace.CallID
	}
	trace.EarlyComparison = overlappingComparison(ctx)
}

// finish 用途 登记完成本地计量的请求，供已就绪的阶段读取实际前置调用。
// 参数 usage 为已获得供应商结果或明确观察到客户端终止的调用。
// 返回值 无，未知供应商用量继续由现有账本独立记录。
func (state *auditTraceState) finish(usage Usage) {
	if usage.Trace == nil || usage.Trace.CallID == "" {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	trace := usage.Trace
	state.done = append(state.done, auditTraceCompletion{usage.Stage, trace.MaterialDigest, trace.CallID})
}
