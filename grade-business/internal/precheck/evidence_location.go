package precheck

import (
	"log/slog"

	"grade-business/internal/filingaudit"
)

// locatePublishedEvidence 用途 在启用试运行时对终审引文做本地回查。
// 参数 run 为领取记录，docs 为已解析原件，result 为待持久化的终审输出。
// 返回值 无；仅标注引文和追加独立待核项，日志不包含材料或引文内容。
func (s *Service) locatePublishedEvidence(run *aiExecution, docs []filingaudit.Document,
	result *contentResult,
) {
	config, ok := s.assessor.(interface{ EvidenceLocationEnabled() bool })
	if !ok || !config.EvidenceLocationEnabled() {
		return
	}
	issues, counts := filingaudit.PublishEvidenceLocations(docs, result.checks, result.coverage, result.issues)
	result.issues = issues
	if run != nil {
		slog.Info("备案预审引文定位", "jobId", run.job, "verified", counts.Verified,
			"unverifiable", counts.Unverifiable, "not_checked", counts.NotChecked)
	}
}
