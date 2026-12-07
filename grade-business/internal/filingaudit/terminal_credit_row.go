package filingaudit

// terminalCreditHeading 用途 从唯一备案表的实体02行定位与核验值格对应的题签。
// 参数 doc 为当前备案表，proof 为已核验的02实填。
// 返回值 同表同行的实际题签。旧版无物理结构或规则范围不明时为空。
func terminalCreditHeading(doc Document, proof Evidence) Evidence {
	tables := filingSubcheckTables(doc, 1)
	if len(tables) != 1 {
		return Evidence{}
	}
	var heading Evidence
	var seen bool
	for _, row := range tables[0].rows {
		cells := filingLabeledCells(row.Cells, filingUnitCreditSpec.number, labels[filingUnitCreditSpec.field])
		if len(cells) == 0 {
			continue
		}
		if seen {
			return Evidence{}
		}
		seen = true
		heading = terminalCreditRowHeading(doc, cells, proof, tables[0].table.page+1)
	}
	return heading
}

// terminalCreditRowHeading 用途 验证题签和值格属于同一实体表一02行且实填正确。
// 参数 doc、cells 为原件和字段单元格，proof 为当前实填回执，table 为物理表序号。
// 返回值 能唯一映射到该实填的题签位置和文本。
func terminalCreditRowHeading(doc Document, cells []filingFormCell, proof Evidence, table int) Evidence {
	if len(cells) < 2 || cells[1].Location != proof.Location || cells[0].Line < 0 ||
		cells[0].Line >= len(doc.Lines) || cells[1].Line < 0 || cells[1].Line >= len(doc.Lines) {
		return Evidence{}
	}
	label, value := doc.Lines[cells[0].Line], doc.Lines[cells[1].Line]
	left, right := label.Structure, value.Structure
	if label.Location != cells[0].Location || value.Location != proof.Location ||
		left == nil || right == nil || left.Table != table || right.Table != table ||
		left.Row < 1 || left.Row != right.Row || left.Column < 1 ||
		right.Column != left.Column+max(left.ColumnSpan, 1) ||
		filingCreditCodeValue(fieldText(value.Text)) != filingCreditCodeValue(proof.Quote) {
		return Evidence{}
	}
	heading := filingLineEvidence(doc, label, fieldText(label.Text))
	heading.WordAnchor = originalWordAnchor(label)
	return heading
}

// citesTerminalCreditHeading 用途 确认模型使用的题签证据可以归回同行真实值格。
// 参数 ref 为模型证据，heading 为已核题签，proof 为相邻实际值。
// 返回值 同一物理题签及其选配值与原件完全一致时为真。
func citesTerminalCreditHeading(ref, heading, proof Evidence) bool {
	if heading.AttachmentID == "" || typedIssueAnchor(ref) != typedIssueAnchor(heading) ||
		(ref.WordAnchor != (WordEvidenceAnchor{}) && ref.WordAnchor != heading.WordAnchor) {
		return false
	}
	text := comparable(ref.Quote)
	title := comparable(heading.Quote)
	return text == title || text == title+comparable(proof.Quote)
}

// terminalCreditObjectSubject 用途 核对可用于表一02事项归并的已核对象名称。
// 参数 doc 为唯一备案表，docs 为本案原件，receipts 为本案已保存的字段回执。
// 返回值 与表二01和报告R14的实际名称格均相符的唯一名称，范围或回执有歧义时为空。
func terminalCreditObjectSubject(doc Document, docs []Document, receipts []AuditSubcheck) string {
	reportDoc, ok := issueReviewDocument(docs, report)
	if !ok {
		return ""
	}
	var proof AuditSubcheck
	for _, receipt := range receipts {
		if receipt.RuleID != SystemInformationRuleID || receipt.Key != reportConclusionNameField {
			continue
		}
		if proof.Key != "" || receipt.Status != "checked" || len(receipt.Evidence) != 2 {
			return ""
		}
		proof = receipt
	}
	if proof.Key == "" {
		return ""
	}
	actual := identityNameSubcheck(doc, reportDoc)
	if actual.Status != "checked" || actual.ScopeKey != proof.ScopeKey || len(actual.Evidence) != 2 ||
		!issueEvidenceMatches(proof.Evidence, actual.Evidence, true) ||
		!issueEvidenceMatches(actual.Evidence, proof.Evidence, true) {
		return ""
	}
	name := dateObjectName(proof.Evidence[0].Quote)
	if name != dateObjectName(proof.Evidence[1].Quote) {
		return ""
	}
	return comparable(name)
}
