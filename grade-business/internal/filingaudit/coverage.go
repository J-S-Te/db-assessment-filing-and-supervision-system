package filingaudit

import (
	"slices"
	"strings"
)

// Coverage 记录实际审核的覆盖状态及未完成的核验范围。
type Coverage struct {
	Status         string          `json:"status"`
	Gaps           []CoverageGap   `json:"gaps,omitempty"`
	RuleExecutions []RuleExecution `json:"ruleExecutions,omitempty"`
}

// RuleExecution 保存规则的实际执行结果，和模型返回成功、业务结论分别计量。
type RuleExecution struct {
	RuleID string `json:"ruleId"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// ruleExecutions 用途 从通过校验的结果和明确缺项生成稳定的规则执行记录。
// 参数 rules 为本次应审规则，checks 为已返回的规则结果。
// 返回值 按规则目录排列的状态，缺结果或流程中断时记录执行失败。
func ruleExecutions(rules []Rule, checks []Result) []RuleExecution {
	byRule := make(map[string]Result, len(checks))
	for _, check := range checks {
		byRule[check.RuleID] = check
	}
	result := make([]RuleExecution, 0, len(rules))
	for _, rule := range rules {
		check := byRule[rule.ID]
		state := "execution_failed"
		hasProof := slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return strings.TrimSpace(ref.Quote) != "" && ref.Kind != "image_location"
		})
		switch {
		case check.Status == "manual" &&
			(!IsIncompleteRuleMessage(check.Message) || strings.HasPrefix(check.Message, invalidEvidenceMessage)):
			state = "insufficient_evidence"
		case check.Status == "pass" && hasProof:
			state = "checked"
		case check.Status == "fail" && hasProof:
			state = "issue_found"
		case check.Status == "not_applicable" && hasProof:
			state = "not_applicable"
		case check.Status == "pass" || check.Status == "fail" || check.Status == "not_applicable":
			state = "insufficient_evidence"
		}
		result = append(result, RuleExecution{RuleID: rule.ID, Title: rule.Title, Status: state})
	}
	return result
}

// CoverageGap 指向未完成核验的原件、区域和原因。
type CoverageGap struct {
	AttachmentID string `json:"attachmentId,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	ScopeID      string `json:"scopeId,omitempty"`
	Location     string `json:"location,omitempty"`
	Reason       string `json:"reason"`
}

// Add 用途 在发现未完成的核验时记录问题并降低覆盖状态。
// 参数 doc 为可选的来源文档，location、reason 为范围和原因。
// 返回值 无。
func (coverage *Coverage) Add(doc Document, location, reason string) {
	coverage.Status = "partial"
	gap := CoverageGap{AttachmentID: doc.AttachmentID, FileName: maskPersonalData(doc.FileName),
		ScopeID: doc.ScopeID, Location: maskPersonalData(location), Reason: maskPersonalData(reason)}
	if !slices.Contains(coverage.Gaps, gap) {
		coverage.Gaps = append(coverage.Gaps, gap)
	}
}

// AuditCoverage 用途 根据原件范围、实际逐份处理状态和最终依据记录遗漏。
// 参数 docs、batch、checks 为原件、模型处理结果与最终核验结果，finished 表示模型完成终审。
// 返回值 可供人工定位未覆盖范围的批次覆盖记录。
func AuditCoverage(docs []Document, batch BatchResult, checks []Result, finished bool) *Coverage {
	coverage := &Coverage{Status: "complete", RuleExecutions: ruleExecutions(catalog, checks)}
	if batch.Coverage != nil {
		coverage.Status, coverage.Gaps = batch.Coverage.Status, slices.Clone(batch.Coverage.Gaps)
	}
	if !finished {
		if batch.comparisonFinished {
			coverage.Add(Document{}, "汇总终审", "部分模型终审规则未完成")
		} else {
			coverage.Add(Document{}, "跨材料比对", "未完成所有模型跨材料核验")
		}
	}
	missing := slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
		return rule.Status == "execution_failed"
	})
	if missing || len(checks) != len(catalog) || slices.ContainsFunc(checks, func(check Result) bool {
		return check.Status == "manual" && IsIncompleteRuleMessage(check.Message)
	}) {
		coverage.Add(Document{}, "审核规则", "部分规则缺少经核验的结论")
	}
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report && !IsSupplementalMaterial(doc.Kind) && doc.UnreadableReason == "" {
			continue
		}
		recordMaterialCoverage(coverage, doc, batch, checks)
	}
	return coverage
}

// recordMaterialCoverage 用途 保留各独立原件无法解析、未审及视觉核验不足的位置。
// 参数 coverage、doc、batch、checks 为覆盖记录、原件、逐件过程及终审结论。
// 返回值 无。
func recordMaterialCoverage(coverage *Coverage, doc Document, batch BatchResult, checks []Result) {
	for _, gap := range doc.VisualGaps {
		coverage.Add(doc, gap.Location, gap.Reason)
	}
	if doc.UnreadableReason != "" {
		coverage.Add(doc, "", doc.UnreadableReason)
		if len(doc.Lines) == 0 && len(doc.Images) == 0 {
			return
		}
	}
	pdf := strings.HasSuffix(strings.ToLower(doc.FileName), ".pdf")
	if slices.ContainsFunc(doc.Lines, func(line Line) bool { return strings.TrimSpace(line.Text) != "" }) {
		recordDocumentReviewCoverage(coverage, doc, batch.Materials)
	} else if doc.UnreadableReason == "" && (!pdf || len(doc.Lines) == 0) {
		coverage.Add(doc, "", "未取得可读取的原件正文")
	}
	if pdf {
		recordPDFVisualCoverage(coverage, doc, checks)
	}
	for _, check := range checks {
		for _, ref := range check.Evidence {
			if ref.materialKey() == doc.materialKey() && ref.Kind == "image_location" &&
				!hasVisualEvidence(doc, ref.Location, check.RuleID, checks) {
				coverage.Add(doc, ref.Location, missingImageCoverageReason(doc, ref.Location, check))
			}
		}
	}
	for _, image := range doc.Images {
		if image.Approved && !hasVisualEvidence(doc, image.Location, image.RuleID, checks) {
			coverage.Add(doc, image.Location, "该处批准的图像区域缺少可复核的结论")
		}
	}
}

// missingImageCoverageReason 用途 区分拓扑文字已读和设备连线尚未接受图文核验的原因。
// 参数 doc、location、check 分别为原件、图像证据位置和相关规则结果。
// 返回值 与该原图可用核验范围一致的覆盖缺口说明。
func missingImageCoverageReason(doc Document, location string, check Result) string {
	if doc.Kind != report || check.RuleID != "assets" || check.TopologyStatus != topologyPending {
		return "此处图像仍需核验，原图位置可供人工查阅"
	}
	if slices.ContainsFunc(doc.Images, func(image Image) bool {
		return image.Approved && isReportTopology(doc, image) &&
			(image.Location == location || strings.HasPrefix(image.Location, location+" · "))
	}) {
		return "此处拓扑图的已批准区域尚未完成视觉核验，设备连线和网络边界待核实"
	}
	const noApprovedRegion = "当前原件缺少已批准的视觉核验区域，设备连线和网络边界待核实"
	if slices.ContainsFunc(doc.LocalTopologyText, func(text TopologyText) bool {
		return text.Location == location && strings.TrimSpace(text.Text) != ""
	}) {
		return "本机已提取拓扑图文字。" + noApprovedRegion
	}
	return noApprovedRegion
}

// recordDocumentReviewCoverage 用途 留存正文可读但模型尚未核定的材料。
// 参数 coverage、doc、reviews 为批次覆盖记录、已读原件及逐份审核结果。
// 返回值 无，有未核范围时记入覆盖缺口。
func recordDocumentReviewCoverage(coverage *Coverage, doc Document, reviews []MaterialReview) {
	index := slices.IndexFunc(reviews, func(review MaterialReview) bool {
		return (materialKey{review.AttachmentID, review.FileName, review.ScopeID}) == doc.materialKey()
	})
	if index < 0 {
		coverage.Add(doc, "", "该份材料未完成模型审核")
	} else if review := reviews[index]; review.Status != "reviewed" {
		reason := review.FailureReason
		if reason == "" {
			reason = "该份材料未完成模型审核"
		}
		coverage.Add(doc, "", reason)
	}
}

// recordPDFVisualCoverage 用途 按物理页保留扫描正文、签章和图表仍未核实的区域。
// 参数 coverage、doc、checks 分别为覆盖记录、已读取物理页的 PDF 和已验证依据。
// 返回值 无，确认的覆盖缺口包含所在页。
func recordPDFVisualCoverage(coverage *Coverage, doc Document, checks []Result) {
	for _, line := range doc.Lines {
		if strings.TrimSpace(line.Text) == "" {
			coverage.Add(doc, line.Location, "该页无可读取文字，局部图像无法覆盖整个扫描页")
			continue
		}
		for _, hint := range pageVisualHints {
			if slices.ContainsFunc(hint.words, func(word string) bool { return strings.Contains(line.Text, word) }) &&
				!hasVisualEvidence(doc, line.Location, hint.rule, checks) {
				coverage.Add(doc, line.Location, hint.reason)
			}
		}
	}
}

var pageVisualHints = [...]struct {
	rule, reason string
	words        []string
}{
	{"seals", "该页的签章缺少图像核验依据", []string{"签字", "签名", "盖章", "签章"}},
	{"assets", "该页的拓扑图缺少图像核验依据", []string{"拓扑图"}},
	{"protection_level", "该页的矩阵选格缺少图像核验依据", []string{"保护等级矩阵"}},
}

// hasVisualEvidence 用途 检查最终结论是否实际引用来自该位置的可用观察。
// 参数 doc、location、rule、checks 为原件、位置、核验事项和最终结论。
// 返回值 存在相应的已送检图像证据时为真。
func hasVisualEvidence(doc Document, location, rule string, checks []Result) bool {
	for _, check := range checks {
		if check.RuleID != rule || check.TopologyStatus != "" && check.TopologyStatus != topologyObserved {
			continue
		}
		if slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.materialKey() == doc.materialKey() &&
				ref.Kind == "image" && ref.Quote != "" &&
				(ref.Location == location || strings.HasPrefix(ref.Location, location+" · "))
		}) {
			return true
		}
	}
	return false
}
