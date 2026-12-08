package filingaudit

import (
	"fmt"
	"strings"
)

const (
	reportConclusionNameField              = "report_conclusion_object_name"
	reportConclusionTitle                  = "安全保护等级的确定"
	reportConclusionNameAssociationPending = "对象归属待核。备案表表二 01 与定级报告 R14 结论表的实填名称不同，" +
		"缺少可核实的同一对象依据，需确认材料归属。"
	reportConclusionNameRule = "定级报告“安全保护等级的确定”结论表的定级对象名称，读取同列表头正下方的实填单元格，" +
		"同一单元格中分行的文字合读为完整名称。引用实填值所在位置，并与备案表表二 01 核对。" +
		"该实填格空白或不可读时，注明具体位置待核。"
)

// reportConclusionNames 用途 读取最终安全保护等级结论表内的定级对象名称。
// 参数 doc 为保留 Word 表格行列位置的定级报告。
// 返回值 本小节结论表中实填的对象名称及原件证据。
func reportConclusionNames(doc Document) []value {
	var names []value
	inConclusion := false
	for index, line := range doc.Lines {
		text := fieldText(line.Text)
		if line.Structure == nil || line.Structure.Table == 0 {
			prefix := headingPrefix.FindString(text)
			if comparable(strings.TrimPrefix(text, prefix)) == reportConclusionTitle {
				inConclusion = true
			} else if strings.ContainsAny(prefix, "一二三四五六七八九十") {
				inConclusion = false
			}
			continue
		}
		if inConclusion && comparable(text) == "定级对象名称" {
			if name, ok := reportConclusionNameBelow(doc, index); ok {
				names = append(names, name)
			}
		}
	}
	return names
}

// reportConclusionNameBelow 用途 按同一表格的下一行同列读取名称，拼接同格段落。
// 参数 doc 为定级报告，headerIndex 为“定级对象名称”表头的段落下标。
// 返回值 实填名称及证据，缺少等级表头或下方实填值时返回假。
func reportConclusionNameBelow(doc Document, headerIndex int) (value, bool) {
	header := doc.Lines[headerIndex].Structure
	start := headerIndex
	for start > 0 {
		previous := doc.Lines[start-1].Structure
		if previous == nil || previous.Table != header.Table || previous.Row != header.Row {
			break
		}
		start--
	}
	var parts []string
	var first Line
	gradeHeader := false
	for _, line := range doc.Lines[start:] {
		pos := line.Structure
		if pos == nil || pos.Table != header.Table || pos.Row > header.Row+1 {
			break
		}
		text := fieldText(line.Text)
		key := protectionFieldKeys[comparable(text)]
		if pos.Row == header.Row {
			gradeHeader = gradeHeader || key == "level" || key == "business_level" || key == "system_level"
		} else if pos.Row == header.Row+1 && pos.Column == header.Column &&
			pos.VerticalMerge != "continue" && key == "" && filled(text) && levelValue(text) == "" {
			if len(parts) == 0 {
				first = line
			}
			parts = append(parts, text)
		}
	}
	if !gradeHeader || len(parts) == 0 {
		return value{}, false
	}
	name := strings.Join(parts, " ")
	return value{name, filingLineEvidence(doc, first, name)}, true
}

// claimsReportConclusionName 用途 识别旧格式中针对结论表名称实填值的说明。
// 参数 line 为系统信息审核中的单条模型结论。
// 返回值 明确比较表二 01 与 R14，或涉及结论表名称取值时为真。
func claimsReportConclusionName(line string) bool {
	text := comparable(line)
	if strings.Contains(text, "备案表") && strings.Contains(text, "表二01") &&
		containsOne(text, []string{"r14", "结论表", reportConclusionTitle}) &&
		(!containsOne(text, []string{"标题", "封面", "正文"}) ||
			containsOne(text, []string{"均为", "均填写为", "均写为", "均载明为"})) {
		return true
	}
	return containsOne(text, []string{"对象名称", "系统名称"}) &&
		!containsOne(text, []string{"标题", "封面", "正文", "r01"}) &&
		(containsOne(text, []string{"r14", "结论表", reportConclusionTitle}) ||
			strings.Contains(text, "定级报告") && containsOne(text, []string{"栏名", "表头"}))
}

// verifyReportConclusionName 用途 用结论表实填值复核名称批注及必要的跨材料对照。
// 参数 finding 为模型发现，index 为本轮可复核原件的出处索引。
// 返回值 已核对的发现及是否有足够的原件范围接管该条发现。
func verifyReportConclusionName(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	docs := citedFilingDocuments(index, finding.Evidence)
	reportDoc, ok := reportNameReviewDocument(report, docs, index)
	if !ok {
		return finding, false
	}
	names, refs := valuesFor(reportConclusionNames(reportDoc), dateObjectName)
	formDoc, hasForm := reportNameReviewDocument(form, docs, index)
	compare := hasForm || finding.Kind == "compare" || finding.Kind == "cross_defect" || strings.Contains(finding.Text, "备案表")
	finding.Field, finding.Code, finding.Place = reportConclusionNameField, "R14", "R14 结论表"
	finding.Source, finding.Evidence = "local_rules", refs
	if len(names) != 1 {
		finding.Kind = "pending"
		finding.Text = "请核对定级报告 R14 结论表中“定级对象名称”表头正下方的实填值。"
		return finding, true
	}
	finding.Kind = "checked"
	finding.Subject = refs[0].Quote
	finding.Text = fmt.Sprintf("定级报告 R14 结论表定级对象名称填报为“%s”。", refs[0].Quote)
	if compare {
		compareReportConclusionName(&finding, formDoc, reportDoc, names[0])
	}
	return finding, true
}

// reportNameReviewDocument 用途 确认名称核对所用的单份原件，优先采用当前发现引用的材料。
// 参数 kind、cited、index 为材料类别、已核验引文的原件及本轮原件索引。
// 返回值 可唯一定位的原件及是否找到，多个候选且无唯一引文时返回假。
func reportNameReviewDocument(kind string, cited []Document, index map[string]preparedSource) (Document, bool) {
	var doc Document
	for _, candidate := range cited {
		if candidate.Kind == kind {
			if doc.Kind != "" {
				return Document{}, false
			}
			doc = candidate
		}
	}
	if doc.Kind != "" {
		return doc, true
	}
	for _, source := range index {
		if source.Prompt.Category != kind || len(source.OriginalText) == 0 {
			continue
		}
		if doc.Kind != "" && doc.materialKey() != source.Ref.materialKey() {
			return Document{}, false
		}
		doc = Document{Kind: kind, AttachmentID: source.Ref.AttachmentID, FileName: source.Ref.FileName,
			ScopeID: source.Ref.ScopeID, Lines: source.OriginalText}
	}
	return doc, doc.Kind != ""
}

// compareReportConclusionName 用途 对照报告 R14 实填名称与备案表表二 01 的同一对象。
// 参数 finding、formDoc、reportDoc、reportName 为待更新结论、原件双方及报告的归一名称。
// 返回值 无，比较状态和可定位的原件证据写入 finding。
func compareReportConclusionName(finding *reviewFinding, formDoc, reportDoc Document, reportName string) {
	formFields := collect([]Document{formDoc})[form]
	names, known := filingTableTwoNames(formDoc)
	if !known {
		names = formFields["system"]
	}
	left, refs := valuesFor(names, dateObjectName)
	counts, _ := valuesFor(formFields[filingCurrentCount], objectCountValue)
	reportRef := finding.Evidence[0]
	formNumber, reportNumber := identityObjectNumber(formDoc), identityObjectNumber(reportDoc)
	sameNumber := formNumber != "" && formNumber == reportNumber
	hasBothNames := len(left) == 1 && separateMaterialSources(refs[0], reportRef)
	bothActual := hasBothNames && known && dateObjectName(refs[0].Quote) != "" && dateObjectName(reportRef.Quote) != ""
	if bothActual {
		finding.Evidence = []Evidence{reportRef, refs[0]}
	}
	batchNeedsPairing := len(counts) > 0 && (len(counts) != 1 || counts[0] != "1")
	if batchNeedsPairing && bothActual && len(counts) == 1 && counts[0] != "0" {
		// 本次对象总数由批次缺件规则负责，已经唯一配对的对象继续核对双方实填名称。
		batchNeedsPairing = !semanticSameObject(formDoc, reportDoc)
	}
	if !hasBothNames || batchNeedsPairing || hasAmbiguousObjectNumbers([]Document{formDoc, reportDoc}) ||
		left[0] != reportName && !sameNumber {
		finding.Kind = "pending"
		finding.Text = strings.TrimSuffix(finding.Text, "。") + "，请核对备案表表二 01 的同一对象名称。"
		if bothActual && left[0] != reportName && !sameNumber {
			finding.Text = reportConclusionNameAssociationPending
		} else if bothActual {
			finding.Text = "对象归属待核。请确认备案表表二 01 与报告 R14 是否属于同一对象。"
		}
		return
	}
	finding.Evidence = []Evidence{reportRef, refs[0]}
	if left[0] == reportName {
		finding.Text = fmt.Sprintf("定级报告 R14 结论表与备案表表二 01 的定级对象名称一致，均为“%s”。", reportRef.Quote)
		return
	}
	finding.Kind = "cross_defect"
	finding.Text = fmt.Sprintf("定级报告 R14 结论表与备案表表二 01 的定级对象名称不一致，实填分别为“%s”和“%s”。",
		reportRef.Quote, refs[0].Quote)
}
