package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var r03DataCallCode = regexp.MustCompile(`(?i)\bR03\s*[-‐‑－]\s*06\b`)

// isFilingServicePresenceField 用途 判断字段是否属于表二 05 的两个实填框。
// 参数 field 为模型结构化字段标识。
// 返回值 对地理服务范围框或服务对象框为真。
func isFilingServicePresenceField(field string) bool {
	return field == filingServiceScopeField || field == filingServiceAudienceField
}

// referencesFilingServiceBoxes 用途 区分表二 05 的表内填写框和表二 04 业务描述正文。
// 参数 text 为已经归一化的模型说明。
// 返回值 明确提及表二 05 或可归属备案表独立服务字段时为真。
func referencesFilingServiceBoxes(text string) bool {
	if containsOne(text, []string{"表二05", "网络服务情况"}) {
		return true
	}
	return strings.Contains(text, "备案表") &&
		!containsOne(text, []string{"表二04", "备案表业务描述", "备案表的业务描述"})
}

// outdatedFilingServiceClaim 用途 识别模型沿用旧口径审查表二 05 内容或跨材料一致性的意见。
// 参数 field、text、cross 分别为模型字段、说明和结构化跨材料标记。
// 返回值 属于已取消的内容、数量、组合或跨材料判断时为真。
func outdatedFilingServiceClaim(field, text string, cross bool) bool {
	if field == "service_audience_consistency" || cross && isFilingServicePresenceField(field) {
		return true
	}
	text = comparable(text)
	if !containsOne(text, []string{"服务对象", "服务范围", "网络服务情况", "表二05", "两者均包括"}) {
		return false
	}
	if containsOne(text, []string{"跨省", "跨地市"}) &&
		containsOne(text, []string{"数量", "省份数", "省数", "地市数", "个省", "个地市"}) {
		return true
	}
	if !isFilingServicePresenceField(field) && !referencesFilingServiceBoxes(text) {
		return false
	}
	return cross || containsOne(text, []string{"不一致", "不相符", "不匹配", "不适用", "不合理", "冲突", "排除", "不符",
		"跨材料核对", "与报告对照", "与报告比对", "多选", "重复勾选", "选项组合", "错选", "应勾选", "应选择"})
}

// outdatedAuditReviewClaim 用途 识别已经停止核对的单条业务或承载数据意见。
// 参数 rule、field、text、cross 为规则、结构化字段、说明及跨材料标记。
// 返回值 明确属于已调整口径的审核事项时为真。
func outdatedAuditReviewClaim(rule, field, text string, cross bool) bool {
	if rule != "business_description" && rule != "carried_data" {
		return false
	}
	plain := comparable(text)
	if r03DataCallCode.MatchString(text) || containsOne(plain, []string{"数据调用", "跨系统调用"}) &&
		strings.Contains(plain, "r03") && strings.Contains(plain, "r04") {
		return true
	}
	if rule == "business_description" {
		return outdatedFilingServiceClaim(field, text, cross) || slices.Contains([]string{"data_call", "data_calls", "cross_system_data_calls"}, field) ||
			containsOne(plain, []string{"数据调用", "跨系统调用"}) && !containsOne(plain,
				[]string{"互联", "业务独立", "业务功能", "核心功能", "r0305"})
	}
	return (field == filingInternalFlowField || containsOne(plain, []string{"表六10", "表六第10项", "第10项单位间数据流转"})) &&
		containsOne(plain, []string{"本单位内部", "单位内部流转", "内部数据流转", "不要求外部", "无需填写外部"})
}

// guardAuditReviewScope 用途 移除已停止核对的模型说明和逐项发现。
// 参数 result 为合并的模型审核结果。
// 返回值 保留仍适用的报告正文和表内核对，唯一缺陷被移除时标记待核。
func guardAuditReviewScope(result Result) Result {
	if result.RuleID != "business_description" && result.RuleID != "carried_data" {
		return result
	}
	findings := slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
		return outdatedAuditReviewClaim(result.RuleID, finding.Field, finding.Code+" "+finding.Text,
			finding.Kind == "cross_defect" || finding.Kind == "compare")
	})
	removed, hasFailure := len(findings) != len(result.findings), false
	var kept []string
	for _, line := range strings.FieldsFunc(result.Message, func(r rune) bool { return strings.ContainsRune("。；;\n", r) }) {
		line = strings.TrimSpace(line)
		if outdatedAuditReviewClaim(result.RuleID, "", line, false) {
			removed = true
			continue
		}
		if line == "" {
			continue
		}
		kept = append(kept, line+"。")
		hasFailure = hasFailure || !protectionPendingLine(line) && !skipIssueLine(line) && containsOne(line,
			[]string{"不一致", "不符合", "不提供", "不支持", "不相符", "缺陷", "缺失", "缺少", "漏填", "未填", "未发现", "空白", "冲突"})
	}
	if !removed {
		return result
	}
	result.findings = findings
	result.Message = strings.Join(kept, "\n")
	hasFailure = hasFailure || slices.ContainsFunc(findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	})
	if result.Status == "fail" && !hasFailure || result.Message == "" {
		result.Status, result.CrossMaterial = "manual", false
	}
	if result.Message == "" {
		result.Message = invalidEvidenceMessage
	}
	return result
}
