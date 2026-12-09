package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
)

const legacyReportOutputTokens = 24 << 10
const wideWindowOutputTokens = 20 << 10
const wideFormEvidenceOutputTokens = 24 << 10
const objectOrDateOutputTokens = 8 << 10
const identityFieldOutputTokens = 12 << 10

const conciseOutputPrompt = "保留要求的完整 JSON 和规则项，理由只写结论、关键依据与待复核事项。证据只引用必要短句，省略重复说明。"

// reasoningForRules 用途 按当前规则难度选档，再应用部署配置的最高推理强度。
// 参数 stage 为请求阶段，rules 为本轮实际核对的规则。
// 返回值 发给 DeepSeek 的思考档，none 关闭思考。
func (d *DeepSeek) reasoningForRules(stage string, rules []Rule) string {
	if stage == SummarizingReview && d.config.SummaryReasoningEffort != "" {
		return d.config.SummaryReasoningEffort
	}
	ceiling := d.config.DocumentReasoningEffort
	if stage == SummarizingReview {
		ceiling = d.config.ReasoningEffort
	}
	levels := []string{"none", "low", "high", "max"}
	tier := 0
	for _, rule := range rules {
		switch rule.ID {
		case "object_number", "classification_date", "responsible_person":
			if stage != ReviewingMaterials {
				tier = max(tier, 1)
			}
		case SystemInformationRuleID, UnitInformationRuleID, "responsible_entity":
			tier = max(tier, 1)
		default:
			tier = max(tier, 2)
		}
	}
	if len(rules) == 1 && rules[0].ID == "protection_level" {
		tier = 3
	}
	if len(rules) == 0 {
		tier = 2 // 图像和未单独分组的综合核验需要语义判断。
	}
	for index, level := range levels {
		if level == ceiling {
			return levels[min(tier, index)]
		}
	}
	return levels[tier]
}

// outputBudget 用途为按阶段读取显式输出额度，未设置时沿用通用配置。
// 参数 phase 为材料类别或汇总阶段。
// 返回值 本次调用的最大输出 token 数。
func (d *DeepSeek) outputBudget(phase string) int {
	switch phase {
	case report:
		if d.config.ReportMaxTokens > 0 {
			return d.config.ReportMaxTokens
		}
	case SummarizingReview:
		if d.config.SummaryMaxTokens > 0 {
			return d.config.SummaryMaxTokens
		}
	}
	return d.config.MaxTokens
}

// initialRuleOutput 用途 精简确定性单项的首发输出，保留显式额度和截断恢复余量。
// 参数 phase、rules、instructions 分别为材料类别或终审阶段、本轮规则及现有系统指令。
// 返回值 保留原核验约束的系统指令和首发最大输出 token 数。
func (d *DeepSeek) initialRuleOutput(phase string, rules []Rule, instructions string) (string, int) {
	budget := d.outputBudget(phase)
	if len(rules) != 1 {
		return instructions, budget
	}

	var limit int
	switch rules[0].ID {
	case "object_number", "classification_date":
		limit = objectOrDateOutputTokens
	case SystemInformationRuleID, UnitInformationRuleID:
		// 对象名称、名录字段和同角色名称分别需要独立引文。
		limit = identityFieldOutputTokens
	default:
		return instructions, budget
	}

	explicitPhase := phase == report && d.config.ReportMaxTokens > 0 ||
		phase == SummarizingReview && d.config.SummaryMaxTokens > 0
	if !explicitPhase && !d.config.maxTokensExplicit && budget == defaultDeepSeekConfig().MaxTokens &&
		d.retryOutputBudget() >= budget {
		budget = min(budget, limit)
	}
	if !strings.HasSuffix(instructions, conciseOutputPrompt) {
		instructions += "\n输出要求：逐项保留独立差异及其必要出处。" + conciseOutputPrompt
	}
	return instructions, budget
}

// increaseOutputBudget 用途为重试一次输出截断，保留原件及校验协议并精简生成内容。
// 参数 wire 为首次已构建的 Chat Completions 请求。
// 返回值 增加输出额度的请求，或请求序列化错误。
func (d *DeepSeek) increaseOutputBudget(wire []byte) ([]byte, error) {
	return setReviewOutputBudget(wire, d.retryOutputBudget(), "重试输出")
}

// expandLegacyReportOutputBudget 用途 为内网回归中容易截断的旧版 Word 整件报告提高首发额度。
// 参数 wire 为已构建的旧版定级报告请求。
// 返回值 保留显式专用额度及推理档位的请求，或请求序列化错误。
func (d *DeepSeek) expandLegacyReportOutputBudget(wire []byte) ([]byte, error) {
	return d.expandDefaultDocumentOutputBudget(wire, report, legacyReportOutputTokens)
}

// expandDefaultDocumentOutputBudget 用途 为易截断的文档请求增加仍在配置约束内的首发余量。
// 参数 wire、kind、target 为已构建请求、材料类别和建议的首发额度。
// 返回值 保留原证据、推理档位和显式额度的请求，或请求序列化错误。
func (d *DeepSeek) expandDefaultDocumentOutputBudget(wire []byte, kind string, target int) ([]byte, error) {
	base := d.outputBudget(kind)
	limit := min(target, d.retryOutputBudget())
	reportOverride := kind == report && d.config.ReportMaxTokens != 0
	if reportOverride || base != defaultDeepSeekConfig().MaxTokens || limit <= base {
		return wire, nil
	}
	return setReviewOutputBudget(wire, limit, "输出要求")
}

// windowGroupOutputBudget 用途 为备案表原文窗口的资产、业务和数据组合选择首发额度。
// 参数 kind、rules 为原件类别及本次窗口实际待审规则。
// 返回值 本组建议的输出上限，实际额度仍受原部署配置约束。
func windowGroupOutputBudget(kind string, rules []Rule) int {
	if kind != form {
		return wideWindowOutputTokens
	}
	for _, id := range []string{"assets", "business_description", "carried_data"} {
		if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == id }) {
			return wideWindowOutputTokens
		}
	}
	// 该组合曾耗尽 20,480 个推理 token，一次完整答复用了 22,126 个输出 token。
	return wideFormEvidenceOutputTokens
}

// retryOutputBudget 用途 获取截断后已有的输出额度边界。
// 参数 无。
// 返回值 部署配置的重试额度，未配置时使用原有默认额度。
func (d *DeepSeek) retryOutputBudget() int {
	if d.config.RetryMaxTokens > 0 {
		return d.config.RetryMaxTokens
	}
	return 65536
}

// setReviewOutputBudget 用途 提高当前请求的输出额度并限定回复冗余。
// 参数 wire、limit、heading 为已有请求、可使用的 token 额度和提示标题。
// 返回值 原证据和规则保持完整的 JSON，或请求序列化错误。
func setReviewOutputBudget(wire []byte, limit int, heading string) ([]byte, error) {
	var request completionInput
	if err := json.Unmarshal(wire, &request); err != nil {
		return nil, err
	}
	if len(request.Messages) == 0 {
		return nil, modelInvalid
	}
	request.MaxTokens = max(request.MaxTokens, limit)
	if prompt, ok := request.Messages[0].Content.(string); ok && !strings.HasSuffix(prompt, conciseOutputPrompt) {
		request.Messages[0].Content = prompt + "\n" + heading + "：" + conciseOutputPrompt
	}
	return json.Marshal(request)
}
