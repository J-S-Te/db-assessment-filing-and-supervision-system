package filingaudit

import (
	"cmp"
	"slices"
	"strings"
)

const locatedSealMessage = "已定位落款单位及（盖章）字样，需人工查验原件印章图像"

// recordSemanticManualGap 用途 保留模型已定位的待核说明及原件出处。
// 参数 coverage、job、receipt 为覆盖账本、对象包与原子回执。
// 返回值 无，未取得实际证据时沿用常规待核来源。
func recordSemanticManualGap(coverage *Coverage, job semanticJob, receipt semanticReceipt) {
	spec, result := receipt.spec, receipt.result
	if !job.compact || len(result.Evidence) == 0 || len(result.findings) != 0 {
		recordSemanticGap(coverage, job, spec, GapKindFieldUnverified, result.Message, result.findings...)
		return
	}
	ref := result.Evidence[0]
	doc := Document{AttachmentID: ref.AttachmentID, FileName: ref.FileName, ScopeID: ref.ScopeID}
	scope := fieldSubcheckScope(doc, "")
	coverage.recordGap(CoverageGap{
		AttachmentID: ref.AttachmentID, FileName: ref.FileName, ScopeID: ref.ScopeID,
		Location: ref.Location, Kind: GapKindFieldUnverified, Reason: result.Message,
		SubcheckRuleID: spec.RuleID, SubcheckKey: spec.CheckpointID, SubcheckScopeKey: scope,
	})
	coverage.Subchecks = append(coverage.Subchecks, AuditSubcheck{
		RuleID: spec.RuleID, Key: spec.CheckpointID, ScopeKey: scope,
		Title: cmp.Or(spec.ReportCheck, "备案材料核验"), Status: "insufficient_evidence", Message: result.Message,
		Evidence: result.Evidence, target: ref,
	})
}

// bindSemanticGapAnchor 用途 将待核事项定位到所属材料的已读原文。
// 参数 coverage、doc、job、spec、gap 为覆盖记录、目标原件、已投喂范围、检查职责和缺口。
// 返回值 无。签章文字只提供原件导航，仍须查看印章图像。
func bindSemanticGapAnchor(coverage *Coverage, doc Document, job semanticJob,
	spec checkpointRegistration, gap *CoverageGap,
) {
	if ref, title := semanticSealTextAnchor(doc, spec.CheckpointID); ref.Location != "" {
		gap.Location, gap.Reason = ref.Location, locatedSealMessage
		coverage.Subchecks = append(coverage.Subchecks, AuditSubcheck{
			RuleID: spec.RuleID, Key: spec.CheckpointID, ScopeKey: gap.SubcheckScopeKey,
			Title: title, Status: "insufficient_evidence", Message: locatedSealMessage,
			Evidence: []Evidence{ref}, target: ref,
		})
		return
	}
	location := ""
	for _, source := range job.sources {
		ref := source.Ref
		if ref.materialKey() != doc.materialKey() || !hasPhysicalReviewLocation(ref) ||
			!semanticTargetSource(spec, source, job.sources) {
			continue
		}
		if source.Prompt.Metadata.SubsectionCode == spec.ReportCheck {
			location = ref.Location
			break
		}
		location = cmp.Or(location, ref.Location)
	}
	gap.Location = cmp.Or(location, gap.Location)
}

// semanticSealTextAnchor 用途 查找封面或末尾落款处唯一的具名盖章文字。
// 参数 doc、checkpoint 为同一对象的备案表或定级报告及要求的用章位置。
// 返回值 可核对的文字锚点与子项名称；无法唯一识别时保留原待核。
func semanticSealTextAnchor(doc Document, checkpoint string) (Evidence, string) {
	var section, title string
	switch {
	case doc.Kind == form && checkpoint == "filing_cover_seal":
		section, title = "COVER", "备案表封面用章"
	case doc.Kind == report && checkpoint == "report_seal":
		section, title = "R14", "定级报告签章"
	default:
		return Evidence{}, ""
	}
	var match Evidence
	for i, code := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		if code != section || !hasNamedSealText(line.Text) {
			continue
		}
		ref := anchoredFilingLine(doc, line)
		if !hasPhysicalReviewLocation(ref) {
			continue
		}
		if match.Location != "" {
			return Evidence{}, ""
		}
		match = ref
	}
	return match, title
}

// hasNamedSealText 用途 识别印章题签前的署名或单位盖章栏后的实填署名。
// 参数 text 为同一原件段落的文字。
// 返回值 能区分实填单位与空白印章题签时为真。
func hasNamedSealText(text string) bool {
	unitLabels := []string{"单位", "单位名称", "备案单位", "备案单位名称", "受理备案单位",
		"定级单位", "定级责任单位", "定级责任单位名称", "责任单位", "填报单位", "报告单位"}
	return slices.ContainsFunc([]string{"（盖章）", "(盖章)", "（签章）", "(签章)"}, func(marker string) bool {
		before, after, found := strings.Cut(fieldText(text), marker)
		if !found {
			return false
		}
		name := before
		if after = strings.TrimSpace(after); after != "" {
			if !slices.Contains(unitLabels, comparable(before)) {
				return false
			}
			name = strings.TrimLeft(after, "：: ")
		} else if _, value, labeled := strings.Cut(strings.ReplaceAll(before, "：", ":"), ":"); labeled {
			name = value
		}
		name = dateObjectName(name)
		return len([]rune(name)) >= 2 && !slices.Contains(unitLabels, name) &&
			!containsOne(name, []string{"示例", "说明"})
	})
}

// hasPhysicalReviewLocation 用途 判断出处是否具备原件可打开的位置。
// 参数 ref 为实际原件引用或历史记录中的导航信息。
// 返回值 具有 Word 段格、PDF 页，或等效真实段页号时为真。
func hasPhysicalReviewLocation(ref Evidence) bool {
	location, _, _ := strings.Cut(ref.Location, " · ")
	return ref.WordAnchor.Paragraph > 0 || ref.PDFAnchor.Page > 0 ||
		originalWordParagraph.MatchString(location) || issuePageLocation.MatchString(ref.Location)
}
