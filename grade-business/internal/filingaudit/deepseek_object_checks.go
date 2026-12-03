package filingaudit

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// filingObjectReviewField 用途 区分编号、两项数量和把编号误作数量的混合判断。
// 参数 line 为模型关于定级对象编号的单条结论。
// 返回值 可用备案表实填字段复核的字段标识。
func filingObjectReviewField(line string) string {
	text := comparable(line)
	number := containsOne(text, []string{"定级对象编号", "表二02", "顺序号", "末四位", "后三位"})
	current := containsOne(text, []string{"表一14", "本次备案的定级对象总数", "本次备案对象总数"}) ||
		containsOne(text, labels[filingCurrentCount])
	total := containsOne(text, []string{"表一15", "累计总数"}) || !current && strings.Contains(text, "定级对象总数")
	if !number && containsOne(text, []string{"报告", "r14"}) && strings.Contains(text, "等级") {
		return ""
	}
	switch {
	case current && total || number && (current || total):
		return filingCountRelation
	case current:
		return filingCurrentCount
	case total:
		return filingTotalCount
	case number:
		return filingObjectField
	default:
		return ""
	}
}

// verifyFilingObjectFact 用途 用同一份备案表校正对编号和两项数量的片段误读。
// 参数 finding 为单条发现，index 为本轮证据及各自可定位的原件。
// 返回值 修正结论及该发现是否由物理字段核验接管。
func verifyFilingObjectFact(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if finding.Kind == "cross_defect" || containsOne(comparable(finding.Text), []string{"报告", "r14"}) {
		return finding, false
	}
	if inferred := filingObjectReviewField(finding.Text); inferred != "" {
		finding.Field = inferred
	}
	switch finding.Field {
	case filingObjectField, filingCurrentCount, filingTotalCount, filingCountRelation:
	default:
		return finding, false
	}
	docs := citedFilingDocuments(index, finding.Evidence)
	docs = slices.DeleteFunc(docs, func(doc Document) bool { return doc.Kind != form })
	var verified evaluation
	if len(docs) == 1 {
		evaluateFilingObjectFact(&verified, docs[0], finding.Field)
	} else if finding.Field == filingObjectField {
		verified.Manual = append(verified.Manual, filingObjectSerialPending)
	}
	finding.Source, finding.Evidence = "local_rules", verified.Evidence
	switch {
	case len(verified.Failed) != 0:
		finding.Kind, finding.Text = "defect", strings.Join(verified.Failed, "。")+"。"
	case len(verified.Manual) != 0:
		finding.Kind, finding.Text = "pending", strings.Join(verified.Manual, "。")+"。"
	case len(verified.Notes) != 0:
		finding.Kind, finding.Text = "checked", strings.Join(verified.Notes, "。")+"。"
	default:
		finding.Kind, finding.Text = "pending", "请按同一份备案表核对对应栏位的完整实填值。"
	}
	return finding, true
}

// evaluateFilingObjectFact 用途 按表二 02 或表一 14、15 的独立口径复算事实。
// 参数 out 为本条核验结果，doc 为有证据关联的原件，field 为对应栏位。
// 返回值 无。
func evaluateFilingObjectFact(out *evaluation, doc Document, field string) {
	if field == filingObjectField {
		evaluateFilingNumber(out, doc)
		return
	}
	if field == filingCountRelation {
		verifyFilingCountRelation(out, doc)
		return
	}
	for _, block := range filingCountBlocks(doc) {
		if block.key == field {
			if note := inspectCountBlock(doc, out, block); note != "" {
				out.Notes = append(out.Notes, note)
			}
		}
	}
	if field == filingCurrentCount && len(out.Notes)+len(out.Manual)+len(out.Failed) == 0 {
		checkUnstructuredCurrentCount(out, doc)
	}
	if len(out.Notes)+len(out.Manual)+len(out.Failed) == 0 {
		column := "表一 14 本次备案的对象数"
		if field == filingTotalCount {
			column = "表一 15 含本次备案的累计对象数"
		}
		out.Manual = append(out.Manual, "请核对"+column+"及其各级实际数量")
	}
}

// verifyFilingCountRelation 用途 比较本次和累计两栏的总数，编号顺序不参与数量判定。
// 参数 out 为复算结果，doc 为单份备案表。
// 返回值 无。
func verifyFilingCountRelation(out *evaluation, doc Document) {
	if tables := filingSubcheckTables(doc, 1); len(tables) != 0 {
		blocks := filingCountBlocks(doc)
		for _, table := range tables {
			verifyPhysicalFilingCountRelation(out, doc, countBlocksOnPage(blocks, table.table.page))
		}
		return
	}
	fields := collect([]Document{doc})[form]
	current := out.read(fields[filingCurrentCount], objectCountValue)
	total := out.read(fields[filingTotalCount], objectCountValue)
	if len(current) != 1 || len(total) != 1 {
		out.Manual = append(out.Manual, filingCountRelationPending)
		return
	}
	currentCount, _ := strconv.Atoi(current[0])
	totalCount, _ := strconv.Atoi(total[0])
	compareFilingCountTotals(out, currentCount, totalCount)
}

const filingCountRelationPending = "请分别核对表一 14 本次对象数与表一 15 含本次备案的累计对象数"

// verifyPhysicalFilingCountRelation 用途 比较同一物理表中的两个唯一实填总数。
// 参数 out、doc、blocks 为核验结果、原件和同一物理表的数量块。
// 返回值 无，栏位缺失、重复或不可读时保留待核。
func verifyPhysicalFilingCountRelation(out *evaluation, doc Document, blocks []filingCountBlock) {
	if len(blocks) != 2 || blocks[0].key == blocks[1].key {
		out.Manual = append(out.Manual, filingCountRelationPending)
		return
	}
	current, total := blocks[0], blocks[1]
	if current.key == filingTotalCount {
		current, total = total, current
	}
	currentCount, currentRef, hasCurrent := filingPhysicalTotal(doc, current)
	totalCount, totalRef, hasTotal := filingPhysicalTotal(doc, total)
	if !hasCurrent || !hasTotal {
		out.Manual = append(out.Manual, filingCountRelationPending)
		return
	}
	out.addEvidence(currentRef, totalRef)
	compareFilingCountTotals(out, currentCount, totalCount)
}

// filingPhysicalTotal 用途 读取表一 14 或 15 标签后的实际总数格。
// 参数 doc 和 block 为原件及同一张物理表的已识别数量栏。
// 返回值 可复算总数、原文位置及是否读取齐全。
func filingPhysicalTotal(doc Document, block filingCountBlock) (int, Evidence, bool) {
	if len(block.cells) < 2 {
		return 0, Evidence{}, false
	}
	cell := block.cells[1]
	count, err := strconv.Atoi(objectCountValue(cell.Text))
	ref := filingCellEvidence(doc, cell)
	return count, ref, err == nil && ref.Location != "" && ref.Quote != ""
}

// compareFilingCountTotals 用途 复算本次与累计总数关系。
// 参数 out 为核验结果，currentCount 和 totalCount 为原件实填的本次及累计总数。
// 返回值 无，累计无法包含本次数量时附加明确缺陷。
func compareFilingCountTotals(out *evaluation, currentCount, totalCount int) {
	if totalCount < currentCount {
		out.Failed = append(out.Failed, fmt.Sprintf("表一 15 累计总数 %d 小于表一 14 本次备案对象数 %d", totalCount, currentCount))
		return
	}
	out.Notes = append(out.Notes, fmt.Sprintf("表一 14 本次备案对象数为 %d，表一 15 含本次的累计总数为 %d，累计数满足表内关系", currentCount, totalCount))
}
