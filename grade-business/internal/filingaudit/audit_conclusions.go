package filingaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// AuditConclusion 保存跨规则、子项、覆盖缺口和质量意见的只读统一结论。
type AuditConclusion struct {
	ID                 string     `json:"id"`
	Domain             string     `json:"domain"`
	DomainLabel        string     `json:"domainLabel"`
	Title              string     `json:"title"`
	Conclusion         string     `json:"conclusion"`
	Change             string     `json:"change,omitempty"`
	PreviousConclusion string     `json:"previousConclusion,omitempty"`
	Reason             string     `json:"reason"`
	Conflict           string     `json:"conflict,omitempty"`
	Blocker            string     `json:"blocker,omitempty"`
	Evidence           []Evidence `json:"evidence,omitempty"`
	Sources            []string   `json:"sources,omitempty"`
	RuleIDs            []string   `json:"ruleIds,omitempty"`
	CheckKey           string     `json:"checkKey,omitempty"`
	ScopeKey           string     `json:"scopeKey,omitempty"`
	Quality            bool       `json:"quality,omitempty"`
	CarriedOver        bool       `json:"carriedOver,omitempty"`
	RelatedCount       int        `json:"relatedCount,omitempty"`
	BlockedChecks      []string   `json:"blockedChecks,omitempty"`
}

var auditConclusionRuleTitles = map[string]string{
	"unit_information": "单位信息", "system_information": "系统信息", "business_description": "业务描述",
	"protection_level": "安全保护等级", "classification_date": "定级时间", "responsible_person": "主管人员",
	"responsible_entity": "责任主体", "seals": "报告用章", "assets": "被测对象资产",
	"carried_data": "承载数据准确性", "filing_certificate": "备案证明", "object_number": "定级对象编号",
}

var auditConclusionQualityTitles = map[string]string{
	"text": "文字质量", "business_description": "业务描述", "system_description": "系统描述", "classification": "定级准确性",
}

// BuildAuditConclusions 用途 把已发布问题、子项回执、覆盖缺口和质量意见归并为统一结论。
// 参数 coverage 为覆盖结果，issues 为已发布问题。
// 返回值 去重并按审核域排序的只读结论。
func BuildAuditConclusions(coverage *Coverage, issues []Issue) []AuditConclusion {
	if coverage == nil {
		return nil
	}
	var result []AuditConclusion
	var passes []AuditConclusion
	for _, item := range coverage.Subchecks {
		if item.Status != "checked" {
			continue
		}
		domain, label := auditConclusionDomain(item.RuleID)
		reason := item.Message
		if reason == "" {
			reason = "已核对本检查点"
		}
		passes = append(passes, AuditConclusion{Domain: domain, DomainLabel: label, Title: item.Title,
			Conclusion: "pass", Reason: reason, Evidence: item.Evidence, RuleIDs: []string{item.RuleID}, CheckKey: item.Key,
			ScopeKey: item.ScopeKey})
	}
	markConflict := func(item *AuditConclusion) {
		for _, pass := range passes {
			if len(item.Evidence) == 0 || !auditConclusionEvidenceOverlap(item.Evidence, pass.Evidence) {
				continue
			}
			// 只有同一检查点才能判冲突；同一规则下的勾选、说明、数量等是不同事实。
			if item.CheckKey == "" || pass.CheckKey == "" || item.CheckKey != pass.CheckKey ||
				item.ScopeKey == "" || pass.ScopeKey == "" || item.ScopeKey != pass.ScopeKey {
				continue
			}
			item.Conclusion = "conflict"
			item.Conflict = "通过记录：" + pass.Reason + "；待处理结论：" + item.Reason
			item.Sources = append(item.Sources, "通过回执")
			return
		}
	}
	add := func(item AuditConclusion) {
		if item.Conclusion == "pending" && item.Blocker == "" {
			item.Blocker = auditConclusionBlocker(item.Reason)
		}
		for index := range result {
			prior := &result[index]
			if prior.Domain != item.Domain {
				// 质量意见只是同一事实的另一视角，证据和结论相近时归入已有审核域。
				if !item.Quality && !prior.Quality {
					continue
				}
			} else if auditConclusionTextKey(prior.Reason) != auditConclusionTextKey(item.Reason) {
				continue
			}
			if !auditConclusionEvidenceOverlap(prior.Evidence, item.Evidence) && len(prior.Evidence) > 0 && len(item.Evidence) > 0 {
				continue
			}
			if prior.ScopeKey == "" {
				prior.ScopeKey = item.ScopeKey
			}
			prior.Quality = prior.Quality || item.Quality
			prior.CarriedOver = prior.CarriedOver || item.CarriedOver
			for _, source := range item.Sources {
				if !slices.Contains(prior.Sources, source) {
					prior.Sources = append(prior.Sources, source)
				}
			}
			for _, ref := range item.Evidence {
				if !auditConclusionEvidenceOverlap(prior.Evidence, []Evidence{ref}) {
					prior.Evidence = append(prior.Evidence, ref)
				}
			}
			if auditConclusionRank(item.Conclusion) < auditConclusionRank(prior.Conclusion) {
				prior.Conclusion = item.Conclusion
			}
			return
		}
		result = append(result, item)
	}
	for _, issue := range issues {
		if issue.Status != "confirmed" && issue.Status != "pending" {
			continue
		}
		conclusion := "pending"
		if issue.Status == "confirmed" {
			conclusion = "defect"
		}
		domain, label := auditConclusionDomain(issue.RuleID)
		title := auditConclusionRuleTitles[issue.RuleID]
		if title == "" {
			title = auditConclusionQualityTitles[issue.RuleID]
		}
		if title == "" {
			title = issue.RuleID
		}
		item := AuditConclusion{ID: "issue:" + issue.ID, Domain: domain, DomainLabel: label, Title: title,
			Conclusion: conclusion, Reason: issue.Message, Evidence: issue.Evidence,
			Sources: []string{auditConclusionSource(issue.Source)}, RuleIDs: []string{issue.RuleID},
			CheckKey: firstNonEmpty(issue.CheckKey, issue.Field), ScopeKey: issue.OccurrenceKey}
		markConflict(&item)
		add(item)
	}
	for _, item := range coverage.Subchecks {
		if item.Status == "checked" || item.Status == "not_applicable" {
			continue
		}
		conclusion := "pending"
		if item.Status == "issue_found" || item.Status == "fail" {
			conclusion = "defect"
		}
		domain, label := auditConclusionDomain(item.RuleID)
		reason := item.Message
		if reason == "" {
			reason = item.Title
		}
		finding := AuditConclusion{ID: "subcheck:" + item.RuleID + ":" + item.Key + ":" + item.ScopeKey,
			Domain: domain, DomainLabel: label, Title: item.Title, Conclusion: conclusion,
			Reason: reason, Evidence: item.Evidence, Sources: []string{"子项回执"}, RuleIDs: []string{item.RuleID},
			CheckKey: item.Key, ScopeKey: item.ScopeKey}
		markConflict(&finding)
		add(finding)
	}
	for _, gap := range coverage.Gaps {
		domain, label := auditConclusionDomain(gap.SubcheckRuleID)
		add(AuditConclusion{ID: "gap:" + gap.SubcheckRuleID + ":" + gap.SubcheckKey + ":" + gap.Location,
			Domain: domain, DomainLabel: label, Title: gap.SubcheckKey, Conclusion: "pending",
			Reason: gap.Reason, Evidence: []Evidence{{AttachmentID: gap.AttachmentID, FileName: gap.FileName,
				ScopeID: gap.ScopeID, Location: gap.Location, Quote: gap.Reason}}, Sources: []string{"覆盖缺口"},
			RuleIDs: []string{gap.SubcheckRuleID}, CheckKey: gap.SubcheckKey, ScopeKey: gap.SubcheckScopeKey})
	}
	if coverage.Quality != nil {
		for _, finding := range coverage.Quality.Findings {
			domain, label := auditConclusionQualityDomain(finding.Category)
			title := auditConclusionQualityTitles[finding.Category]
			if title == "" {
				title = "语义质量"
			}
			conclusion := "attention"
			if finding.Severity == "defect" {
				conclusion = "defect"
			} else if finding.Severity == "review" {
				conclusion, title = "pending", "上次已确认缺陷待复查"
			}
			sources := []string{"语义质量"}
			if finding.CarriedOver {
				sources = append(sources, "上次已确认")
			}
			item := AuditConclusion{ID: auditConclusionQualityID(finding), Domain: domain, DomainLabel: label,
				Title: title, Conclusion: conclusion, Reason: finding.Message, Evidence: finding.Evidence,
				Sources: sources, Quality: true, CarriedOver: finding.CarriedOver}
			if conclusion == "pending" {
				item.Blocker = "manual"
			}
			markConflict(&item)
			add(item)
		}
	}
	result = deduplicateConclusionsByCheckKey(result)
	result = consolidateObjectBlockers(result)
	sort.SliceStable(result, func(left, right int) bool {
		if result[left].Domain != result[right].Domain {
			return result[left].Domain < result[right].Domain
		}
		return auditConclusionRank(result[left].Conclusion) < auditConclusionRank(result[right].Conclusion)
	})
	return result
}

func auditConclusionRank(kind string) int {
	switch kind {
	case "conflict":
		return 0
	case "defect":
		return 1
	case "pending":
		return 2
	default:
		return 3
	}
}

func auditConclusionDomain(ruleID string) (string, string) {
	switch ruleID {
	case "unit_information":
		return "unit", "单位信息"
	case "system_information", "protection_level", "classification_date", "assets":
		return "system", "系统信息与定级"
	case "business_description", "carried_data":
		return "business", "业务与数据"
	case "responsible_person", "responsible_entity", "seals":
		return "responsibility", "责任与签章"
	case "filing_certificate":
		return "material", "备案材料"
	default:
		return "other", "其他事项"
	}
}

func auditConclusionQualityDomain(category string) (string, string) {
	switch category {
	case "business_description":
		return "business", "业务与数据"
	case "system_description":
		return "system", "系统信息与定级"
	case "classification":
		return "system", "系统信息与定级"
	default:
		return "other", "材料质量"
	}
}

func auditConclusionSource(source string) string {
	switch source {
	case "deepseek":
		return "AI"
	case "local_rules":
		return "本地规则"
	case "coverage":
		return "覆盖回执"
	default:
		if source == "" {
			return "审核"
		}
		return source
	}
}

func auditConclusionTextKey(text string) string {
	return comparable(strings.TrimSpace(text))
}

func auditConclusionEvidenceOverlap(left, right []Evidence) bool {
	for _, first := range left {
		for _, second := range right {
			if first.AttachmentID == second.AttachmentID &&
				(auditConclusionTextKey(first.Quote) == auditConclusionTextKey(second.Quote) ||
					auditConclusionTextKey(first.Quote) != "" && strings.Contains(auditConclusionTextKey(first.Quote), auditConclusionTextKey(second.Quote))) {
				return true
			}
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func auditConclusionQualityID(finding QualityFinding) string {
	sum := sha256.Sum256([]byte(finding.Category + "\x00" + finding.Message))
	return "quality:" + hex.EncodeToString(sum[:8])
}

func auditConclusionBlocker(reason string) string {
	text := auditConclusionTextKey(reason)
	switch {
	case containsAny(text, "超时", "执行失败", "模型未完成", "未完成", "中断", "失败"):
		return "execution"
	case containsAny(text, "同一定级对象", "对象归属", "对象名称", "名称不同", "实填名称不同"):
		return "object"
	case containsAny(text, "暂未确认", "双边材料", "未提供", "未上传", "缺少材料", "未取得", "材料缺失"):
		return "material"
	case containsAny(text, "引用位置", "坐标", "定位", "不可读", "无法确认", "空白", "未填写"):
		return "evidence"
	case containsAny(text, "待人工", "请核对", "需人工", "人工核验", "人工复核", "待确认"):
		return "manual"
	default:
		return "other"
	}
}

func containsAny(text string, values ...string) bool {
	for _, value := range values {
		if strings.Contains(text, value) {
			return true
		}
	}
	return false
}

func deduplicateConclusionsByCheckKey(items []AuditConclusion) []AuditConclusion {
	result := make([]AuditConclusion, 0, len(items))
	for _, item := range items {
		if item.CheckKey == "" {
			result = append(result, item)
			continue
		}
		match := -1
		for index := range result {
			prior := &result[index]
			if prior.CheckKey != item.CheckKey {
				continue
			}
			if prior.ScopeKey != "" && item.ScopeKey != "" && prior.ScopeKey != item.ScopeKey {
				continue
			}
			if auditConclusionEvidenceOverlap(item.Evidence, prior.Evidence) || auditConclusionSameLocation(item.Evidence, prior.Evidence) ||
				len(item.Evidence) == 0 && len(prior.Evidence) == 0 {
				match = index
				break
			}
		}
		if match < 0 {
			result = append(result, item)
			continue
		}
		prior := &result[match]
		if conclusionRank(item.Conclusion) > conclusionRank(prior.Conclusion) {
			prior.Conclusion = item.Conclusion
		}
		if prior.Blocker == "" {
			prior.Blocker = item.Blocker
		}
		if prior.Reason == "" || len(item.Reason) > len(prior.Reason) {
			prior.Reason = item.Reason
		}
		if len(item.Title) > len(prior.Title) {
			prior.Title = item.Title
		}
		prior.Evidence = appendUniqueEvidence(prior.Evidence, item.Evidence...)
		for _, source := range item.Sources {
			if !slices.Contains(prior.Sources, source) {
				prior.Sources = append(prior.Sources, source)
			}
		}
		for _, rule := range item.RuleIDs {
			if !slices.Contains(prior.RuleIDs, rule) {
				prior.RuleIDs = append(prior.RuleIDs, rule)
			}
		}
	}
	return result
}

func conclusionRank(value string) int {
	switch value {
	case "defect":
		return 4
	case "conflict":
		return 3
	case "attention":
		return 2
	case "pending":
		return 1
	default:
		return 0
	}
}

func appendUniqueEvidence(target []Evidence, values ...Evidence) []Evidence {
	for _, value := range values {
		found := slices.ContainsFunc(target, func(item Evidence) bool {
			return item.AttachmentID == value.AttachmentID && item.Location == value.Location && item.Quote == value.Quote
		})
		if !found {
			target = append(target, value)
		}
	}
	return target
}

func consolidateObjectBlockers(items []AuditConclusion) []AuditConclusion {
	if !hasObjectIdentityConflict(items) {
		return items
	}
	var parent AuditConclusion
	var kept []AuditConclusion
	for _, item := range items {
		if item.Conclusion != "pending" || !downstreamObjectCheck(item) {
			kept = append(kept, item)
			continue
		}
		if parent.ID == "" {
			parent = AuditConclusion{ID: "object-blocked:parent", Domain: "object", DomainLabel: "对象确认",
				Title: "对象未确认（上游阻断）", Conclusion: "pending", Blocker: "object",
				Sources: []string{"对象配对"}}
		}
		parent.RelatedCount++
		label := item.Title
		if label == "" || label == item.DomainLabel || genericPendingTitle(label) {
			label = item.CheckKey
		}
		if label != "" && !slices.Contains(parent.BlockedChecks, label) {
			parent.BlockedChecks = append(parent.BlockedChecks, label)
		}
		parent.Evidence = append(parent.Evidence, item.Evidence...)
		for _, source := range item.Sources {
			if !slices.Contains(parent.Sources, source) {
				parent.Sources = append(parent.Sources, source)
			}
		}
	}
	if parent.ID == "" {
		return items
	}
	parent.Reason = "备案表与报告的对象名称或归属未确认，已阻断 " + strconv.Itoa(parent.RelatedCount) +
		" 项跨材料核对；请先确认对象名称和归属。"
	return append(kept, parent)
}

func hasObjectIdentityConflict(items []AuditConclusion) bool {
	for _, item := range items {
		if containsAny(item.Reason, "对象名称", "对象归属", "同一定级对象", "实填名称不同") &&
			containsAny(item.Reason, "不一致", "不同", "冲突", "未确认", "待核") {
			return true
		}
	}
	return false
}

func downstreamObjectCheck(item AuditConclusion) bool {
	if item.CheckKey == "" {
		// 无检查点的重复缺口可能来自任意域，不能仅凭一句对象描述并入父问题。
		return false
	}
	switch item.CheckKey {
	case "core_object_name", "core_classifying_unit", "core_classification_date", "core_commission_date", "core_final_level",
		"filing_interconnection_consistency", "form_report_technology_usage", "filing_report_data_pair":
		return true
	}
	return false
}

func genericPendingTitle(value string) bool {
	switch value {
	case "单位信息", "安全保护等级", "承载数据准确性", "被测对象资产", "业务描述", "系统信息",
		"定级时间", "表一 02 统一社会信用代码与名录", "报告用章", "定级对象编号":
		return true
	}
	return false
}
