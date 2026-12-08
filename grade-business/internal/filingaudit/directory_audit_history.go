package filingaudit

import (
	"fmt"
	"maps"
	"slices"
)

// DirectoryHistoricalObjects 用途 用有效备案原件的表一 14 及表二 02 确认实际对象编号。
// 参数 docs 为同一已通过备案案卷的材料，credit 为授权单位的归一信用代码。
// 返回值 可证实并去重的对象编号，及每份备案表的对象范围均可证实的标志。
func DirectoryHistoricalObjects(docs []Document, credit string) ([]string, bool) {
	all := map[string]bool{}
	complete := true
	for _, doc := range docs {
		if doc.Kind != form {
			complete = complete && (doc.Kind != "" || doc.UnreadableReason == "")
			continue
		}
		docCredit, _ := directoryAuditCredit(doc)
		if credit == "" || docCredit != credit {
			complete = false
			continue
		}
		current, _, currentOK := directoryAuditCount(doc, filingCurrentCount)
		objects, numbersOK := directoryAuditObjectNumbers(doc)
		complete = complete && currentOK && numbersOK && current == len(objects)
		for _, object := range objects {
			all[object] = true
		}
	}
	return slices.Sorted(maps.Keys(all)), complete && len(all) != 0
}

// directoryAuditObjectNumbers 用途 读取表二有真实定位的对象编号，保持历史号的实际位数。
// 参数 doc 为备案表原件。
// 返回值 去重后的对象编号，以及表二每行都成功定位且不重复的标志。
func directoryAuditObjectNumbers(doc Document) ([]string, bool) {
	numbers := map[string]bool{}
	rows := filingNumberRows(doc)
	complete := len(rows) != 0
	for _, row := range rows {
		raw, readable := filingObjectCellValue(row[1:])
		number := objectNumberValue(raw)
		if !readable || number == "" || len(filingNumberEvidence(doc, row[1:])) == 0 || numbers[number] {
			complete = false
			continue
		}
		numbers[number] = true
	}
	return slices.Sorted(maps.Keys(numbers)), complete
}

// directoryAuditCount 用途 确認表一 14 或 15 的唯一物理总数及所在单元格。
// 参数 doc 为同一份原件，key 为本次或累计数量字段。
// 返回值 实填值、原件证据及是否可读；同一原件存在多张表一时暂不合并。
func directoryAuditCount(doc Document, key string) (int, Evidence, bool) {
	if len(filingSubcheckTables(doc, 1)) != 1 {
		return 0, Evidence{}, false
	}
	blocks := slices.DeleteFunc(filingCountBlocks(doc), func(block filingCountBlock) bool {
		return block.key != key
	})
	if len(blocks) != 1 {
		return 0, Evidence{}, false
	}
	return filingPhysicalTotal(doc, blocks[0])
}

// directoryAuditHistoryCheck 用途 将表一 14 与已通过备案对象一起去重后对照表一 15。
// 参数 doc 为本次备案表，record 为同单位从正式有效备案原件核定的对象。
// 返回值 本平台历史核验结果。历史范围无法确认时保留待核并展示已核数量。
func directoryAuditHistoryCheck(doc Document, record DirectoryAuditRecord) AuditSubcheck {
	current, currentRef, currentOK := directoryAuditCount(doc, filingCurrentCount)
	total, totalRef, totalOK := directoryAuditCount(doc, filingTotalCount)
	outcome := evaluation{}
	outcome.addEvidence(currentRef, totalRef)
	numbers, numbersOK := directoryAuditObjectNumbers(doc)
	switch {
	case !currentOK || !totalOK:
		outcome.Manual = []string{"表一 14 或 15 缺少同一物理备案表的可定位实填总数"}
	case !numbersOK || current != len(numbers):
		outcome.Manual = []string{"表一 14 与可唯一定位的表二 02 对象编号未能逐一对应，累计总数待核"}
	case !record.HistoryComplete || len(record.ApprovedObjects) == 0:
		outcome.Manual = []string{"本地历史备案范围尚未核齐，无法核定表一 15 含本次的累计总数"}
		if len(record.ApprovedObjects) != 0 {
			outcome.Manual[0] += fmt.Sprintf("；已从有效批准件原件核实 %d 个历史对象", len(record.ApprovedObjects))
		}
	default:
		compareApprovedObjectHistory(&outcome, total, numbers, record.ApprovedObjects)
	}
	return directoryAuditCheck(doc, "object_number", directoryAuditHistoryField, "表一 14、15 与已通过备案对象", outcome)
}

// compareApprovedObjectHistory 用途 对本次与历史编号去重并计算本平台累计总数。
// 参数 outcome、total、current、approved 为核验结果、表一 15 实填数、本次及已通过对象编号。
// 返回值 无。保留本平台记录的算式和实填差异。
func compareApprovedObjectHistory(outcome *evaluation, total int, current, approved []string) {
	all := map[string]bool{}
	for _, id := range approved {
		all[id] = true
	}
	history := len(all)
	for _, id := range current {
		all[id] = true
	}
	text := fmt.Sprintf("本平台有效批准历史对象 %d 个，表一 14 实填本次对象 %d 个，按对象编号去重后共 %d 个，表一 15 实填 %d 个",
		history, len(current), len(all), total)
	switch {
	case total < len(all):
		outcome.Failed = []string{text + "，实填累计数少于已核对象数"}
	case total > len(all):
		outcome.Manual = []string{text + "，请核实超出本平台记录的对象及其有效备案凭据"}
	default:
		outcome.Notes = []string{text + "，与本平台记录一致"}
	}
}
