package precheck

import (
	"context"
	"time"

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
	result := s.localInitialReview(run.findings, docs, plan)
	tag, err := s.pool.Exec(ctx, `UPDATE filing_prechecks
		SET initial_review=$3,unit_fingerprint=$4 `+currentPrecheckClaim,
		run.job, run.claim, result, run.unitKey)
	if err == nil && tag.RowsAffected() == 0 {
		return errAIInputSuperseded
	}
	return err
}

// localInitialReview 用途 为提交响应和后台执行使用同一套首版发布口径。
// 参数 findings、docs、plan 为必传件核验、同批材料及本地检查计划。
// 返回值 可保存及立即展示的首版核验结果。
func (s *Service) localInitialReview(findings []Finding, docs []filingaudit.Document,
	plan []filingaudit.AuditSubcheck,
) InitialReview {
	var review InitialReview
	review.Findings = findings
	if s.prepareContent != nil {
		review.Coverage, review.ConfirmedIssues = filingaudit.InitialPreparedAuditReview(docs, plan)
	} else {
		review.Coverage, review.ConfirmedIssues = filingaudit.InitialAuditReview(docs, plan)
	}
	return review
}

// queuedReviewForSnapshot 用途 复用同版本热特征立即生成首版，冷材料直接走后台准备。
// 参数 ctx、filing、snapshot、findings 为当前提交、材料快照及必传件核验结果。
// 返回值 提交首版以及用于失效判断的单位快照指纹，冷材料的指纹为空。
func (s *Service) queuedReviewForSnapshot(ctx context.Context, filing string,
	snapshot Snapshot, findings []Finding,
) (InitialReview, string) {
	if s.prepareContent == nil {
		return queuedInitialReview(findings), ""
	}
	bounded, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	docs, unit, err := s.readPreparedSnapshot(bounded, filing, snapshot.Materials, &snapshot.Revision)
	if err != nil {
		return queuedInitialReview(findings), ""
	}
	docs = includeUnreadableMaterials(filingaudit.FilingReviewMaterials(docs), snapshot.Materials)
	plan := filingaudit.PlanAuditSubchecks(docs, unit)
	plan = append(plan, filingaudit.PlanLocalSealChecks(docs, unit)...)
	review := s.localInitialReview(findings, docs, plan)
	if bounded.Err() != nil {
		return queuedInitialReview(findings), ""
	}
	return review, unitFingerprint(unit)
}
