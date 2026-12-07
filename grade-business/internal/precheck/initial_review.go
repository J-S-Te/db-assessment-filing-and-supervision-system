package precheck

import (
	"context"

	"grade-business/internal/filingaudit"
)

// InitialReview 保存当前批次在后台完成前可以展示的材料检查、回执及明确缺陷。
type InitialReview struct {
	Findings        []Finding             `json:"findings,omitempty"`
	Coverage        *filingaudit.Coverage `json:"coverage"`
	ConfirmedIssues []filingaudit.Issue   `json:"confirmedIssues,omitempty"`
}

// queuedInitialReview 用途 提交预审时生成可以立即展示的材料检查及待核范围。
// 参数 findings 为按提交时的材料快照和政策核对的必传材料结果。
// 返回值 保留真实材料检查结果的排队首版。
func queuedInitialReview(findings []Finding) InitialReview {
	coverage := &filingaudit.Coverage{Status: "partial"}
	coverage.Add(filingaudit.Document{}, "材料正文与跨材料比对", "等待读取材料，后台将继续审核")
	return InitialReview{Findings: findings, Coverage: coverage}
}

// saveInitialReview 用途 在启动模型审核前保存本地已核回执与待核范围。
// 参数 ctx、run 为当前执行上下文和领取记录，docs、plan 为同批原件和本地子项回执。
// 返回值 保存或领取校验错误，首版保存后继续正常预审流程。
func (s *Service) saveInitialReview(ctx context.Context, run *aiExecution,
	docs []filingaudit.Document, plan []filingaudit.AuditSubcheck,
) error {
	coverage, issues := filingaudit.InitialAuditReview(docs, plan)
	result := InitialReview{Findings: run.findings, Coverage: coverage, ConfirmedIssues: issues}
	tag, err := s.pool.Exec(ctx, `UPDATE filing_prechecks
		SET initial_review=$3,unit_fingerprint=$4 `+currentPrecheckClaim,
		run.job, run.claim, result, run.unitKey)
	if err == nil && tag.RowsAffected() == 0 {
		return errAIInputSuperseded
	}
	return err
}
