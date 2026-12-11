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
	checkpointScope    string
	placeholder        bool
	ID                 string                `json:"id"`
	Domain             string                `json:"domain"`
	DomainLabel        string                `json:"domainLabel"`
	Title              string                `json:"title"`
	Conclusion         string                `json:"conclusion"`
	Change             string                `json:"change,omitempty"`
	PreviousConclusion string                `json:"previousConclusion,omitempty"`
	Reason             string                `json:"reason"`
	Conflict           string                `json:"conflict,omitempty"`
	Blocker            string                `json:"blocker,omitempty"`
	Evidence           []Evidence            `json:"evidence,omitempty"`
	ReviewLocations    []IssueReviewLocation `json:"reviewLocations,omitempty"`
	Sources            []string              `json:"sources,omitempty"`
	RuleIDs            []string              `json:"ruleIds,omitempty"`
	CheckKey           string                `json:"checkKey,omitempty"`
	ScopeKey           string                `json:"scopeKey,omitempty"`
	Quality            bool                  `json:"quality,omitempty"`
	CarriedOver        bool                  `json:"carriedOver,omitempty"`
	RelatedCount       int                   `json:"relatedCount,omitempty"`
	BlockedChecks      []string              `json:"blockedChecks,omitempty"`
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
// 参数 coverage 为覆盖结果，issues 为已发布问题，docs 为本次审核的完整原件。
// 返回值 去重并按审核域排序的只读结论。
func BuildAuditConclusions(coverage *Coverage, issues []Issue, docs ...Document) []AuditConclusion {
	if coverage == nil {
		return nil
	}
	// 发布前最后再结清一次：后续的规则执行缺口、窗口缺口可能晚于语义回执生成。
	removeSemanticPassedFieldPlaceholders(coverage)
	issues = suppressUnlocatedCoverage(coverage, issues, docs, objectEvidenceIndex{})
	coverage.Quality = filterQualityPublicationFindings(coverage.Quality, coverage.Subchecks, docs, issues)
	settled := semanticSettlements(coverage)
	result := make([]AuditConclusion, 0)
	var passes []AuditConclusion
	anchors := newConclusionSourceIndex(docs)
	scopes := conclusionPublicationScopes(coverage)
	for _, item := range coverage.Subchecks {
		if item.Status != "checked" && item.Status != "not_applicable" {
			continue
		}
		domain, label := auditConclusionDomain(item.RuleID)
		reason := item.Message
		if reason == "" {
			reason = "已核对本检查点"
		}
		status := "pass"
		if item.Status == "not_applicable" {
			status = "not_applicable"
		}
		passes = append(passes, AuditConclusion{Domain: domain, DomainLabel: label, Title: item.Title,
			Conclusion: status, Reason: reason, Evidence: anchors.bindEvidence(item.Evidence), RuleIDs: []string{item.RuleID}, CheckKey: item.Key,
			ScopeKey: item.ScopeKey, checkpointScope: item.ScopeKey})
	}
	markConflict := func(item *AuditConclusion) {
		for _, pass := range passes {
			if pass.Conclusion != "pass" || item.placeholder || conclusionScopesConflict(*item, pass) ||
				len(item.Evidence) == 0 || !auditConclusionEvidenceOverlap(item.Evidence, pass.Evidence) {
				continue
			}
			// 只有同一检查点才能判冲突；同一规则下的勾选、说明、数量等是不同事实。
			scope := firstNonEmpty(item.checkpointScope, item.ScopeKey)
			passScope := firstNonEmpty(pass.checkpointScope, pass.ScopeKey)
			if item.CheckKey == "" || item.CheckKey != pass.CheckKey || scope == "" || scope != passScope ||
				auditConclusionRule(*item) != auditConclusionRule(pass) {
				continue
			}
			item.Conclusion = "conflict"
			item.Conflict = "通过记录：" + pass.Reason + "；待处理结论：" + item.Reason
			item.Sources = append(item.Sources, "通过回执")
			return
		}
	}
	add := func(item AuditConclusion) {
		if strings.TrimSpace(item.Reason) == "" {
			return
		}
		if item.Conclusion == "pending" && item.Blocker == "" {
			item.Blocker = auditConclusionBlocker(item.Reason)
		}
		for index := range result {
			prior := &result[index]
			// 质量意见只能并入同一个事实。共用位置或一侧缺证据不代表结论相同。
			if conclusionScopesConflict(*prior, item) ||
				auditConclusionTextKey(prior.Reason) != auditConclusionTextKey(item.Reason) ||
				(prior.Domain != item.Domain && !item.Quality && !prior.Quality) {
				continue
			}
			sameLocation := auditConclusionSameLocation(prior.Evidence, item.Evidence)
			if len(prior.Evidence) > 0 && len(item.Evidence) > 0 && !sameLocation {
				continue
			}
			if prior.CheckKey != "" && item.CheckKey != "" && prior.CheckKey != item.CheckKey {
				continue
			}
			if !sameLocation && prior.ScopeKey != "" && item.ScopeKey != "" && prior.ScopeKey != item.ScopeKey {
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
			mergeConclusionSources(prior, item)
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
		if issue.Status == "pending" && (semanticPlaceholderIssue(issue, settled) ||
			issue.Source == "summary" && issue.CheckKey == "" && passIssueLine(summaryIssueContent(issue.Message))) {
			continue
		}
		conclusion := "pending"
		if issue.Kind == "advisory" {
			conclusion = "attention"
		} else if issue.Status == "confirmed" && issue.Kind != "coverage" &&
			!issueNeedsManual(issue) {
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
		checkKey := firstNonEmpty(issue.CheckKey, issue.Field)
		if checkKey == topologyVisualWordingField {
			title = "拓扑图与 R02 图文差异"
		}
		item := AuditConclusion{ID: "issue:" + issue.ID, Domain: domain, DomainLabel: label, Title: title,
			Conclusion: conclusion, Reason: issue.Message, Evidence: anchors.bindEvidence(issue.Evidence),
			ReviewLocations: anchors.bindLocations(issue.ReviewLocations),
			checkpointScope: firstNonEmpty(issue.publicationScope, scopes[issue.PublicationKey]),
			placeholder: conclusion == "pending" && issue.FindingType != contradictoryEvidenceFinding &&
				issue.Message != contradictoryEvidenceMessage && (isFieldReceiptPlaceholder(checkKey, issue.Message) ||
				issueNeedsManual(issue) && !slices.ContainsFunc(issue.Evidence, Evidence.HasDirectQuote)),
			Sources: []string{auditConclusionSource(issue.Source)}, RuleIDs: []string{issue.RuleID},
			CheckKey: checkKey, ScopeKey: issue.OccurrenceKey,
			Quality: issue.Kind == "advisory"}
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
			if IsAdvisoryText(item.Message) {
				conclusion = "attention"
			}
		}
		domain, label := auditConclusionDomain(item.RuleID)
		reason := item.Message
		if reason == "" {
			reason = item.Title
		}
		finding := AuditConclusion{ID: "subcheck:" + item.RuleID + ":" + item.Key + ":" + item.ScopeKey,
			Domain: domain, DomainLabel: label, Title: item.Title, Conclusion: conclusion,
			Reason: reason, Evidence: anchors.bindEvidence(item.Evidence), Sources: []string{"子项回执"},
			checkpointScope: item.ScopeKey,
			placeholder:     conclusion == "pending" && isFieldReceiptPlaceholder(item.Key, reason), RuleIDs: []string{item.RuleID},
			CheckKey: item.Key, ScopeKey: item.ScopeKey}
		markConflict(&finding)
		add(finding)
	}
	for _, gap := range coverage.Gaps {
		domain, label := auditConclusionDomain(gap.SubcheckRuleID)
		ref := auditGapEvidence(gap)
		add(AuditConclusion{ID: auditGapConclusionID(gap),
			Domain: domain, DomainLabel: label, Title: gap.SubcheckKey, Conclusion: "pending",
			Reason: gap.Reason, Evidence: anchors.bindEvidence(ref), Sources: []string{"覆盖缺口"},
			RuleIDs: []string{gap.SubcheckRuleID}, CheckKey: gap.SubcheckKey, ScopeKey: gap.SubcheckScopeKey,
			checkpointScope: gap.SubcheckScopeKey,
			placeholder:     gap.Kind == GapKindFieldUnverified || gap.Kind == GapKindModelIncomplete})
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
				conclusion, title = "pending", "历史审核发现待复查"
			}
			sources := []string{"语义质量"}
			if finding.CarriedOver {
				sources = append(sources, "历史审核")
			}
			item := AuditConclusion{ID: auditConclusionQualityID(finding), Domain: domain, DomainLabel: label,
				Title: title, Conclusion: conclusion, Reason: finding.Message, Evidence: anchors.bindEvidence(finding.Evidence),
				Sources: sources, Quality: true, CarriedOver: finding.CarriedOver}
			if conclusion == "pending" {
				item.Blocker = "manual"
			}
			markConflict(&item)
			add(item)
		}
	}
	result = settleConclusionPlaceholders(result, passes)
	result = suppressQualityShadowedPending(result)
	result = consolidateDirectoryUnboundPending(result)
	forms, reports := splitFormReports(docs)
	result = suppressDefectShadowedPending(result, len(forms) > 1 || len(reports) > 1 ||
		hasAmbiguousObjectNumbers(docs))
	result = deduplicateConclusionsByCheckKey(result)
	result = deduplicateConclusionsByFact(result)
	result = deduplicateConclusionsByCanonicalFingerprint(result)
	result = consolidateObjectBlockers(result)
	roles := newEvidenceMaterialKinds(docs)
	addConclusionNavigation(result, docs, anchors)
	for i := range result {
		item := &result[i]
		item.Evidence = roles.markBilateral(item.Evidence)
		if label := anchors.dataSheetLabel(item.Evidence); label != "" && !strings.HasPrefix(item.Reason, "[表六") {
			item.Reason = label + item.Reason
		}
	}
	result = DeduplicateConclusionEvidence(result)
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

// auditConclusionEvidenceOverlap 用途 比较同一原件位置上的两段有效引文。
// 参数 left、right 为待合并结论的证据集合。
// 返回值 存在同格位或同段页上的相同或互含引文时为真。
func auditConclusionEvidenceOverlap(left, right []Evidence) bool {
	for _, first := range left {
		for _, second := range right {
			a, b := auditConclusionTextKey(first.Quote), auditConclusionTextKey(second.Quote)
			if a != "" && b != "" && sameConclusionEvidencePosition(first, second) &&
				(strings.Contains(a, b) || strings.Contains(b, a)) {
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

// suppressQualityShadowedPending 用途 语义质量已给出带完整引文结论时，收敛同源覆盖待核占位。
// 参数 items 为已归并待发布的统一结论。
// 返回值 删除被质量结论覆盖的纯覆盖待核，保留质量结论本身。
func suppressQualityShadowedPending(items []AuditConclusion) []AuditConclusion {
	var quality []AuditConclusion
	for _, item := range items {
		if item.Quality && (item.Conclusion == "attention" || item.Conclusion == "defect") && len(item.Evidence) != 0 {
			quality = append(quality, item)
		}
	}
	if len(quality) == 0 {
		return items
	}
	return slices.DeleteFunc(items, func(item AuditConclusion) bool {
		if item.Conclusion != "pending" || item.Quality || !shadowablePending(item) {
			return false
		}
		return slices.ContainsFunc(quality, func(candidate AuditConclusion) bool {
			return (item.checkpointScope == "" || item.checkpointScope == candidate.checkpointScope) &&
				qualityShadowsCheckpoint(candidate, item)
		})
	})
}

type semanticPassKey struct{ rule, key string }

// semanticPlaceholderIssue 用途 按已验收的材料范围核销最终问题流中的旧占位。
// 参数 issue 为待发布问题，settled 为同物理材料的确证范围。
// 返回值 只在所有出处均属已结清检查点时返回真。
func semanticPlaceholderIssue(issue Issue, settled map[semanticPassKey]map[materialKey]bool) bool {
	key := firstNonEmpty(issue.CheckKey, issue.Field)
	if !isFieldReceiptPlaceholder(key, issue.Message) {
		return false
	}
	materials := settled[semanticPassKey{issue.RuleID, settledSemanticCheckKey(key)}]
	return len(issue.Evidence) > 0 && !slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
		return !materials[ref.materialKey()]
	})
}

func issueNeedsManual(issue Issue) bool {
	return issue.Kind == "coverage" ||
		strings.Contains(issue.Message, fieldRelationUnverifiedMessage) ||
		strings.Contains(issue.Message, unlocatedDefectMessage)
}

// suppressDefectShadowedPending 用途 同一规则同一原件的确定性缺陷吞并同语义的覆盖/摘要待核。
// 参数 items 为质量收敛后的统一结论，multipleObjects 表示该批含多个对象。
// 返回值 保留缺陷，删除同位置的重复待核。
func suppressDefectShadowedPending(items []AuditConclusion, multipleObjects ...bool) []AuditConclusion {
	var defects []AuditConclusion
	for _, item := range items {
		if item.Conclusion == "defect" || item.Conclusion == "conflict" {
			defects = append(defects, item)
		}
	}
	if len(defects) == 0 {
		return items
	}
	return slices.DeleteFunc(items, func(item AuditConclusion) bool {
		if item.Conclusion != "pending" || item.Blocker == "object" {
			return false
		}
		if (len(multipleObjects) == 0 || !multipleObjects[0]) &&
			unlocatedCrossConclusionDuplicate(item, defects) {
			return true
		}
		if !shadowablePending(item) {
			return false
		}
		return slices.ContainsFunc(defects, func(defect AuditConclusion) bool {
			if conclusionScopesConflict(defect, item) || auditConclusionRule(defect) == "" ||
				auditConclusionRule(defect) != auditConclusionRule(item) {
				return false
			}
			if !auditConclusionSameLocation(defect.Evidence, item.Evidence) &&
				!auditConclusionEvidenceOverlap(defect.Evidence, item.Evidence) {
				return false
			}
			if conclusionConflictDomain(defect) == conclusionConflictDomain(item) {
				return true
			}
			return containsOne(item.Reason, []string{"对象归属", "对象名称", "系统名称", "引文位置待人工核对"})
		})
	})
}

// unlocatedCrossConclusionDuplicate 用途 核销已证实同一检查点后留下的无坐标技术缺口。
// 参数 item 为单对象待核，defects 为已经确认的结论。
// 返回值 只有可唯一对应一项有双边物理证据的缺陷时为真。
func unlocatedCrossConclusionDuplicate(item AuditConclusion, defects []AuditConclusion) bool {
	if item.CheckKey == "" || slices.ContainsFunc(item.Evidence, hasPhysicalReviewLocation) ||
		!strings.Contains(item.Reason, "缺少双方可定位的原件锚点") {
		return false
	}
	matched := 0
	for _, defect := range defects {
		if !conclusionScopesConflict(defect, item) && defect.CheckKey == item.CheckKey &&
			auditConclusionRule(defect) == auditConclusionRule(item) &&
			len(defect.Evidence) >= 2 && slices.ContainsFunc(defect.Evidence, func(ref Evidence) bool {
			return ref.HasDirectQuote() && hasPhysicalReviewLocation(ref) &&
				slices.ContainsFunc(defect.Evidence, func(other Evidence) bool {
					return other.HasDirectQuote() && hasPhysicalReviewLocation(other) &&
						separateMaterialSources(ref, other)
				})
		}) {
			matched++
		}
	}
	return matched == 1
}

// auditGapEvidence 用途 将可打开的段、页或原图作为待核查阅位置。
// 参数 gap 为本批某检查点的覆盖缺口。
// 返回值 只有物理位置可定位时才附证据，不复制缺口说明作为原文。
func auditGapEvidence(gap CoverageGap) []Evidence {
	ref := Evidence{AttachmentID: gap.AttachmentID, FileName: gap.FileName,
		ScopeID: gap.ScopeID, Location: gap.Location}
	if ref.AttachmentID == "" || !hasPhysicalReviewLocation(ref) {
		return nil
	}
	if gap.Kind == GapKindVisualUnverified &&
		containsOne(gap.Location, []string{" · 内嵌图像 ", " · 旧版内嵌图像"}) {
		ref.Kind = "image_location"
	}
	return []Evidence{ref}
}

// consolidateDirectoryUnboundPending 用途 合并未绑定单位名录产生的名称/信用代码重复待核。
// 参数 items 为统一结论。
// 返回值 只保留一条同对象的名录未绑定提示；真实代码冲突不合并。
func consolidateDirectoryUnboundPending(items []AuditConclusion) []AuditConclusion {
	var target int = -1
	for i, item := range items {
		if item.Conclusion != "pending" || auditConclusionRule(item) != UnitInformationRuleID || !directoryUnboundReason(item.Reason) {
			continue
		}
		if target < 0 {
			target = i
			continue
		}
		mergeConclusionFacts(&items[target], item)
		if !strings.Contains(items[target].Reason, item.Reason) {
			items[target].Reason = strings.TrimRight(items[target].Reason, "。；; ") + "；" + strings.TrimSpace(item.Reason)
		}
		items = slices.Delete(items, i, i+1)
		i--
	}
	return items
}

func directoryUnboundReason(reason string) bool {
	return containsOne(reason, []string{"本备案未绑定单位名录", "未找到与表一 02 实填信用代码完全匹配",
		"本地名录暂未收录", "单位名称和信用代码均未绑定单位名录"})
}

func shadowablePending(item AuditConclusion) bool {
	if coveragePendingConclusion(item) {
		return true
	}
	if slices.ContainsFunc(item.Sources, func(source string) bool { return source == "摘要" || source == "summary" }) {
		return len(item.Evidence) == 0 || strings.Contains(item.Reason, "引文位置待人工核对")
	}
	return strings.Contains(item.Reason, "引文位置待人工核对")
}

func coveragePendingConclusion(item AuditConclusion) bool {
	return slices.ContainsFunc(item.Sources, func(source string) bool {
		return strings.Contains(source, "覆盖")
	})
}

func qualityShadowsCheckpoint(quality, pending AuditConclusion) bool {
	switch quality.Title {
	case "业务描述":
		return pending.Domain == "business" ||
			strings.Contains(pending.CheckKey, "business_description") ||
			strings.Contains(pending.CheckKey, "interconnection")
	case "系统描述":
		return pending.Domain == "system" || strings.Contains(pending.CheckKey, "system")
	case "定级准确性":
		return pending.Domain == "protection" || pending.Domain == "system" ||
			strings.Contains(pending.CheckKey, "protection") || strings.Contains(pending.CheckKey, "matrix")
	case "文字质量":
		return pending.Domain == "other" || strings.Contains(pending.CheckKey, "text")
	default:
		return false
	}
}

// deduplicateConclusionsByCheckKey 用途 在同一已登记范围内合并同一检查点的重复结论。
// 参数 items 为已经绑定原件物理坐标的候选结论。
// 返回值 保留不同对象及不同检查位置的结论。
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
			if prior.CheckKey != item.CheckKey || conclusionScopesConflict(*prior, item) {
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
		mergeConclusionSources(prior, item)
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

// deduplicateConclusionsByFact 用途 合并同一规则、同一原件位置、同一核心冲突字段的重复结论。
// 参数 items 为已按检查点去重的统一结论。
// 返回值 保留最精准一条并合并来源、证据和规则编号。
func deduplicateConclusionsByFact(items []AuditConclusion) []AuditConclusion {
	result := make([]AuditConclusion, 0, len(items))
	for _, item := range items {
		match := -1
		for index := range result {
			prior := &result[index]
			if !sameConclusionFact(*prior, item) {
				continue
			}
			match = index
			break
		}
		if match < 0 {
			result = append(result, item)
			continue
		}
		mergeConclusionFacts(&result[match], item)
	}
	return result
}

// sameConclusionFact 用途 判断两个规则输出是否描述同一处事实。
// 参数 prior、item 为按物理出处和规则字段比对的结论。
// 返回值 允许合并而不改变原文归属时为真。
func sameConclusionFact(prior, item AuditConclusion) bool {
	if conclusionScopesConflict(prior, item) || auditConclusionRule(prior) == "" || auditConclusionRule(item) == "" {
		return false
	}
	// 报告内部名称和跨材料名称核对只有整组原件出处相同才可能是同一件事。
	reportName := prior.CheckKey == reportInternalNameKey || item.CheckKey == reportInternalNameKey
	if prior.CheckKey != item.CheckKey && canonicalConclusionCheckKey(prior) != "" &&
		canonicalConclusionCheckKey(prior) == canonicalConclusionCheckKey(item) {
		return sameEvidenceLocationSet(prior.Evidence, item.Evidence)
	}
	if (reportName && prior.CheckKey != item.CheckKey) ||
		auditConclusionRule(prior) != auditConclusionRule(item) {
		return sameEvidenceLocationSet(prior.Evidence, item.Evidence) &&
			auditConclusionReasonsSimilar(prior.Reason, item.Reason)
	}
	if auditConclusionCoreField(prior) == "" || auditConclusionCoreField(prior) != auditConclusionCoreField(item) {
		return false
	}
	if auditConclusionSameLocation(prior.Evidence, item.Evidence) ||
		auditConclusionEvidenceOverlap(prior.Evidence, item.Evidence) {
		return true
	}
	return len(prior.Evidence) == 0 && len(item.Evidence) == 0 &&
		auditConclusionTextKey(prior.Reason) == auditConclusionTextKey(item.Reason)
}

// sameEvidenceLocationSet 用途 比较两组引文的物理位置集合。
// 参数 left、right 为两组引文，排列次序可以不同。
// 返回值 两组引文逐一定位到相同范围时为真。
func sameEvidenceLocationSet(left, right []Evidence) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	matches := func(first, second []Evidence) bool {
		for _, ref := range first {
			if !slices.ContainsFunc(second, func(candidate Evidence) bool {
				return sameConclusionEvidencePosition(ref, candidate)
			}) {
				return false
			}
		}
		return true
	}
	return matches(left, right) && matches(right, left)
}

func auditConclusionReasonsSimilar(left, right string) bool {
	a, b := auditConclusionTextKey(left), auditConclusionTextKey(right)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	short, long := a, b
	if len([]rune(short)) > len([]rune(long)) {
		short, long = long, short
	}
	if len([]rune(short)) >= 8 && strings.Contains(long, short) {
		return true
	}
	// 跨规则结论常从不同角度重述同一分级事实，要求共享核心事实词。
	for _, token := range []string{"档案数据", "重要及以上", "一般数据", "数据分级", "个人信息"} {
		if strings.Contains(a, token) && strings.Contains(b, token) {
			return true
		}
	}
	return false
}

func auditConclusionRule(item AuditConclusion) string {
	if len(item.RuleIDs) != 0 {
		return item.RuleIDs[0]
	}
	return ""
}

// auditConclusionCoreField 用途 从检查点和标题提取可比对的核心冲突字段。
// 参数 item 为统一结论及其原始检查点标识。
// 返回值 可合并的同义业务字段，拓扑数量与图文差异使用独立标识。
func auditConclusionCoreField(item AuditConclusion) string {
	switch item.CheckKey {
	case topologyAssetCountField, "topology_vs_text_count":
		return topologyAssetCountField
	case topologyVisualWordingField, topologyAssetIdentityField, topologyAssetLocationField:
		return item.CheckKey
	}
	if strings.HasPrefix(item.CheckKey, "topology_visual_") {
		return item.CheckKey
	}
	raw := strings.ToLower(item.CheckKey + " " + item.Title)
	text := comparable(raw)
	for _, field := range []struct{ token, key string }{
		{"system_name", "system_name"}, {"systemname", "system_name"},
		{"unit_name", "unit_name"}, {"unitname", "unit_name"},
		{"object_number", "object_number"}, {"objectnumber", "object_number"},
		{"protection_level", "protection_level"}, {"protectionlevel", "protection_level"},
		{"classification_date", "classification_date"}, {"classificationdate", "classification_date"},
		{"monthly_growth", "monthly_growth"}, {"monthlygrowth", "monthly_growth"},
		{"carried_data", "carried_data"}, {"carrieddata", "carried_data"},
		{"personal", "personal"}, {"topology", "topology"}, {"matrix", "matrix"},
		{"seal", "seal"}, {"business_description", "business_description"},
		{"businessdescription", "business_description"},
	} {
		if strings.Contains(raw, field.token) || strings.Contains(text, field.token) {
			return field.key
		}
	}
	return comparable(item.CheckKey)
}

func mergeConclusionFacts(prior *AuditConclusion, item AuditConclusion) {
	if conclusionRank(item.Conclusion) > conclusionRank(prior.Conclusion) {
		prior.Conclusion = item.Conclusion
	}
	if prior.Blocker == "" {
		prior.Blocker = item.Blocker
	}
	if prior.Reason == "" || len([]rune(item.Reason)) > len([]rune(prior.Reason)) {
		prior.Reason = item.Reason
	}
	if len([]rune(item.Title)) > len([]rune(prior.Title)) {
		prior.Title = item.Title
	}
	mergeConclusionSources(prior, item)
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

// deduplicateConclusionsByCanonicalFingerprint 用途 按对象、原件坐标集合和冲突域做最终全局去重。
// 参数 items 为已完成检查点和事实去重的统一结论。
// 返回值 同指纹只保留一条最完整结论，并合并来源、规则及证据。
func deduplicateConclusionsByCanonicalFingerprint(items []AuditConclusion) []AuditConclusion {
	result := make([]AuditConclusion, 0, len(items))
	index := make(map[string]int, len(items))
	for _, item := range items {
		key := canonicalConclusionFingerprint(item)
		if key == "" {
			result = append(result, item)
			continue
		}
		if position, ok := index[key]; ok {
			mergeCanonicalConclusion(&result[position], item)
			continue
		}
		index[key] = len(result)
		result = append(result, item)
	}
	return result
}

// canonicalConclusionFingerprint 用途 生成不随引文排序变化的物理结论键。
// 参数 item 为含检查点、对象范围和证据的发布结论。
// 返回值 同一检查点物理位置的键，无位置时为空。
func canonicalConclusionFingerprint(item AuditConclusion) string {
	object := strings.TrimSpace(firstNonEmpty(item.checkpointScope, item.ScopeKey))
	locations := make([]string, 0, len(item.Evidence))
	scopes := make([]string, 0, len(item.Evidence))
	for _, ref := range item.Evidence {
		position := evidencePosition(ref)
		coordinate := strings.TrimSpace(ref.Location)
		switch {
		case position.table > 0:
			coordinate = "格:" + strconv.Itoa(position.table) + ":" + strconv.Itoa(position.row) + ":" + strconv.Itoa(position.column)
		case position.pdf.Page > 0:
			coordinate = "页:" + strconv.Itoa(position.pdf.Page) + ":" + coordinate
			for _, n := range position.pdf.BBox {
				coordinate += ":" + strconv.FormatFloat(n, 'g', -1, 64)
			}
			for _, n := range position.pdf.Normalized.BBox {
				coordinate += ":" + strconv.FormatFloat(n, 'g', -1, 64)
			}
		}
		if coordinate == "" {
			continue
		}
		location := strings.Join([]string{ref.AttachmentID, ref.FileName, ref.ScopeID, coordinate}, "\x00")
		if !slices.Contains(locations, location) {
			locations = append(locations, location)
		}
		if ref.ScopeID != "" && !slices.Contains(scopes, ref.ScopeID) {
			scopes = append(scopes, ref.ScopeID)
		}
	}
	if object == "" && len(scopes) == 1 {
		object = scopes[0]
	}
	if object == "" && len(scopes) > 1 {
		sort.Strings(scopes)
		object = "multi:" + strings.Join(scopes, "\x00")
	}
	if len(locations) == 0 {
		return ""
	}
	sort.Strings(locations)
	return object + "\x00" + strings.Join(locations, "\x01") + "\x00" +
		conclusionConflictDomain(item) + "\x00" + canonicalConclusionCheckKey(item)
}

func canonicalConclusionCheckKey(item AuditConclusion) string {
	key := strings.TrimSpace(item.CheckKey)
	if key == "math_entity_alignment:system_name" {
		key = "core_object_name"
	}
	key = strings.TrimPrefix(settledSemanticCheckKey(key), "math_")
	return comparable(key)
}

func conclusionConflictDomain(item AuditConclusion) string {
	text := comparable(item.CheckKey + " " + item.Title + " " + item.Reason)
	for _, group := range []struct {
		name   string
		tokens []string
	}{
		{"number", []string{"编号", "number"}},
		{"name", []string{"名称", "name"}},
		{"level", []string{"等级", "level", "矩阵", "matrix", "定级"}},
		{"data", []string{"数据", "data", "分类", "个人信息", "承载"}},
		{"date", []string{"日期", "date", "时间", "投运"}},
		{"unit", []string{"单位", "unit"}},
	} {
		for _, token := range group.tokens {
			if strings.Contains(text, token) {
				return group.name
			}
		}
	}
	return item.Domain
}

func mergeCanonicalConclusion(prior *AuditConclusion, item AuditConclusion) {
	if canonicalConclusionRank(item.Conclusion) > canonicalConclusionRank(prior.Conclusion) {
		prior.Conclusion = item.Conclusion
	}
	if prior.Blocker == "" {
		prior.Blocker = item.Blocker
	}
	if len([]rune(item.Reason)) > len([]rune(prior.Reason)) {
		prior.Reason = item.Reason
	}
	if len([]rune(item.Title)) > len([]rune(prior.Title)) {
		prior.Title = item.Title
	}
	prior.Quality = prior.Quality || item.Quality
	prior.CarriedOver = prior.CarriedOver || item.CarriedOver
	mergeConclusionSources(prior, item)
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

func canonicalConclusionRank(value string) int {
	switch value {
	case "defect", "conflict":
		return 4
	case "attention":
		return 3
	case "pending":
		return 2
	case "pass":
		return 1
	default:
		return 0
	}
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

// appendUniqueEvidence 用途 合并来源并保留每个独立位置的摘录。
// 参数 target 为现有引文，values 为新引文。
// 返回值 同一位置的同一摘录仅保留一次的列表。
func appendUniqueEvidence(target []Evidence, values ...Evidence) []Evidence {
	for _, value := range values {
		found := slices.ContainsFunc(target, func(item Evidence) bool {
			return item.Quote == value.Quote &&
				sameConclusionEvidencePosition(item, value)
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
		// 系统名称写错只是普通缺陷，不得升级为对象归属阻断。
		if containsAny(item.Reason, "对象未确认", "无法确认对象", "对象归属未确认", "材料未配对", "无法确认材料归属") {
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
