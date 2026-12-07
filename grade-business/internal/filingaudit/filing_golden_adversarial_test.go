package filingaudit

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// goldenForm 用途 构造含对象编号、最终等级和表一 14 分项数量的合成备案表。
// 参数 number、name、level 为对象编号、名称和最终等级，counts 为第二至第五级数量。
// 返回值 带物理表行结构的备案表原件。
func goldenForm(number, name, level string, counts [4]string) Document {
	lines := []string{
		"定级对象编号：" + number,
		"定级对象名称：" + name,
		"定级对象安全保护等级：" + level,
		"14 本次备案的定级对象数量", "1个",
		"第二级定级对象数", counts[0], "第三级定级对象数", counts[1],
		"第四级定级对象数", counts[2], "第五级定级对象数", counts[3],
	}
	doc := Document{Kind: form, AttachmentID: "form-" + number, FileName: name + "备案表.docx",
		Lines: wordLines(lines)}
	start := slices.IndexFunc(doc.Lines, func(line Line) bool {
		return strings.Contains(line.Text, "14 本次备案的定级对象数量")
	})
	if start < 0 {
		panic("合成备案表缺少表一 14")
	}
	doc.Lines[start].FormRow = fixtureFormRow(doc, 1, start, start+1, start+2, start+3, start+4,
		start+5, start+6, start+7, start+8, start+9)
	return doc
}

// goldenReport 用途 构造 R14 结论表位于跨页续表的合成定级报告。
// 参数 number、name、final 为对象编号、名称和 R14 最终等级，suggested 为非空时加入正文建议等级干扰项，
// matrixDefect 为真时加入独立的侵害程度矩阵错标。
// 返回值 带物理表头、续表和可复核矩阵的定级报告原件。
func goldenReport(number, name, final, suggested string, matrixDefect bool) Document {
	lines := []string{"定级对象编号：" + number}
	if suggested != "" {
		lines = append(lines, "建议安全保护等级："+suggested)
	}
	defectStart := len(lines)
	if matrixDefect {
		lines = append(lines,
			"系统服务受到破坏时所侵害的客体", "公民、法人和其他组织的合法权益",
			"系统服务受到破坏时的侵害程度", "会对公民、法人和其他组织的合法权益造成严重损害",
			"系统服务安全保护等级为第二级", "第二级", "第一级")
	}
	lines = append(lines, "R14 最终安全保护等级",
		"定级对象名称", "业务信息安全保护等级", "系统服务安全保护等级", "安全保护等级",
		name, "第二级", "第二级", final)
	doc := Document{Kind: report, AttachmentID: "report-" + number, FileName: name + "定级报告.docx",
		Lines: wordLines(lines)}
	if matrixDefect {
		doc.Lines[defectStart+5].Matrix = &matrixCell{Table: 2, X: 2, Y: 1, ActualText: "第二级", DirectFill: "A6A6A6"}
		doc.Lines[defectStart+6].Matrix = &matrixCell{Table: 2, X: 1, Y: 1, ActualText: "第一级", DirectFill: "00FF00"}
	}
	header := len(lines) - 8
	for column := 0; column < 4; column++ {
		// 第一页表头与第二页续表值格属于同一物理表，保留列序以证明跨页表头未丢失。
		doc.Lines[header+column].Structure = &wordLocation{
			Table: 1, Row: 1, Column: column + 1, Section: "第1页 安全保护等级的确定"}
		doc.Lines[header+4+column].Structure = &wordLocation{
			Table: 1, Row: 2, Column: column + 1, Section: "第2页 安全保护等级的确定"}
	}
	// 对象名称跨页合并单元格只标续行，最终等级值格必须保持可读实填。
	doc.Lines[header+4].Structure.VerticalMerge = "continue"
	return doc
}

// TestGoldenTwoObjectsR14ConflictAndSuggestedLevel 用途 验证甲乙双对象的 R14 对账、建议等级干扰与独立缺陷保留。
// 参数 t 为合成合订材料测试上下文。
// 返回值 无。
func TestGoldenTwoObjectsR14ConflictAndSuggestedLevel(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportA := goldenReport("26001", "甲业务系统", "第二级", "", false)
	formB := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	docs := []Document{formA, reportA, formB, reportB}

	// 建议等级不得进入 R14 最终等级读取，且必须引用第二页续表值格。
	if level, ref := filingCurrentReportGrade(reportB); level != "2" ||
		ref.Location != reportB.Lines[len(reportB.Lines)-1].Location {
		t.Fatalf("应只读取 R14 续表最终等级，实际 %q 出处 %+v", level, ref)
	}
	if levels := readReportProtection(reportB).grades["level"]; len(levels) != 1 || levels[0].text != "2" {
		t.Fatalf("正文建议等级不得成为最终等级：%+v", levels)
	}

	plan := PlanAuditSubchecks(docs, Unit{})
	var finals []AuditSubcheck
	for _, item := range plan {
		if item.Key == finalProtectionComparisonField {
			finals = append(finals, item)
		}
	}
	if len(finals) != 2 {
		t.Fatalf("两个对象应各有一条最终等级回执，实际 %d：%+v", len(finals), finals)
	}
	var matched, conflict *AuditSubcheck
	for index := range finals {
		item := &finals[index]
		for _, ref := range item.Evidence {
			if ref.materialKey() == formA.materialKey() {
				matched = item
			}
			if ref.materialKey() == formB.materialKey() {
				conflict = item
			}
		}
	}
	if matched == nil || conflict == nil || matched == conflict {
		t.Fatalf("两个对象必须分别配对，不得串用：%+v", finals)
	}
	if matched.Status != "checked" || matched.RuleID != "protection_level" {
		t.Fatalf("甲对象备案表与 R14 一致应结清，实际 %+v", *matched)
	}
	if conflict.Status != "issue_found" || conflict.finding.Kind != "cross_defect" ||
		conflict.finding.Code != "R14" || conflict.RuleID != "protection_level" {
		t.Fatalf("乙对象等级冲突应作为 R14 跨材料缺陷，实际 %+v", *conflict)
	}
	if !strings.Contains(conflict.Message, "第三级") || !strings.Contains(conflict.Message, "第二级") {
		t.Fatalf("冲突说明应同时写明双方实填等级：%s", conflict.Message)
	}
	for _, ref := range conflict.Evidence {
		if ref.materialKey() != formB.materialKey() && ref.materialKey() != reportB.materialKey() {
			t.Fatalf("乙对象回执不得引用其他对象证据：%+v", conflict.Evidence)
		}
		if strings.Contains(ref.Quote, "建议") || strings.Contains(ref.Quote, "第四级") {
			t.Fatalf("建议等级不得进入证据：%+v", conflict.Evidence)
		}
	}
	// 乙对象冲突必须引用第二页续表值格，而不是正文建议等级。
	var reportSide Evidence
	for _, ref := range conflict.Evidence {
		if ref.materialKey() == reportB.materialKey() {
			reportSide = ref
		}
	}
	if reportSide.Location != reportB.Lines[len(reportB.Lines)-1].Location || reportSide.Quote != "第二级" {
		t.Fatalf("应引用 R14 续表最终等级值格，实际 %+v", reportSide)
	}

	// 同一材料快照的重复规划必须稳定；甲对象单独审核时已结清回执不得改动或重复取证。
	repeated := PlanAuditSubchecks(docs, Unit{})
	firstKey, firstErr := fingerprint(finalsFromPlan(plan))
	secondKey, secondErr := fingerprint(finalsFromPlan(repeated))
	if firstErr != nil || secondErr != nil || firstKey != secondKey {
		t.Fatalf("同一材料快照的计划与回执必须稳定：%v %v %s %s", firstErr, secondErr, firstKey, secondKey)
	}
	planA := PlanAuditSubchecks([]Document{formA, reportA}, Unit{})
	kept := []Result{{RuleID: "protection_level", Status: "pass", Message: "等级论证已核对",
		Evidence: slices.Clone(matched.Evidence)}}
	ApplyProvenFieldSubchecks(kept, planA)
	evidenceCount, findingCount := len(kept[0].Evidence), len(kept[0].findings)
	ApplyProvenFieldSubchecks(kept, planA)
	if kept[0].Status != "pass" || len(kept[0].findings) != findingCount || len(kept[0].Evidence) != evidenceCount {
		t.Fatalf("甲对象已结清回执不得重复改动：%+v", kept[0])
	}
	// 合订材料的同一规则回执必须幂等：重复应用不得复制乙对象缺陷。
	combined := []Result{{RuleID: "protection_level", Status: "pass"}}
	ApplyProvenFieldSubchecks(combined, plan)
	combinedFindings, combinedEvidence := len(combined[0].findings), len(combined[0].Evidence)
	ApplyProvenFieldSubchecks(combined, plan)
	if len(combined[0].findings) != combinedFindings || len(combined[0].Evidence) != combinedEvidence {
		t.Fatalf("重复应用同一回执不得复制问题或证据：%+v", combined[0])
	}

	// 乙对象另有独立侵害程度论证缺陷：与 R14 冲突必须分别保留。
	var matrixOutcome evaluation
	checkReportProtection(&matrixOutcome, reportB)
	var matrixFailure string
	for _, message := range matrixOutcome.Failed {
		if strings.Contains(message, "表二") && strings.Contains(message, "X=1，Y=1") {
			matrixFailure = message
			break
		}
	}
	if matrixFailure == "" || len(matrixOutcome.Evidence) == 0 {
		t.Fatalf("合成矩阵错标应形成独立缺陷，实际 %+v", matrixOutcome)
	}
	checks := []Result{{RuleID: "protection_level", Status: "pass", Message: "等级论证已核对"}}
	ApplyProvenFieldSubchecks(checks, plan)
	if checks[0].Status != "fail" || !slices.ContainsFunc(checks[0].findings, func(finding reviewFinding) bool {
		return finding.Kind == "cross_defect" && finding.Field == finalProtectionComparisonField
	}) {
		t.Fatalf("乙对象 R14 冲突应进入正式规则，实际 %+v", checks[0])
	}
	checks[0].findings = mergeReviewFindings(checks[0].findings, []reviewFinding{{
		Kind: "defect", Field: "matrix_cell", Source: "local_rules",
		Text: matrixFailure, Evidence: slices.Clone(matrixOutcome.Evidence)}})
	checks[0].Evidence = appendUniqueTopologyEvidence(checks[0].Evidence, matrixOutcome.Evidence...)
	issues := PublishTerminalAuditIssues(checks, &Coverage{Status: "complete"}, docs)
	var r14, matrix bool
	seen := make(map[string]bool, len(issues))
	for _, issue := range issues {
		if seen[issue.ID] {
			t.Fatalf("问题标识不得重复：%s", issue.ID)
		}
		seen[issue.ID] = true
		if issue.RuleID == "protection_level" && strings.Contains(issue.Message, "不一致") && len(issue.Evidence) >= 2 {
			r14 = true
		}
		if issue.RuleID == "protection_level" && strings.Contains(issue.Message, matrixFailure) && len(issue.Evidence) != 0 {
			matrix = true
		}
	}
	if !r14 || !matrix {
		t.Fatalf("R14 冲突与矩阵缺陷不得互相覆盖：r14=%t matrix=%t %+v", r14, matrix, issues)
	}
}

// finalsFromPlan 用途 从审核计划中取出与最终等级比较相关的子项。
// 参数 plan 为调用模型前登记的审核计划。
// 返回值 最终等级相关的回执。
func finalsFromPlan(plan []AuditSubcheck) []AuditSubcheck {
	var selected []AuditSubcheck
	for _, item := range plan {
		if item.Key == finalProtectionComparisonField || item.Key == filingCurrentReportLevelField {
			selected = append(selected, item)
		}
	}
	return selected
}

// TestGoldenTruncatedResponseRetriesWithoutDuplicatingEvidence 用途 验证输出截断后重试仍形成完整回执且不重复证据。
// 参数 t 为回环截断模型测试上下文。
// 返回值 无。
func TestGoldenTruncatedResponseRetriesWithoutDuplicatingEvidence(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		if calls.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"{\"items\":["}}]}`)
			return
		}
		group := benchmarkGroupRequest(raw)
		writeScopedFixture(w, group.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	doc := auditFixture(report, "乙业务系统定级报告.docx", benchmarkLines(200)...)
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	result, err := model.reviewDocumentGroups(ctx, doc, Unit{}, "golden-truncated", store, BatchResult{}, nil)
	if err != nil || !reusableRuleChecks(result.Checks, documentRules(report)) {
		t.Fatalf("截断重试后应形成完整规则回执，错误 %v，规则 %d", err, len(result.Checks))
	}
	if calls.Load() < 2 {
		t.Fatalf("截断应触发至少一次重试，实际请求 %d", calls.Load())
	}
	seen := make(map[Evidence]bool, len(result.Checks))
	for _, check := range result.Checks {
		if check.Message == invalidEvidenceMessage {
			t.Fatalf("不得保留无效证据结论：%+v", check)
		}
		for _, ref := range check.Evidence {
			if seen[ref] {
				t.Fatalf("重试不得重复同一证据：%+v", ref)
			}
			seen[ref] = true
		}
	}
}

// TestGoldenLateResponseCannotOverwriteConfirmedConflict 用途 验证迟到的通过/待核回包不能覆盖已确证缺陷。
// 参数 t 为合并顺序测试上下文。
// 返回值 无。
func TestGoldenLateResponseCannotOverwriteConfirmedConflict(t *testing.T) {
	formRef := Evidence{AttachmentID: "form-26002", FileName: "乙备案表.docx", Location: "第 3 段",
		Quote: "定级对象安全保护等级：第三级"}
	reportRef := Evidence{AttachmentID: "report-26002", FileName: "乙定级报告.docx", Location: "第 18 段",
		Quote: "第二级"}
	confirmed := Result{RuleID: "protection_level", Status: "fail", CrossMaterial: true,
		Message:  "备案表第三级与报告 R14 第二级不一致，两处不一致",
		Evidence: []Evidence{formRef, reportRef},
		findings: []reviewFinding{{Kind: "cross_defect", Field: finalProtectionComparisonField,
			Code: "R14", Text: "备案表第三级与报告 R14 第二级不一致",
			Evidence: []Evidence{formRef, reportRef}}}}
	latePass := Result{RuleID: "protection_level", Status: "pass", Message: "迟到回包认定一致",
		Evidence: []Evidence{formRef}}
	for name, merge := range map[string]func(map[string]Result, []Result){
		"首次合并": putRuleResults,
		"纠正合并": putCorrectedRuleResults,
	} {
		t.Run(name, func(t *testing.T) {
			items := map[string]Result{"protection_level": confirmed}
			merge(items, []Result{latePass})
			got := items["protection_level"]
			if got.Status != "fail" || !got.CrossMaterial ||
				!slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
					return finding.Kind == "cross_defect" && finding.Code == "R14"
				}) || !slices.Contains(got.Evidence, reportRef) {
				t.Fatalf("迟到回包不得覆盖已确证缺陷：%+v", got)
			}
		})
	}
}
