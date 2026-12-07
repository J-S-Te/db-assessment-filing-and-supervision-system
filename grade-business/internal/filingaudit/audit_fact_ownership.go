package filingaudit

import (
	"slices"
	"strings"
)

const (
	dataStorageField     = "data_storage"
	dataCallFlowField    = "data_call_flow_consistency"
	cloudAdoptionField   = "cloud_adoption"
	bigDataAdoptionField = "bigdata_adoption"
)

// auditFactOwner 用途 确定共享事实由哪条规则发布结论。
// 参数 field、text 为结构化字段和原始意见。无字段时只识别明确的独立旧式说明。
// 返回值 目标规则标识，其他事实保持原归属。
func auditFactOwner(field, text string) string {
	switch field {
	case dataStorageField, "report_data_storage_scope", dataCallFlowField:
		return carriedDataRuleID
	case cloudAdoptionField, bigDataAdoptionField:
		return "assets"
	case "":
		return unstructuredAuditFactOwner(comparable(text))
	default:
		return ""
	}
}

// unstructuredAuditFactOwner 用途 识别单独陈述的重复事实，保留涉及其他独立职责的意见。
// 参数 text 为去除排版空白和标点后的单条意见。
// 返回值 能明确归属时的规则标识，否则为空。
func unstructuredAuditFactOwner(text string) string {
	if containsOne(text, []string{"备案证明", "拓扑", "边界", "链路", "设备", "系统部署", "数据级别", "数据规模"}) {
		return ""
	}
	if containsOne(text, []string{"存储位置", "存储平台", "存储用途", "主库", "备份位置", "备份存储", "数据存储"}) {
		return carriedDataRuleID
	}
	if containsOne(text, []string{"r0306", "数据调用", "跨系统调用"}) &&
		containsOne(text, []string{"r04", "数据流转", "数据交换"}) &&
		containsOne(text, []string{"一致", "冲突", "矛盾", "不符", "对照", "比对"}) {
		return carriedDataRuleID
	}
	if containsOne(text, []string{"云计算", "大数据"}) &&
		containsOne(text, []string{"是否采用", "采用情况", "采用状态", "技术勾选", "选项冲突", "采用标记"}) {
		return "assets"
	}
	return ""
}

// reportDataCallText 用途 识别 R03 中可供承载数据核对的数据调用原文。
// 参数 text 为实际报告段落。
// 返回值 提及数据调用、调取或 R03-06 时为真。
func reportDataCallText(text string) bool {
	text = comparable(text)
	switch text {
	case "数据调用", "跨系统数据调用", "r0306数据调用":
		return false
	}
	return containsOne(text, []string{"调用", "调取", "共享", "交换", "推送"})
}

// verifyRoutedAuditFact 用途 用归属规则复核模型错放的结构化发现，暂存可信原文。
// 参数 rule、raw、index 为返回规则、该条发现和可校验来源。
// 返回值 可移交的发现，以及该字段是否由其他规则负责。
func verifyRoutedAuditFact(rule string, raw aiFinding, index map[string]preparedSource) (reviewFinding, bool) {
	field := strings.ToLower(strings.TrimSpace(raw.Field))
	owner := auditFactOwner(field, "")
	if owner == "" || !outdatedAuditReviewClaim(rule, field, "", false) {
		return reviewFinding{}, false
	}
	if raw.Kind != "defect" && raw.Kind != "cross_defect" && raw.Kind != "pending" {
		return reviewFinding{}, true
	}
	finding, ok := verifiedFinding(owner, raw, index)
	if !ok || finding.Kind == "checked" {
		return reviewFinding{}, true
	}
	if finding.Kind != "cross_defect" && finding.Kind != "defect" || !isCarriedDataPairField(finding.Field) {
		// 原规则标签仍可验证逐字引文，但不足以代替权威规则下的结论证明。
		proof := verifyBaseAIItem(aiItem{RuleID: rule, Status: "manual", Message: raw.Text, Evidence: raw.Evidence}, index)
		finding.Evidence = mergeProvenIssues(Result{Evidence: finding.Evidence}, proof).Evidence
		finding.Kind = "pending"
	}
	if len(finding.Evidence) == 0 {
		return reviewFinding{}, true
	}
	finding.ForRule = owner
	return finding, true
}

// collectRoutedAuditFacts 用途 取出在非归属规则暂存的发现，避免作为该规则的结论显示。
// 参数 results 为全批合并后的模型结果。
// 返回值 待归属的、带真实原文位置的事项。
func collectRoutedAuditFacts(results []Result) []reviewFinding {
	var routed []reviewFinding
	for i := range results {
		results[i].findings = slices.DeleteFunc(slices.Clone(results[i].findings), func(finding reviewFinding) bool {
			if finding.ForRule == "" || !slices.ContainsFunc(results, func(result Result) bool {
				return result.RuleID == finding.ForRule
			}) {
				return false
			}
			routed = append(routed, finding)
			return true
		})
	}
	return routed
}

// PublishRoutedAuditFacts 用途 把带真实证据的跨规则发现归入其唯一规则。
// 参数 results 为已有的逐规则结果，允许暂缺部分规则。
// 返回值 无，归属规则未到达时保留候选，同批可重复调用。
func PublishRoutedAuditFacts(results []Result) {
	for _, finding := range collectRoutedAuditFacts(results) {
		index := slices.IndexFunc(results, func(result Result) bool { return result.RuleID == finding.ForRule })
		if index < 0 {
			continue
		}
		target := &results[index]
		known := slices.ContainsFunc(target.findings, func(other reviewFinding) bool {
			return other.Field == finding.Field && sameIssueEvidenceLocations(other.Evidence, finding.Evidence) &&
				(other.Kind == "checked" || other.Kind == "defect" || other.Kind == "cross_defect" || finding.Kind == "pending")
		})
		if known {
			continue
		}
		finding.ForRule = ""
		message := finding.Text
		if finding.Kind == "pending" {
			message = "【待核实】" + strings.TrimPrefix(message, "【待核实】")
			if target.Status == "pass" {
				target.Status = "manual"
			}
		} else {
			target.Status = "fail"
			target.CrossMaterial = target.CrossMaterial || finding.Kind == "cross_defect"
		}
		*target = mergeProvenIssues(*target, Result{Message: message, Evidence: finding.Evidence,
			findings: []reviewFinding{finding}})
	}
}

// routedAuditFacts 用途 在当前规则的结论中提取等待移交的发现。
// 参数 result 为已经过原文核验的单项结论。
// 返回值 等待归属的发现，原结果保持原样。
func routedAuditFacts(result Result) []reviewFinding {
	return slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
		return finding.ForRule == ""
	})
}
