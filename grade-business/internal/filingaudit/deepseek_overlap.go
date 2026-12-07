package filingaudit

import (
	"context"
	"slices"
	"sync"
)

type comparisonOverlapKey struct{}
type earlyComparisonCallKey struct{}

type earlyComparisonResult struct {
	checks []Result
	err    error
}

type earlyComparison struct {
	ctx    context.Context
	cancel context.CancelFunc
	key    string
	done   chan earlyComparisonResult
	worker sync.WaitGroup
}

// withComparisonOverlap 用途 给一个批次配置受全局准入保护的有限阶段交叠。
// 参数 ctx、docs 为整案上下文及已解析的候选主材料。
// 返回值 包含交叠状态的上下文和批次结束时的清理函数。
func (d *DeepSeek) withComparisonOverlap(ctx context.Context, docs []Document) (context.Context, func()) {
	if !d.config.OverlapReviewStages || d.provider == nil || len(docs) < 3 || d.batchBudgetConfigured() {
		return ctx, func() {}
	}
	worker, cancel := context.WithCancel(ctx)
	state := &earlyComparison{ctx: worker, cancel: cancel}
	return context.WithValue(ctx, comparisonOverlapKey{}, state), func() {
		state.cancel()
		state.worker.Wait()
	}
}

// serializedModelUsage 用途 串行化同一批次的模型回执观察器，允许独立审核和提前比较共享。
// 参数 ctx 为包含原用量观察器的批次上下文。
// 返回值 带同步观察器的上下文；没有观察器时保持原上下文。
func serializedModelUsage(ctx context.Context) context.Context {
	observe, _ := ctx.Value(usageObserverKey).(func(context.Context, Usage))
	if observe == nil {
		return ctx
	}
	var mu sync.Mutex
	return WithUsageObserver(ctx, func(callCtx context.Context, usage Usage) {
		mu.Lock()
		defer mu.Unlock()
		observe(callCtx, usage)
	})
}

// overlappingComparison 用途 识别与独立审核交叠的跨材料分组，限制其只占一个案内名额。
// 参数 ctx 为模型执行上下文。
// 返回值 处于提前比较时为真。
func overlappingComparison(ctx context.Context) bool {
	active, _ := ctx.Value(earlyComparisonCallKey{}).(bool)
	return active
}

// startEarlyComparison 用途 在所有先决业务证据已知时试验提前启动一个已就绪的报告比较。
// 参数 ctx、docs、verified、unit、store 为批次状态、当前原件、已确认材料、名录和共享检查点。
// 返回值 无，结果仍在正式对照阶段按原有顺序归并。
func (d *DeepSeek) startEarlyComparison(ctx context.Context, docs []Document,
	verified []reviewedDocument, unit Unit, store ReviewCheckpoints,
) {
	state, _ := ctx.Value(comparisonOverlapKey{}).(*earlyComparison)
	if state == nil || state.done != nil || state.ctx.Err() != nil {
		return
	}
	report, form, ok := earlyComparisonPair(docs, verified)
	if !ok {
		return
	}
	state.key = earlyComparisonInput(report, []reviewedDocument{form})
	if state.key == "" {
		return
	}
	done := make(chan earlyComparisonResult, 1)
	state.done = done
	state.worker.Go(func() {
		workCtx := context.WithValue(state.ctx, earlyComparisonCallKey{}, true)
		workCtx = withAuditBarrier(workCtx, []string{ReviewingMaterials}, report.doc, form.doc)
		checks, err := d.followupDocument(workCtx, report, []reviewedDocument{form}, unit, store,
			func(string) error { return workCtx.Err() })
		done <- earlyComparisonResult{checks, err}
	})
}

// earlyComparisonPair 用途 选择无需长文或视觉补查、原件归属明确且已完成单件审核的唯一双边材料。
// 参数 docs、verified 为已解析原件和已通过单件检查点的材料。
// 返回值 可以提前核对的报告、备案表和确定性标记。
func earlyComparisonPair(docs []Document, verified []reviewedDocument) (reviewedDocument, reviewedDocument, bool) {
	var forms, reports []Document
	for _, doc := range docs {
		if doc.Kind == form {
			forms = append(forms, doc)
		} else if doc.Kind == report {
			reports = append(reports, doc)
		}
	}
	if len(forms) != 1 || len(reports) < 2 {
		return reviewedDocument{}, reviewedDocument{}, false
	}
	matched := identityReportForForm(forms[0], forms, reports)
	if matched.Kind != report || matched.AttachmentID == "" ||
		!sameDateComparisonObject(forms[0], matched) {
		return reviewedDocument{}, reviewedDocument{}, false
	}
	lookup := func(key materialKey) reviewedDocument {
		index := slices.IndexFunc(verified, func(file reviewedDocument) bool {
			return file.doc.materialKey() == key
		})
		if index < 0 {
			return reviewedDocument{}
		}
		return verified[index]
	}
	left, right := lookup(forms[0].materialKey()), lookup(matched.materialKey())
	return right, left, reviewReadyForOverlap(left) && reviewReadyForOverlap(right)
}

// reviewReadyForOverlap 用途 检查单件已完成，以及现有窗口和视觉路径是否还会修改其证据。
// 参数 file 为已登记的单件结果。
// 返回值 无额外材料依赖时为真。
func reviewReadyForOverlap(file reviewedDocument) bool {
	if file.doc.Kind == "" || file.doc.UnreadableReason != "" || !reusableRuleChecks(file.checks, documentRules(file.doc.Kind)) ||
		isLongReviewText(file.doc) || len(pendingVisualImages(file)) != 0 || len(file.doc.VisualGaps) != 0 ||
		len(topologyOCRSources(file.doc, nil)) != 0 {
		return false
	}
	_, truncated := prepareAISources(file.doc)
	return !truncated
}

// earlyComparisonInput 用途 用原件和实际单件结果标记提前比较的输入。
// 参数 file、forms 为当前报告及全部已获证的配对备案表。
// 返回值 仅在正式执行输入不变时可接受的摘要。
func earlyComparisonInput(file reviewedDocument, forms []reviewedDocument) string {
	reviews := make([]any, 0, (len(forms)+1)*2)
	for _, reviewed := range slices.Concat([]reviewedDocument{file}, forms) {
		reviews = append(reviews, reviewed.doc, BatchResult{Checks: reviewed.checks})
	}
	key, _ := fingerprint(reviews...)
	return key
}

// consumeEarlyComparison 用途 当正式阶段输入仍一致时接收提前取得的模型结论和错误。
// 参数 ctx、file、forms 为当前任务、报告和已稳定备案表。
// 返回值 原路径等价的检查结果、错误及是否可复用。
func consumeEarlyComparison(ctx context.Context, file reviewedDocument, forms []reviewedDocument) ([]Result, error, bool) {
	state, _ := ctx.Value(comparisonOverlapKey{}).(*earlyComparison)
	if file.doc.Kind != report || state == nil || state.done == nil || earlyComparisonInput(file, forms) != state.key {
		return nil, nil, false
	}
	done := state.done
	state.done = nil
	select {
	case <-ctx.Done():
		return nil, ctx.Err(), true
	case result := <-done:
		return result.checks, result.err, true
	}
}
