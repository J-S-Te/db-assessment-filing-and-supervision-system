package precheck

import (
	"context"
	"errors"
	"testing"

	"grade-business/internal/filingaudit"
)

type tracePartialQuality struct{ industryAssessor }

// ReviewQuality 用途 模拟部分窗口成功和另一个窗口超时。
// 参数 ctx 与 docs 为测试调用上下文和原件。
// 返回值 已确认的质量问题和模拟超时。
func (tracePartialQuality) ReviewQuality(
	_ context.Context, _ []filingaudit.Document,
) (filingaudit.QualityReview, error) {
	return filingaudit.QualityReview{Status: "partial", Findings: []filingaudit.QualityFinding{
		{Message: "正文错字"},
	}}, errors.New("窗口超时")
}

// TestTracePartialQualityRetained 用途 确认终审服务保留部分成功窗口的质量结果。
// 参数 t 为测试环境。
// 返回值 无。
func TestTracePartialQualityRetained(t *testing.T) {
	svc := Service{assessor: &tracePartialQuality{}}
	var result filingaudit.BatchResult
	svc.attachSemanticQuality(t.Context(), &result, nil)
	if result.Quality == nil || result.Quality.Status != "partial" || len(result.Quality.Findings) != 1 {
		t.Fatalf("应保留已核验的正文情况：%+v", result.Quality)
	}
}

// TestTraceVisionReasonUsesTechnicalDiagnostic 用途 确认图像核验节点使用技术状态而不是审阅意见。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceVisionReasonUsesTechnicalDiagnostic(t *testing.T) {
	job := Job{Status: "succeeded", Coverage: &filingaudit.Coverage{Gaps: []filingaudit.CoverageGap{{
		Kind: filingaudit.GapKindVisualUnverified, Reason: "请核对图中的平台名称、保护等级和备案编号。",
	}}}}
	const missingModel = "未配置视觉模型"
	nodes := reviewStages(job, false, 0, 0, visionStageDiagnostic(job.Coverage, missingModel))
	if nodes[3].Status != "skipped" || nodes[3].Reason != missingModel {
		t.Fatalf("应显示实际配置原因：%+v", nodes[3])
	}
	job.Coverage.VisionSkipReason = "图像已定位，本批未授权外发目标图"
	nodes = reviewStages(job, true, 0, 0, visionStageDiagnostic(job.Coverage, ""))
	if nodes[3].Reason != job.Coverage.VisionSkipReason {
		t.Fatalf("应显示批次授权状态：%+v", nodes[3])
	}
}
