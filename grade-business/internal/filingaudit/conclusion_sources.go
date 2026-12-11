package filingaudit

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
)

type conclusionSourceIndex struct {
	materials  map[string][]materialKey
	word       wordEvidenceIndex
	pdf        pdfEvidenceIndex
	dataSheets map[materialKey]map[string]int
}

// newConclusionSourceIndex 用途 索引终审快照中可独立打开的原件。
// 参数 docs 为当批所有真实材料及来源坐标。
// 返回值 按原件归属和物理位置读取的索引。
func newConclusionSourceIndex(docs []Document) conclusionSourceIndex {
	index := conclusionSourceIndex{materials: make(map[string][]materialKey),
		word: newWordEvidenceIndex(docs), pdf: newPDFEvidenceIndex(docs),
		dataSheets: make(map[materialKey]map[string]int)}
	for _, doc := range docs {
		keys := index.materials[doc.AttachmentID]
		if !slices.Contains(keys, doc.materialKey()) {
			index.materials[doc.AttachmentID] = append(keys, doc.materialKey())
		}
		if sheets := conclusionDataSheetLocations(doc); len(sheets) > 0 {
			index.dataSheets[doc.materialKey()] = sheets
		}
	}
	return index
}

// conclusionDataSheetLocations 用途 按解析器识别的物理表六顺序标记各张表的值格。
// 参数 doc 为原始备案表，包含按表格行绑定的实际坐标。
// 返回值 同一原件存在多张表六时的段落与顺序，单张表无需额外标签。
func conclusionDataSheetLocations(doc Document) map[string]int {
	if doc.Kind != form {
		return nil
	}
	sheets := filingSubcheckTables(doc, 6)
	if len(sheets) < 2 {
		return nil
	}
	locations := make(map[string]int)
	for i, sheet := range sheets {
		for _, row := range sheet.rows {
			for _, cell := range row.Cells {
				if cell.Location != "" {
					locations[cell.Location] = i + 1
				}
			}
		}
	}
	return locations
}

// dataSheetLabel 用途 让相同字段在不同数据摸底分表上可直接区分。
// 参数 refs 为这一条结论的全部真实出处。
// 返回值 唯一对应一张表时的显示标记，跨表比较保持原说明。
func (index conclusionSourceIndex) dataSheetLabel(refs []Evidence) string {
	var number int
	var material materialKey
	for _, ref := range refs {
		key := ref.materialKey()
		sheet := index.dataSheets[key][ref.Location]
		if sheet == 0 {
			continue
		}
		if number != 0 && (number != sheet || material != key) {
			return ""
		}
		number, material = sheet, key
	}
	if number == 0 {
		return ""
	}
	return fmt.Sprintf("[表六第%d张] ", number)
}

// bind 用途 在比较结论前统一原件身份并补齐可复现的段格与页坐标。
// 参数 refs 为规则、模型、本地计算或覆盖来源的原件引用。
// 返回值 独立的定位副本，查阅摘录不会写入正式引文。
func (index conclusionSourceIndex) bind(refs []Evidence) []Evidence {
	canonical := slices.Clone(refs)
	for i, ref := range canonical {
		if ref.FileName == "" || ref.FileName == ref.AttachmentID {
			for _, key := range index.materials[ref.AttachmentID] {
				if ref.ScopeID == key.scopeID && ref.FileName != key.fileName {
					if canonical[i].FileName != ref.FileName {
						canonical[i].FileName = ref.FileName
						break
					}
					canonical[i].FileName = key.fileName
				}
			}
		}
		if ref.Kind == "math" && canonical[i].FileName != ref.AttachmentID {
			canonical[i].Kind = ""
		}
	}
	canonical = index.pdf.anchor(index.word.anchor(canonical))
	for i, ref := range canonical {
		if ref.Quote == "" && ref.PreviewText == "" && (ref.Kind == "" || ref.Kind == "text") {
			line := index.word[ref.materialKey()][ref.Location]
			canonical[i].PreviewText = boundedEvidenceQuote(line.text, 120)
		}
		canonical[i] = redactEvidence(canonical[i])
	}
	return canonical
}

// bindEvidence 用途 过滤缺少可打开位置也没有原文的字段标签。
// 参数 refs 为各来源声称的原件引用。
// 返回值 保留可定位的证据及真实引文，避免无效引用参与同位置判断。
func (index conclusionSourceIndex) bindEvidence(refs []Evidence) []Evidence {
	return slices.DeleteFunc(index.bind(refs), func(ref Evidence) bool {
		if ref.AttachmentID == "" || ref.HasDirectQuote() || ref.VisualRegionID != "" {
			return false
		}
		word := ref.WordAnchor
		return !hasPhysicalReviewLocation(ref) && word.Table == 0 && word.TableIndex == 0 &&
			ref.PDFAnchor.Normalized.Page == 0
	})
}

// bindLocations 用途 给人工查阅范围补齐坐标和原件上下文。
// 参数 locations 为经服务确认的查阅入口。
// 返回值 保留原有标签的查阅位置，引文仍为空。
func (index conclusionSourceIndex) bindLocations(locations []IssueReviewLocation) []IssueReviewLocation {
	refs := make([]Evidence, 0, len(locations))
	for _, location := range locations {
		ref := location.Evidence
		ref.Quote, ref.HighlightSnippet = "", ""
		refs = append(refs, ref)
	}
	locations = slices.Clone(locations)
	for i, ref := range index.bind(refs) {
		locations[i].Evidence = ref
	}
	return locations
}

// addConclusionNavigation 用途 通过现有原件查阅器恢复缺少证据的检查点入口。
// 参数 result、docs 为收口后的结论与真实原件，index 为已绑定的原件坐标。
// 返回值 无。章节标题仅作为查阅线索，不当作实填原文验收。
func addConclusionNavigation(result []AuditConclusion, docs []Document, index conclusionSourceIndex) {
	review := make([]Issue, len(result))
	for i, item := range result {
		if item.Conclusion != "pending" || len(item.ReviewLocations) != 0 ||
			slices.ContainsFunc(item.Evidence, hasPhysicalReviewLocation) {
			continue
		}
		issue := Issue{Status: "pending", Field: item.CheckKey, Message: item.Reason}
		registered := slices.IndexFunc(checkpointRegistry, func(check checkpointRegistration) bool {
			return check.CheckpointID == item.CheckKey && check.RuleID == auditConclusionRule(item)
		})
		if registered >= 0 {
			issue.Code = checkpointRegistry[registered].ReportCheck
		}
		review[i] = issue
	}
	AttachIssueReviewLocations(docs, review, nil)
	for i, issue := range review {
		if len(issue.ReviewLocations) != 0 {
			result[i].ReviewLocations = index.bindLocations(issue.ReviewLocations)
		}
	}
}

// auditGapConclusionID 用途 给同字段的不同对象或原件缺口分配独立复核标识。
// 参数 gap 为当前批次待核范围。
// 返回值 与归属及位置绑定的稳定结论标识。
func auditGapConclusionID(gap CoverageGap) string {
	key := strings.Join([]string{gap.SubcheckScopeKey, gap.AttachmentID, gap.FileName, gap.ScopeID, gap.Location}, "\x00")
	fingerprint := sha256.Sum256([]byte(key))
	return fmt.Sprintf("gap:%s:%s:%x", gap.SubcheckRuleID, gap.SubcheckKey, fingerprint[:12])
}

// mergeConclusionSources 用途 合并正式引用和人工查阅范围，保持二者原有语义。
// 参数 prior 为合并后的结论，item 为同一事实的另一条记录。
// 返回值 无。
func mergeConclusionSources(prior *AuditConclusion, item AuditConclusion) {
	prior.checkpointScope = firstNonEmpty(prior.checkpointScope, item.checkpointScope)
	prior.Evidence = appendUniqueEvidence(prior.Evidence, item.Evidence...)
	prior.ReviewLocations = mergeIssueReviewLocations(prior.ReviewLocations, item.ReviewLocations)
}
