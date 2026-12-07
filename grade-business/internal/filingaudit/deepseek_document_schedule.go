package filingaudit

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// groupDenseInitialReview 用途 根据整件实际输入和需核验原文密度选择首发路径。
// 参数 doc、unit 为本件原文和绑定名录。
// 返回值 整件输出有较大截断风险时为真，规则范围和推理档位保持一致。
func (d *DeepSeek) groupDenseInitialReview(doc Document, unit Unit) bool {
	const denseSourceCount = 64
	const groupedRequestBytes = 72 << 10
	sources, truncated := prepareAISources(doc)
	if len(sources) >= denseSourceCount {
		return true
	}
	wire, err := d.requestBody(sources, unit, doc.Kind, truncated)
	return err == nil && len(wire) >= groupedRequestBytes
}

type documentGroupOutcome struct {
	checks   []Result
	coverage documentWindowCoverage
	err      error
}

// assessDocumentRuleGroups 用途 并行受理同件独立规则组，实际请求共用本批模型名额。
// 参数 ctx、store、scope 为任务、检查点和材料范围，groups、limit、progress、assess 为规则组、独审名额、进度和审核器。
// 返回值 按规则目录合并的结论及错误，只有通过校验的覆盖会进入下一阶段。
func assessDocumentRuleGroups(ctx context.Context, store ReviewCheckpoints, scope string,
	groups []ruleGroup, limit int, progress groupProgress, assess groupedAssessment,
) ([]Result, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	outcomes := make([]documentGroupOutcome, len(groups))
	queue := make(chan int, len(groups))
	for index := range groups {
		queue <- index
	}
	close(queue)
	var workers sync.WaitGroup
	var progressLock sync.Mutex
	completed := make([]int, len(groups))
	workersCount := limit
	if workersCount <= 0 || workersCount > len(groups) {
		workersCount = len(groups)
	}
	for range workersCount {
		workers.Go(func() {
			for index := range queue {
				if ctx.Err() != nil {
					return
				}
				coverage := make(documentWindowCoverage)
				groupCtx := withDocumentWindowCoverage(ctx, coverage)
				notify := documentGroupProgress(progress, &progressLock, completed, index)
				checks, err := assessOneGroup(groupCtx, store, scope, groups[index], 0, notify, assess)
				outcomes[index] = documentGroupOutcome{checks, coverage, err}
				progressLock.Lock()
				completed[index] = max(completed[index], len(checks))
				progressLock.Unlock()
				if err != nil && !errors.Is(err, ErrModelBatchBudget) && !recoverableGroupError(err) {
					cancel(err)
				}
			}
		})
	}
	workers.Wait()
	return mergeDocumentGroupOutcomes(ctx, outcomes)
}

// documentGroupProgress 用途 序列化同一材料的分组进度事件。
// 参数 progress、lock、completed、index 为原回调、保护锁、各组完成数和本组位置。
// 返回值 带当前组和整件完成数的回调，无进度订阅时为空。
func documentGroupProgress(progress groupProgress, lock *sync.Mutex, completed []int, index int) groupProgress {
	if progress == nil {
		return nil
	}
	return func(label string, done, total int) error {
		lock.Lock()
		defer lock.Unlock()
		completed[index] = max(completed[index], done)
		count := 0
		for _, value := range completed {
			count += value
		}
		return progress(label, count, total)
	}
}

// mergeDocumentGroupOutcomes 用途 按组序合并已验结论与原文覆盖，避免并行完成顺序改变结果。
// 参数 ctx、outcomes 为材料阶段上下文和按固定组顺序记录的结果。
// 返回值 排序后的已核规则和本阶段中断原因。
func mergeDocumentGroupOutcomes(ctx context.Context, outcomes []documentGroupOutcome) ([]Result, error) {
	coverage, _ := ctx.Value(documentWindowCoverageKey{}).(documentWindowCoverage)
	accepted := make(map[string]Result, len(catalog))
	var deferred error
	for _, result := range outcomes {
		putRuleResults(accepted, result.checks)
		mergeDocumentWindowCoverage(coverage, result.coverage)
		deferred = errors.Join(deferred, result.err)
	}
	if cause := context.Cause(ctx); cause != nil {
		deferred = cause
	}
	return orderedRules(accepted, catalog), deferred
}

// mergeDocumentWindowCoverage 用途 对同一原文位置归并各组已经核对的规则。
// 参数 current、saved 为当前材料覆盖与一组已经持久化或新取得的覆盖。
// 返回值 无。各分组仍保留自己的规则回执。
func mergeDocumentWindowCoverage(current, saved documentWindowCoverage) {
	if current == nil {
		return
	}
	for key, ruleIDs := range saved {
		for _, id := range ruleIDs {
			if !slices.Contains(current[key], id) {
				current[key] = append(current[key], id)
			}
		}
	}
}
