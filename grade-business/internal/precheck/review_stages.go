package precheck

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
)

// ReviewStage 是同一备案预审批次的固定流程节点。
type ReviewStage struct {
	Stage      string `json:"stage"`
	Label      string `json:"label"`
	Status     string `json:"status"`
	DurationMS *int64 `json:"durationMs,omitempty"`
	Reason     string `json:"reason,omitempty"`
	ImageCount int64  `json:"imageCount,omitempty"`
}

var fixedReviewStages = [...]ReviewStage{
	{Stage: "queued", Label: "首次排队"}, {Stage: "materials", Label: "读取材料"},
	{Stage: filingaudit.ReviewingMaterials, Label: "独立审核"},
	{Stage: filingaudit.ObservingImages, Label: "图像核验"},
	{Stage: filingaudit.SummarizingReview, Label: "汇总终审"},
}

// reviewStages 用途 将实际任务状态和视觉核验计量投影到恒定的五段流程。
// 参数 job、vision、images、imageDuration 为本批进度、视觉开关、已核图数及实测耗时。
// 返回值 顺序固定的任务阶段。仅对已经结束的未执行节点标记跳过。
func reviewStages(job Job, vision bool, images, imageDuration int64, diagnostics ...string) []ReviewStage {
	nodes := append([]ReviewStage(nil), fixedReviewStages[:]...)
	terminal := job.Status == "succeeded" || job.Status == "failed" || job.Status == "cancelled"
	active := job.Stage
	switch active {
	case "local_rules", "fallback", filingaudit.ComparingMaterials:
		active = filingaudit.SummarizingReview
	case "":
		if job.Status == "queued" {
			active = "queued"
		}
	}
	for i := range nodes {
		node := &nodes[i]
		duration, reached := job.StageDurationsMS[node.Stage]
		node.Status = "pending"
		switch {
		case active == node.Stage && !terminal:
			node.Status = "current"
		case node.Stage == filingaudit.ObservingImages:
			switch {
			case images > 0:
				node.Status, node.ImageCount = "completed", images
				node.DurationMS = new(max(duration, imageDuration))
				node.Reason = fmt.Sprintf("已核验 %d 张图像", images)
			case terminal && reached:
				node.Status, node.DurationMS = "completed", &duration
				node.Reason = "图像核验已执行，未获取可确认的识别结果"
			case terminal:
				node.Status, node.DurationMS = "skipped", new(int64(0))
				node.Reason = "无图像（已跳过）"
				if !vision {
					node.Reason = "视觉核验未开启"
				} else if job.Status != "succeeded" {
					node.Reason = "本批任务未执行图像核验"
				}
				if len(diagnostics) != 0 && strings.TrimSpace(diagnostics[0]) != "" {
					node.Reason = diagnostics[0]
				}
			}
		case reached:
			node.Status, node.DurationMS = "completed", &duration
		case terminal && job.Status == "succeeded" && node.Stage == filingaudit.SummarizingReview:
			node.Status = "completed"
		case terminal:
			node.Status, node.DurationMS = "skipped", new(int64(0))
		}
	}
	return nodes
}

// visionStageDiagnostic 用途 从独立的运行状态选取图像核验跳过原因。
// 参数 coverage 为批次覆盖记录，configuredReason 为当前部署的技术配置诊断。
// 返回值 优先使用当次批次已记下的原因，旧批次回退至部署诊断。
func visionStageDiagnostic(coverage *filingaudit.Coverage, configuredReason string) string {
	if coverage != nil && strings.TrimSpace(coverage.VisionSkipReason) != "" {
		return coverage.VisionSkipReason
	}
	return configuredReason
}

// setReviewStages 用途 读取本批视觉实发记录并设置公开流程节点。
// 参数 ctx、job 为已鉴权的读取上下文及本次预审批次。
// 返回值 读取模型图像计量的数据库错误。
func (s *Service) setReviewStages(ctx context.Context, job *Job) error {
	var images, duration int64
	vision, ok := s.assessor.(interface{ FilingVisionEnabled() bool })
	if job.Status == "succeeded" || job.Status == "failed" {
		err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT coalesce(nullif(call_trace->>'inputDigest',''),id::text))
			FILTER (WHERE outcome='success' AND call_trace->>'imageCount'='1'), COALESCE(max(duration_ms),0)
			FROM filing_precheck_ai_usage WHERE job_id=$1 AND stage='deepseek_vision'`, job.ID).Scan(&images, &duration)
		if err != nil {
			return err
		}
	}
	configuredReason := ""
	if reporter, ok := s.assessor.(interface{ VisionDiagnostic() string }); ok {
		configuredReason = reporter.VisionDiagnostic()
	}
	diagnostic := visionStageDiagnostic(job.Coverage, configuredReason)
	if job.Coverage != nil {
		var seals []filingaudit.Evidence
		for _, item := range job.Coverage.Subchecks {
			if item.RuleID != "seals" || item.Status != "checked" {
				continue
			}
			for _, ref := range item.Evidence {
				if ref.Kind == "image" && ref.PDFAnchor.Normalized.Page > 0 && !slices.Contains(seals, ref) {
					seals = append(seals, ref)
				}
			}
		}
		images += int64(len(seals))
	}
	job.ReviewStages = reviewStages(*job, ok && vision.FilingVisionEnabled(), images, duration, diagnostic)
	return nil
}
