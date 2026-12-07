package filingaudit

import (
	"path/filepath"
	"strings"
)

const windowOutputTrialProtocol = "window-output-trial-v1"
const windowIndependentEvidenceReserve = 4 << 10

// firstWindowGroupRequest 用途 为包含多项独立证据的完整窗口规则组安排首发输出余量。
// 参数 wire、file、plan、rules 为原始请求、所属文档、窗口计划和本组规则。
// 返回值 保持原材料、规则和推理档位的请求及编码错误。
func (d *DeepSeek) firstWindowGroupRequest(wire []byte, file Document, plan documentWindowPlan, rules []Rule) ([]byte, error) {
	budget := windowGroupOutputBudget(file.Kind, rules)
	if !d.config.TrialWindowOutputBudget || plan.tracker.truncated || plan.meta.MissingTableRelations != 0 ||
		file.UnreadableReason != "" ||
		!strings.EqualFold(filepath.Ext(file.FileName), ".docx") || d.config.maxTokensExplicit ||
		file.Kind == report && d.config.ReportMaxTokens != 0 || len(rules) < 5 {
		return d.expandDefaultDocumentOutputBudget(wire, file.Kind, budget)
	}
	independentEvidenceRules := 0
	for _, rule := range rules {
		switch rule.ID {
		case "assets", "business_description", "carried_data", "protection_level":
			independentEvidenceRules++
		}
	}
	if independentEvidenceRules >= 3 {
		// 这些规则要保留逐项缺陷及各自引文，不能共用一个结论或只为节省输出而拆原文。
		budget += windowIndependentEvidenceReserve
	}
	return d.expandDefaultDocumentOutputBudget(wire, file.Kind, budget)
}
