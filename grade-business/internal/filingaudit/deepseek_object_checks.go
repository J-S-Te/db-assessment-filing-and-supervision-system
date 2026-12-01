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
	number := containsOne(text, []string{"定级对象编号", "表二02", "顺序号", "后三位"})
	current := strings.Contains(text, "表一14") || containsOne(text, labels[filingCurrentCount])
	total := containsOne(text, []string{"表一15", "累计总数", "定级对象总数"})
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
		checkStructuredFilingNumbers(out, doc)
		fields := collect([]Document{doc})[form]
		for _, item := range fields["object"] {
			if number := objectNumberValue(item.text); number != "" {
				out.Notes = append(out.Notes, fmt.Sprintf("表二 02 定级对象编号为 %s，备案年份后两位为 %s，本单位顺序号为 %s", number, number[:2], number[2:]))
				out.addEvidence(item.source)
			}
		}
		if len(out.Notes)+len(out.Failed) == 0 {
			out.Manual = append(out.Manual, "请核对表二 02 同一行全部编号格及本次备案登记依据")
		}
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
	if len(out.Notes)+len(out.Failed) == 0 {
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
	fields := collect([]Document{doc})[form]
	current := out.read(fields[filingCurrentCount], objectCountValue)
	total := out.read(fields[filingTotalCount], objectCountValue)
	if len(current) != 1 || len(total) != 1 {
		out.Manual = append(out.Manual, "请分别核对表一 14 本次对象数与表一 15 含本次备案的累计对象数")
		return
	}
	currentCount, _ := strconv.Atoi(current[0])
	totalCount, _ := strconv.Atoi(total[0])
	if totalCount < currentCount {
		out.Failed = append(out.Failed, fmt.Sprintf("表一 15 累计总数 %d 小于表一 14 本次备案对象数 %d", totalCount, currentCount))
		return
	}
	out.Notes = append(out.Notes, fmt.Sprintf("表一 14 本次备案对象数为 %d，表一 15 含本次的累计总数为 %d，累计数满足表内关系", currentCount, totalCount))
}
