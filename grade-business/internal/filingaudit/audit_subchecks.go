package filingaudit

import (
	"slices"
	"strings"
)

const topologyCountSubcheck = "topology_asset_count"

// AuditSubcheck 保存业务规则中的独立核验口径、范围、状态和真实原件证据。
type AuditSubcheck struct {
	RuleID   string     `json:"ruleId"`
	Key      string     `json:"key"`
	ScopeKey string     `json:"scopeKey,omitempty"`
	Title    string     `json:"title"`
	Status   string     `json:"status"`
	Message  string     `json:"message,omitempty"`
	Evidence []Evidence `json:"evidence,omitempty"`
	target   Evidence
	finding  reviewFinding
}

// PlanAuditSubchecks 用途 在调用模型前独立登记必核字段、日期及拓扑范围。
// 参数 docs 为同版本原件，unit 为同批关联单位名录。
// 返回值 本批待核清单，同时保留本地完成的核对。
func PlanAuditSubchecks(docs []Document, unit Unit) []AuditSubcheck {
	docs = suppressIndustryRemarksForModel(docs)
	plan := make([]AuditSubcheck, 0)
	hasMain, hasForm := false, false
	for _, doc := range docs {
		hasMain = hasMain || doc.Kind == form || doc.Kind == report
		if doc.Kind == form {
			hasForm = true
			plan = append(plan, formDateSubcheck(doc))
		}
	}
	if hasMain && !hasForm {
		plan = append(plan, formDateSubcheck(Document{}))
	}
	if hasMain {
		plan = append(plan, crossDateSubchecks(docs)...)
	}
	for _, doc := range docs {
		if doc.Kind == report {
			plan = append(plan, plannedTopologyCounts(doc)...)
		}
	}
	plan = append(plan, planIdentitySubchecks(docs, unit)...)
	plan = append(plan, planObjectNumberSubchecks(docs)...)
	return append(plan, planFilingDetailSubchecks(docs)...)
}

// formDateSubcheck 用途 独立核验同一备案表的定级时间和填表日期。
// 参数 doc 为单份备案表，缺件时为空。
// 返回值 表内核验状态和对应日期原文。
func formDateSubcheck(doc Document) AuditSubcheck {
	var outcome evaluation
	evaluateFilingDateFields(&outcome, doc)
	check := AuditSubcheck{RuleID: "classification_date", Key: "filing_form_dates",
		Title: "备案表定级时间与填表日期", Status: "insufficient_evidence", Evidence: outcome.Evidence}
	switch {
	case len(outcome.Failed) != 0:
		check.Status = "issue_found"
		check.Message = strings.Join(append(outcome.Failed, outcome.Manual...), "；")
		check.finding, _ = filingDateConflictFinding(outcome)
	case len(outcome.Manual) != 0 || len(outcome.Evidence) < 2:
		check.Message = "备案表缺少可定位且可配对的两项实填日期"
	default:
		check.Status, check.Message = "checked", "按公历日期核对，表内两项一致"
	}
	return check
}

// crossDateSubchecks 用途 分别记录定级时间和投入运行日期的双边原件核对。
// 参数 docs 为同一批次的原件，只有唯一同对象材料可配对。
// 返回值 两个独立的日期子项及各自能复查的原件。
func crossDateSubchecks(docs []Document) []AuditSubcheck {
	left, right := uniqueFilingReportPair(docs)
	var readings []crossDateResolution
	if left != nil && right != nil && !hasAmbiguousObjectNumbers(docs) {
		readings = localDateResolutions(*left, *right)
	}
	checks := make([]AuditSubcheck, 0, len(comparedDateFields))
	for _, field := range comparedDateFields {
		key := crossDateFieldPrefix + field.id
		check := AuditSubcheck{RuleID: "classification_date", Key: key, Title: "表与报告的" + field.label,
			Status: "insufficient_evidence", Message: "缺少可确认属于同一对象、同一口径的双边实填日期"}
		for _, entry := range readings {
			if entry.finding.Field == key {
				check.Status = subcheckFindingStatus(entry.finding.Kind)
				check.Message, check.Evidence = entry.statement, entry.finding.Evidence
				check.finding = entry.finding
			}
		}
		checks = append(checks, check)
	}
	return checks
}

// ApplyProvenDateSubchecks 用途 发布已有原件证据的独立日期缺陷。
// 参数 checks 为主线按缺项补查后的规则结果，plan 为模型调用前核定的子项，docs 为原件。
// 返回值 无。保留模型已核其他字段的证据，未证实的日期不改变业务结论。
func ApplyProvenDateSubchecks(checks []Result, plan []AuditSubcheck, docs []Document) {
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "classification_date" })
	if index < 0 {
		return
	}
	check := &checks[index]
	if check.Status == "fail" && strings.Contains(check.Message, "建设") {
		files := make([]reviewedDocument, 0, len(docs))
		for _, doc := range docs {
			files = append(files, reviewedDocument{doc: doc})
		}
		preserveVerifiedFilingDateCoverage(checks, files)
	}
	for _, item := range plan {
		finding := item.finding
		if item.RuleID != check.RuleID || item.Status != "issue_found" || finding.Kind == "" ||
			slices.ContainsFunc(check.findings, func(existing reviewFinding) bool {
				return existing.Kind == finding.Kind && existing.Field == finding.Field &&
					slices.Equal(existing.Evidence, finding.Evidence)
			}) {
			continue
		}
		*check = mergeDateResults(*check, Result{
			RuleID: check.RuleID, Status: "fail", Message: item.Message + "。", Evidence: finding.Evidence,
			CrossMaterial: finding.Kind == "cross_defect", findings: []reviewFinding{finding},
		})
		check.Status = "fail"
	}
}

// plannedTopologyCounts 用途 根据出现在报告中的拓扑位置登记图文数量核验范围。
// 参数 doc 为原件及其已批准图像区域、内嵌图像与本机识别位置。
// 返回值 每处拓扑位置的待核项，图源不明时保留报告级待核。
func plannedTopologyCounts(doc Document) []AuditSubcheck {
	var targets []Evidence
	for _, image := range doc.Images {
		if image.Approved && isReportTopology(doc, image) {
			ref := doc.evidenceAt(image.Location, "")
			ref.Kind, ref.VisualRegionID = "image_location", visualRegionID(image)
			if !slices.Contains(targets, ref) {
				targets = append(targets, ref)
			}
		}
	}
	for _, line := range doc.Lines {
		for _, name := range line.TopologyImages {
			targets = addTopologyLocation(targets, doc.evidenceAt(line.Location+" · 内嵌图像 "+name, ""))
		}
	}
	for _, text := range doc.LocalTopologyText {
		targets = addTopologyLocation(targets, doc.evidenceAt(text.Location, ""))
	}
	if len(targets) == 0 {
		targets = []Evidence{doc.evidenceAt("", "")}
	}
	checks := make([]AuditSubcheck, 0, len(targets))
	for _, ref := range targets {
		check := AuditSubcheck{RuleID: "assets", Key: topologyCountSubcheck, Title: "拓扑资产数量的核验范围",
			Status: "insufficient_evidence", Message: "暂无可复核的同设备、同范围图文数量证据", target: ref}
		if ref.Location != "" {
			check.Evidence = []Evidence{ref}
		}
		checks = append(checks, check)
	}
	return checks
}

// addTopologyLocation 用途 保留无批准裁切的图源位置，已有明确裁切时沿用其更精确的定位。
// 参数 targets 为已登记图源，ref 为实际内嵌图或本机识别出处。
// 返回值 原顺序中的所有独立图源。
func addTopologyLocation(targets []Evidence, ref Evidence) []Evidence {
	if ref.Location == "" || slices.ContainsFunc(targets, func(old Evidence) bool {
		return visualLocationIncludes(ref.Location, old.Location)
	}) {
		return targets
	}
	ref.Kind = "image_location"
	return append(targets, ref)
}

// resolveAuditSubchecks 用途 将核验过的设备数量事项与事先登记的实际拓扑范围对齐。
// 参数 plan 为当前材料登记项，checks 为已发布边界的规则结果。
// 返回值 每一计划范围的状态及该范围内明确核对的设备事项。
func resolveAuditSubchecks(plan []AuditSubcheck, checks []Result) []AuditSubcheck {
	var counts []reviewFinding
	for _, check := range checks {
		if check.RuleID == "assets" {
			for _, finding := range check.findings {
				if finding.Field == topologyCountSubcheck && finding.Subject != "" {
					counts = append(counts, finding)
				}
			}
		}
	}
	var result []AuditSubcheck
	for _, entry := range plan {
		scope := len(result)
		result = append(result, entry)
		for _, finding := range counts {
			if entry.Key == topologyCountSubcheck && matchesTopologySubcheck(entry.target, finding) {
				item := entry
				item.Title = "图文设备数量 · " + finding.Subject
				if finding.Place != "" {
					item.Title += " · " + finding.Place
				}
				item.Status, item.Message = subcheckFindingStatus(finding.Kind), finding.Text
				item.Evidence = finding.Evidence
				if !slices.ContainsFunc(result[scope+1:], func(old AuditSubcheck) bool {
					return old.Title == item.Title && old.Status == item.Status &&
						slices.Equal(old.Evidence, item.Evidence)
				}) {
					result = append(result, item)
				}
			}
		}
		if len(result) > scope+1 {
			result[scope].Message = "以下是已定位的设备，图中其余设备的数量覆盖仍需核对"
		}
	}
	return result
}

// matchesTopologySubcheck 用途 核对图文事项引用的是登记的同报告、同位置、同裁切。
// 参数 target 为已登记图源，finding 为流程核验后的比较事项。
// 返回值 存在匹配的图像依据时为真。
func matchesTopologySubcheck(target Evidence, finding reviewFinding) bool {
	return slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
		return (ref.Kind == "image" || ref.Kind == "image_location") && ref.materialKey() == target.materialKey() &&
			(target.Location == "" || ref.Location == target.Location) &&
			(target.VisualRegionID == "" || ref.VisualRegionID == target.VisualRegionID)
	})
}

// subcheckFindingStatus 用途 将独立核验发现映射到公开执行状态。
// 参数 kind 为已核验的事项类型。
// 返回值 区分已核对、确认异常与依据不足的状态。
func subcheckFindingStatus(kind string) string {
	switch kind {
	case "checked":
		return "checked"
	case "defect", "cross_defect":
		return "issue_found"
	default:
		return "insufficient_evidence"
	}
}
