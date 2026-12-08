package filingaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// fieldSubcheckScope 用途 为原件范围或重复字段所在行生成稳定的对账键。
// 参数 doc 为当前原件，location 为登记字段的原始位置，同份材料通用字段可留空。
// 返回值 不暴露原件名称与成员路径的范围指纹。
func fieldSubcheckScope(doc Document, location string) string {
	scope := strings.Join([]string{doc.AttachmentID, doc.FileName, doc.ScopeID, location}, "\x00")
	digest := sha256.Sum256([]byte(scope))
	return hex.EncodeToString(digest[:])
}

// plannedFieldSubcheck 用途 把一个必审字段的本地核对与自身证据单独记录。
// 参数 doc 为字段归属原件，ruleID、key、title 为所属规则、字段和名称，outcome 为该字段的核对。
// 返回值 可入库的字段回执，证据不足时保持待核。
func plannedFieldSubcheck(doc Document, ruleID, key, title string, outcome evaluation) AuditSubcheck {
	check := AuditSubcheck{RuleID: ruleID, Key: key, Title: title,
		ScopeKey: fieldSubcheckScope(doc, ""), Status: "insufficient_evidence", target: doc.evidenceAt("", ""),
		partial: len(outcome.Manual) != 0}
	for _, ref := range outcome.Evidence {
		if ref.AttachmentID != "" && ref.Location != "" && strings.TrimSpace(ref.Quote) != "" &&
			ref.Kind != "image_location" && !slices.Contains(check.Evidence, ref) {
			check.Evidence = append(check.Evidence, ref)
		}
	}
	switch {
	case len(check.Evidence) == 0:
		check.Message = title + "缺少可定位的实填依据"
	case len(outcome.Failed) > 0:
		check.Status = "issue_found"
		check.Message = strings.Join(outcome.Failed, "。")
		if len(outcome.findings) == 1 {
			check.finding = outcome.findings[0]
		}
	case len(outcome.Manual) > 0:
		check.Message = strings.Join(outcome.Manual, "。")
	default:
		check.Status = "checked"
		check.Message = strings.Join(outcome.Notes, "。")
	}
	return check
}

// planObjectNumberSubchecks 用途 按物理备案表登记对象编号以及本次和累计数量。
// 参数 docs 为本批备案原件及其已解析的物理表格。
// 返回值 编号、分级数量、同表总数及有证据的 R14 等级对照回执。
func planObjectNumberSubchecks(docs []Document) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		blocks := filingCountBlocks(doc)
		for _, group := range filingSubcheckTables(doc, 1, 2) {
			if group.table.number == 1 {
				plan = append(plan, planFilingCountTable(doc, group, blocks)...)
			} else {
				plan = append(plan, planNumberTable(doc, group)...)
			}
		}
	}
	return append(plan, filingCurrentCountLevelSubchecks(docs)...)
}

// planNumberTable 用途 为当前表二实际编号行或整栏缺失保留核验回执。
// 参数 doc、group 为原件和当前物理表二。
// 返回值 当前物理表的每条编号回执，整栏缺失时定位表首。
func planNumberTable(doc Document, group filingSubcheckRows) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, row := range group.rows {
		if cells := filingTableTwoField(row.Cells, "02", labels["object"]); len(cells) != 0 {
			plan = append(plan, plannedObjectNumber(doc, cells))
		}
	}
	if len(plan) == 0 {
		check := plannedFieldSubcheck(doc, "object_number", filingObjectField,
			"表二 02 定级对象编号", evaluation{})
		setFieldOccurrence(&check, doc, group.first)
		plan = append(plan, check)
	}
	return plan
}

// planFilingCountTable 用途 分别复算当前表一的 14、15 分级数量和同表总数关系。
// 参数 doc、group 为原件和当前物理表一，blocks 为原件的全部数量块。
// 返回值 当前表的数量回执，缺失栏与缺失关系定位至表首。
func planFilingCountTable(doc Document, group filingSubcheckRows, blocks []filingCountBlock) []AuditSubcheck {
	var plan []AuditSubcheck
	blocks = countBlocksOnPage(blocks, group.table.page)
	for _, field := range []struct{ key, title string }{
		{filingCurrentCount, "表一 14 本次备案的定级对象数量"},
		{filingTotalCount, "表一 15 定级对象总数（含本次备案）"},
	} {
		found := false
		for _, block := range blocks {
			if block.key == field.key {
				plan = append(plan, plannedCountBlock(doc, group.first, block, field.title)...)
				found = true
			}
		}
		if !found {
			check := plannedFieldSubcheck(doc, "object_number", field.key, field.title+"分级数量验算", evaluation{})
			setFieldOccurrence(&check, doc, group.first)
			plan = append(plan, check)
		}
	}
	var outcome evaluation
	verifyPhysicalFilingCountRelation(&outcome, doc, blocks)
	check := plannedFieldSubcheck(doc, "object_number", filingCountRelation,
		"表一 14 与 15 的实填总数关系", outcome)
	setFieldOccurrence(&check, doc, group.first)
	return append(plan, check)
}

// plannedCountBlock 用途 使用指定数量块的实际单元格进行独立验算。
// 参数 doc 为原件，fallback 为无值格时的表首位置，block 为数量块，title 为栏名。
// 返回值 当前数量块的已核结论和实际位置，独立缺项可与已证实问题并存。
func plannedCountBlock(doc Document, fallback string, block filingCountBlock, title string) []AuditSubcheck {
	var outcome evaluation
	if note := inspectCountBlock(doc, &outcome, block); note != "" {
		outcome.Notes = append(outcome.Notes, note)
	}
	location := filingCellEvidence(doc, block.cells[0]).Location
	if location == "" {
		location = fallback
	}
	check := plannedFieldSubcheck(doc, "object_number", block.key, title+"分级数量验算", outcome)
	setFieldOccurrence(&check, doc, location)
	if len(outcome.Failed) == 0 || len(outcome.Manual) == 0 {
		return []AuditSubcheck{check}
	}
	pending := plannedFieldSubcheck(doc, "object_number", block.key+"_breakdown", title+"分级数量缺项",
		evaluation{Manual: outcome.Manual, Evidence: outcome.Evidence})
	setFieldOccurrence(&pending, doc, location)
	return []AuditSubcheck{check, pending}
}

// plannedObjectNumber 用途 按每个对象所在的数字格独立核验编号。
// 参数 doc 和 row 为原件及表二 02 的当前物理行。
// 返回值 编号规则回执及当前数字格的核验位置。
func plannedObjectNumber(doc Document, row []filingFormCell) AuditSubcheck {
	var outcome evaluation
	cells := row[1:]
	outcome.addEvidence(filingNumberEvidence(doc, cells)...)
	raw, _ := filingObjectCellValue(cells)
	inspectFilingNumber(&outcome, raw)
	check := plannedFieldSubcheck(doc, "object_number", filingObjectField, "表二 02 定级对象编号", outcome)
	target := filingCellEvidence(doc, row[0])
	if len(cells) > 0 {
		target = filingCellEvidence(doc, cells[0])
	}
	setFieldOccurrence(&check, doc, target.Location)
	return check
}

// setFieldOccurrence 用途 标记同份原件中的独立字段位置与覆盖缺口来源。
// 参数 check 为该字段的回执，doc、location 为原件和登记位置。
// 返回值 无。
func setFieldOccurrence(check *AuditSubcheck, doc Document, location string) {
	check.ScopeKey = fieldSubcheckScope(doc, location)
	check.target = doc.evidenceAt(location, "")
}

// recordRequiredFieldGaps 用途 把缺少独立核对回执的必审字段带入覆盖状态和人工复核。
// 参数 coverage 为当前批次的覆盖及字段台账。
// 返回值 无。字段级缺口按原件和位置记录。
func recordRequiredFieldGaps(coverage *Coverage) {
	for _, check := range coverage.Subchecks {
		if check.ScopeKey == "" || check.Status == "checked" ||
			check.Status == "issue_found" || check.Status == "not_applicable" {
			continue
		}
		target := check.target
		if slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
			return gap.SubcheckRuleID == check.RuleID && gap.SubcheckKey == check.Key &&
				gap.SubcheckScopeKey == check.ScopeKey && gap.AttachmentID == target.AttachmentID &&
				gap.ScopeID == target.ScopeID && gap.FileName == maskPersonalData(target.FileName)
		}) {
			continue
		}
		location := target.Location
		if location == "" {
			location = check.Title
		}
		reason := check.Title + "待人工核验"
		if check.Status == "execution_failed" && check.Message != "" {
			reason = check.Title + "：" + check.Message
		} else if strings.HasPrefix(check.Key, filingTableCountPrefix) || check.Key == reportConclusionNameField ||
			check.Key == filingUnitNameSpec.key || check.Key == filingBranchPrefix+"grading_09_status" ||
			strings.HasPrefix(check.Key, "filing_directory_") {
			reason = check.Message
		}
		coverage.recordGap(CoverageGap{Kind: GapKindFieldUnverified, AttachmentID: target.AttachmentID, FileName: target.FileName,
			ScopeID: target.ScopeID, Location: location, Reason: reason, SubcheckRuleID: check.RuleID,
			SubcheckKey: check.Key, SubcheckScopeKey: check.ScopeKey})
	}
}

// ApplyProvenFieldSubchecks 用途 将本地确证的字段结论和缺陷带入原有终审问题记录。
// 参数 checks 为待发布规则结果，plan 为同一材料快照的字段回执。
// 返回值 无。保留已有同源缺陷及其他审核结果。
func ApplyProvenFieldSubchecks(checks []Result, plan []AuditSubcheck) {
	reconcileR14FieldReceipts(checks, plan)
	reconcileFilingCurrentReportLevel(checks, plan)
	for _, item := range plan {
		if item.RuleID == "classification_date" || item.ScopeKey == "" || item.Status != "issue_found" {
			continue
		}
		index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == item.RuleID })
		if index >= 0 {
			applyProvenFieldSubcheck(&checks[index], item)
		}
	}
}

// applyProvenFieldSubcheck 用途 保留一项待发布的独立字段缺陷与原件依据。
// 参数 check 为所属终审规则，item 为字段级本地复算结果。
// 返回值 无。原有同字段同位置的已证实问题继续复用。
func applyProvenFieldSubcheck(check *Result, item AuditSubcheck) {
	finding := item.finding
	if finding.Kind == "" {
		finding.Kind = "defect"
	}
	if finding.Field == "" {
		finding.Field = item.Key
	}
	finding.Source, finding.Text, finding.Evidence = "local_rules", item.Message, item.Evidence
	if check.Status != "fail" {
		check.findings = preservePendingFieldIssues(*check)
		check.Status, check.Message = "fail", item.Message
	}
	if finding.Field == interconnectionConsistencyField {
		check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(prior reviewFinding) bool {
			return resolvedInterconnectionPending(prior, finding)
		})
	}
	index := slices.IndexFunc(check.findings, func(prior reviewFinding) bool {
		return sameProvenFieldIssue(prior, finding)
	})
	switch {
	case index < 0:
		check.findings = mergeReviewFindings(check.findings, []reviewFinding{finding})
	case check.findings[index].Kind != "defect" && check.findings[index].Kind != "cross_defect":
		check.findings[index] = finding
	}
	outcome := evaluation{Evidence: slices.Clone(check.Evidence)}
	outcome.addEvidence(item.Evidence...)
	check.Evidence = outcome.Evidence
	check.CrossMaterial = check.CrossMaterial || finding.Kind == "cross_defect"
}

// resolvedInterconnectionPending 用途 去掉被同一原件矛盾结清的模型待核项。
// 参数 prior 为原待核事项，confirmed 为后端复算的互联矛盾。
// 返回值 原待核项的每条依据都与已确认依据同处时为真。
func resolvedInterconnectionPending(prior, confirmed reviewFinding) bool {
	if prior.Field != confirmed.Field || (prior.Kind != "pending" && prior.Kind != "compare") ||
		len(prior.Evidence) == 0 {
		return false
	}
	return !slices.ContainsFunc(prior.Evidence, func(ref Evidence) bool {
		return ref.Location == "" || !slices.ContainsFunc(confirmed.Evidence, func(proof Evidence) bool {
			return typedIssueAnchor(ref) == typedIssueAnchor(proof)
		})
	})
}

// preservePendingFieldIssues 用途 在宣布某个独立缺陷前保存该规则原有的待核归属。
// 参数 check 为还未升级为失败的原规则结果。
// 返回值 原有已核与待核事项，文字形式的待核理由也保留。
func preservePendingFieldIssues(check Result) []reviewFinding {
	var findings []reviewFinding
	for _, finding := range check.findings {
		if finding.Kind == "checked" {
			findings = append(findings, finding)
		}
	}
	for _, issue := range issuesForCheck(check) {
		finding := reviewFinding{
			Kind: issue.Kind, Field: issue.Field, Code: issue.Code, Subject: issue.Subject,
			Place: issue.Place, Text: issue.Message, Source: issue.Source, Evidence: issue.Evidence,
		}
		if issue.TerminalFinding {
			finding.TerminalIdentity = issue.ID
		}
		findings = append(findings, finding)
	}
	return findings
}

// sameProvenFieldIssue 用途 只在字段和原件位置都相符时复用已有问题。
// 参数 prior、finding 为既有审查事项和新证实的字段缺陷。
// 返回值 两者能由同一处确切原件证明时为真。
func sameProvenFieldIssue(prior, finding reviewFinding) bool {
	return prior.Kind != "checked" &&
		(prior.Field == finding.Field || prior.Field == "" &&
			auditIssueTextKey(prior.Text) == auditIssueTextKey(finding.Text)) &&
		sameIssueEvidenceLocations(prior.Evidence, finding.Evidence)
}
