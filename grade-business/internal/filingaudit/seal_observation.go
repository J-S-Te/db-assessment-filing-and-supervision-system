package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// SealObservation 保存本机识别的红印印文、页坐标和物理页。
type SealObservation struct {
	Page       int        `json:"page"`
	BBox       [4]float64 `json:"bbox"`
	Text       string     `json:"text,omitempty"`
	DurationMS int64      `json:"durationMs,omitempty"`
}

// PlanLocalSealChecks 用途 在确认证据与单位一致时发布可定位的签章回执。
// 参数 docs、unit 为当前对象的材料和可信备案单位。
// 返回值 仅包含获得红章和属名双重依据的确定性回执。
func PlanLocalSealChecks(docs []Document, unit Unit) []AuditSubcheck {
	name := comparable(unit.Name)
	if utf8.RuneCountInString(name) < 4 {
		return nil
	}
	var checks []AuditSubcheck
	for _, doc := range docs {
		if len(doc.SealObservations) == 0 || (doc.Kind != form && doc.Kind != report) {
			continue
		}
		check := initialSealSubcheck(doc)
		if check.Status == "issue_found" {
			continue
		}
		index := slices.IndexFunc(doc.SealObservations, func(stamp SealObservation) bool {
			return stamp.Page > 0 && strings.Contains(comparable(stamp.Text), name)
		})
		if index < 0 {
			continue
		}
		stamp := doc.SealObservations[index]
		ref := check.target
		if ref.AttachmentID == "" {
			ref = doc.evidenceAt(fmt.Sprintf("第 %d 页", stamp.Page), "")
		}
		ref.Kind, ref.Quote = "image", unit.Name
		ref.PDFAnchor.Normalized = PDFNormalizedEvidenceAnchor{Page: stamp.Page, BBox: stamp.BBox}
		check.Status, check.Message = "checked", "已定位红色印章，印文与备案单位一致"
		check.target, check.Evidence = ref, []Evidence{ref}
		checks = append(checks, check)
	}
	return checks
}

// PublishLocalSealChecks 用途 让正式用章结论引用已核实红章，清除同份原件的旧视觉待核。
// 参数 checks、coverage、docs 为终态规则、覆盖账本和同版材料。
// 返回值 无。其他对象及确证缺章仍保留。
func PublishLocalSealChecks(checks []Result, coverage *Coverage, docs []Document) {
	if coverage == nil {
		return
	}
	verified := make(map[materialKey][]Evidence)
	for _, item := range coverage.Subchecks {
		if item.RuleID == "seals" && item.Status == "checked" && item.Message == "已定位红色印章，印文与备案单位一致" {
			verified[item.target.materialKey()] = item.Evidence
		}
	}
	if len(verified) == 0 {
		return
	}
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == "seals" && item.Status == "insufficient_evidence" &&
			(item.Key == "filing_cover_seal" || item.Key == "report_seal") && len(verified[item.target.materialKey()]) != 0
	})
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return len(verified[materialKey{gap.AttachmentID, gap.FileName, gap.ScopeID}]) != 0 &&
			(gap.SubcheckRuleID == "seals" || gap.visualRule == "seals" || gap.Reason == locatedSealMessage)
	})
	if slices.ContainsFunc(docs, func(doc Document) bool {
		return (doc.Kind == form || doc.Kind == report) && len(verified[doc.materialKey()]) == 0
	}) {
		return
	}
	if slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == "seals" && item.Status != "checked" && item.Status != "not_applicable"
	}) {
		return
	}
	for i := range checks {
		check := &checks[i]
		if check.RuleID != "seals" || check.Status == "fail" || slices.ContainsFunc(check.findings, func(item reviewFinding) bool {
			return item.Kind == "defect" || item.Kind == "cross_defect"
		}) {
			continue
		}
		check.Status, check.Message, check.findings = "pass", "已定位红色印章，印文与备案单位一致。", nil
		for _, doc := range docs {
			check.Evidence = appendUniqueTopologyEvidence(check.Evidence, verified[doc.materialKey()]...)
		}
		for i := range coverage.RuleExecutions {
			if coverage.RuleExecutions[i].RuleID == check.RuleID {
				coverage.RuleExecutions[i].Status = "checked"
			}
		}
	}
}
