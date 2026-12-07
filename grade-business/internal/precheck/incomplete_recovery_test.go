package precheck

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

type incompleteReviewProbe struct {
	checkpointAssessorProbe
	gap                                        error
	until                                      int
	claims, originalReviews, supplementReviews int
}

// AssessWithCheckpoints 用途 模拟在同一批次恢复原件结果后只补查遗漏项。
// 参数 ctx、docs、progress、store 为审核上下文、合成原件、进度回调和实际检查点。
// 返回值 已有结论及本轮模拟审核缺项。
func (model *incompleteReviewProbe) AssessWithCheckpoints(ctx context.Context, docs []filingaudit.Document,
	_ filingaudit.Unit, progress filingaudit.BatchProgress, store filingaudit.ReviewCheckpoints,
) (filingaudit.BatchResult, error) {
	const stage = filingaudit.ComparingMaterials
	model.claims++
	key := strings.Repeat("c", 64)
	batch, hit, err := store.Load(ctx, key)
	if err != nil {
		return batch, err
	}
	if !hit {
		model.originalReviews++
		batch.Checks = []filingaudit.Result{timeoutCheckpointCheck(docs[1], 0)}
		if err := store.Save(ctx, key, batch); err != nil {
			return batch, err
		}
	}
	model.supplementReviews++
	if err := progress(stage, nil, len(docs)); err != nil {
		return batch, err
	}
	if model.claims <= model.until {
		batch.Coverage = &filingaudit.Coverage{Status: "partial"}
		batch.Coverage.Add(docs[1], "跨材料比对", "系统信息缺少有原件引用的结果")
		return batch, model.gap
	}
	for _, rule := range filingaudit.Rules() {
		if rule.ID != "assets" {
			batch.Checks = append(batch.Checks, filingaudit.Result{RuleID: rule.ID, Status: "manual",
				Message: "合成原件明确缺少用于下结论的业务证据"})
		}
	}
	return batch, nil
}

// TestIncompleteReviewReclaimsSameBatch 用途 验证技术缺项续审、累计预算和补查未成功时的终态。
// 参数 t 提供隔离数据库和合成预审资料。
// 返回值 无。
func TestIncompleteReviewReclaimsSameBatch(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		gap     error
		until   int
		claims  int
		message string
	}{
		{"缺项后恢复", filingaudit.ErrSummaryIncomplete, 1, 2, ""},
		{"持续缺项", filingaudit.ErrSummaryIncomplete, 10, maxPrecheckAttempts, "自动补审"},
		{"累计终审预算耗尽", fmt.Errorf("%w: %w: %w", filingaudit.ErrSummaryIncomplete,
			filingaudit.ErrSummaryBudgetExhausted, context.DeadlineExceeded), 10, 1, "累计时间上限"},
		{"整案请求预算耗尽", fmt.Errorf("%w: %w", filingaudit.ErrModelBatchBudget, context.DeadlineExceeded),
			10, 1, "整案模型预算"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			service, filing := checkpointTimeoutService(t, &checkpointTimeoutProbe{})
			model := &incompleteReviewProbe{gap: scenario.gap, until: scenario.until}
			service.WithAssessor(model)
			job, err := startAuthorized(t, service, filing)
			if err != nil {
				t.Fatal(err)
			}
			for claim := 1; claim <= scenario.claims; claim++ {
				if err := service.runOne(t.Context(), filing); err != nil {
					t.Fatal(err)
				}
				result, err := service.Get(t.Context(), filing, job.ID)
				if err != nil {
					t.Fatal(err)
				}
				if claim == scenario.claims {
					if result.Status != "succeeded" || result.FinishedAt == nil ||
						(scenario.message == "" && result.Fallback != "") ||
						!strings.Contains(result.Fallback, scenario.message) {
						t.Fatalf("预审未在本批次正确结案：状态 %s，说明 %q", result.Status, result.Fallback)
					}
					if scenario.message != "" {
						assertTimeoutPublishedEvidence(t, result)
					}
					continue
				}
				if result.Status != "running" || result.ResumeWaitStartedAt == nil ||
					!strings.Contains(result.Fallback, "自动补审") {
					t.Fatalf("技术缺项应保留运行中的原批次：状态 %s，说明 %q", result.Status, result.Fallback)
				}
				advanceIncompleteTestLease(t, service, job.ID, claim)
			}
			if model.claims != scenario.claims || model.originalReviews != 1 ||
				model.supplementReviews != scenario.claims {
				t.Fatalf("应仅补查缺项：领取 %d，独立审查 %d，补审 %d",
					model.claims, model.originalReviews, model.supplementReviews)
			}
		})
	}
}

// advanceIncompleteTestLease 用途 确认补审已移交租约且保留计数，跳过合成批次的退避等待。
// 参数 t、service、job、attempt 为测试、隔离预审服务、批次和应保留的领取次数。
// 返回值 无。
func advanceIncompleteTestLease(t *testing.T, service *Service, job string, attempt int) {
	t.Helper()
	tag, err := service.pool.Exec(t.Context(), `UPDATE filing_prechecks SET lease_until=now()-interval '1 second'
		WHERE id=$1 AND claim_token IS NULL AND attempt=$2 AND lease_until>statement_timestamp()`, job, attempt)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("补审应保留领取次数 %d：%v", attempt, err)
	}
}

// TestMaterialReadTimeoutIsBounded 用途 验证持续材料超时有明确终态，后续领取可在正文恢复后结案。
// 参数 t 提供隔离数据库和模拟材料读取错误。
// 返回值 无。
func TestMaterialReadTimeoutIsBounded(t *testing.T) {
	for _, until := range []int{1, maxPrecheckAttempts} {
		service, filing := checkpointTimeoutService(t, &checkpointTimeoutProbe{})
		source := service.content
		reads := 0
		service.content = func(ctx context.Context, id string, materials []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
			reads++
			if reads <= until {
				return nil, filingaudit.Unit{}, context.DeadlineExceeded
			}
			return source(ctx, id, materials)
		}
		service.WithAssessor(&incompleteReviewProbe{})
		job, err := startAuthorized(t, service, filing)
		if err != nil {
			t.Fatal(err)
		}
		for claim := 1; claim <= min(until+1, maxPrecheckAttempts); claim++ {
			if err := service.runOne(t.Context(), filing); err != nil {
				t.Fatal(err)
			}
			result, err := service.Get(t.Context(), filing, job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if claim < maxPrecheckAttempts && claim <= until {
				if result.Status != "running" || result.ResumeWaitStartedAt == nil {
					t.Fatalf("可恢复的读取超时应保留同一批次：状态 %s", result.Status)
				}
				advanceIncompleteTestLease(t, service, job.ID, claim)
				continue
			}
			want := "succeeded"
			if until == maxPrecheckAttempts {
				want = "failed"
			}
			if result.Status != want || result.FinishedAt == nil ||
				(want == "failed" && !strings.Contains(result.Failure, "材料正文")) {
				t.Fatalf("材料超时终态有误：状态 %s，详情 %q", result.Status, result.Failure)
			}
		}
	}
}
