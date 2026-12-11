package filingaudit

import (
	"slices"
	"testing"
)

// TestBuildAuditConclusionsMergesSameFact 用途 验证统一结论把同事实的规则问题、子项和质量意见合并。
func TestBuildAuditConclusionsMergesSameFact(t *testing.T) {
	ref := Evidence{AttachmentID: "form", FileName: "备案表.docx", Location: "第 77 段", Quote: "信用代码 123"}
	issue := Issue{ID: "issue-1", RuleID: "unit_information", Status: "confirmed", Source: "deepseek",
		Message: "统一社会信用代码与名录不一致。", Evidence: []Evidence{ref}}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "unit_information", Key: "unit_code", Title: "信用代码",
		Status: "issue_found", Message: "统一社会信用代码与名录不一致。", Evidence: []Evidence{ref}}},
		Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{{Category: "business_description",
			Severity: "advisory", Message: "统一社会信用代码与名录不一致。", CarriedOver: true, Evidence: []Evidence{ref}}}}}
	got := BuildAuditConclusions(coverage, []Issue{issue})
	if len(got) != 1 || got[0].Domain != "unit" || got[0].Conclusion != "defect" || !got[0].Quality {
		t.Fatalf("同事实应合并为一个单位信息缺陷：%+v", got)
	}
	if !got[0].CarriedOver {
		t.Fatalf("历史审核发现应保留 carriedOver：%+v", got[0])
	}
	if len(got[0].Sources) != 4 || got[0].Sources[0] != "AI" || got[0].Sources[1] != "子项回执" ||
		got[0].Sources[2] != "语义质量" || got[0].Sources[3] != "历史审核" {
		t.Fatalf("来源应保留 AI、子项回执、语义质量和历史来源：%+v", got[0].Sources)
	}
}

// TestBuildAuditConclusionsMarksPassConflict 用途 验证规则通过回执与同证据问题同时存在时标为结论冲突。
func TestBuildAuditConclusionsMarksPassConflict(t *testing.T) {
	ref := Evidence{AttachmentID: "report", FileName: "报告.docx", Location: "第 9 段", Quote: "部署模式为政务云"}
	issue := Issue{ID: "issue-conflict", RuleID: "assets", Status: "pending", Source: "deepseek",
		Message: "部署模式与报告不一致。", Evidence: []Evidence{ref}, CheckKey: "cloud_deployment", OccurrenceKey: "scope-1"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "assets", Key: "cloud_deployment", Title: "云部署模式",
		Status: "checked", Message: "已核对云部署模式", Evidence: []Evidence{ref}, ScopeKey: "scope-1"}}}
	got := BuildAuditConclusions(coverage, []Issue{issue})
	if len(got) != 1 || got[0].Conclusion != "conflict" || got[0].Conflict == "" ||
		!slices.Contains(got[0].Sources, "通过回执") {
		t.Fatalf("同证据通过与问题应标为冲突：%+v", got)
	}
}

// TestCompareAuditConclusionsClassifiesChanges 用途 验证统一结论跨批次新增、变化、仍存在和已修复。
func TestCompareAuditConclusionsClassifiesChanges(t *testing.T) {
	ref := Evidence{AttachmentID: "form", FileName: "备案表.docx", Location: "第 1 段", Quote: "原文"}
	previous := []AuditConclusion{
		{Domain: "unit", Reason: "仍然存在", Evidence: []Evidence{ref}, Conclusion: "pending"},
		{Domain: "unit", Reason: "发生变化", Evidence: []Evidence{{AttachmentID: "form", Location: "第 2 段", Quote: "旧"}}, Conclusion: "pending"},
		{Domain: "unit", Reason: "已经修复", Evidence: []Evidence{{AttachmentID: "form", Location: "第 3 段", Quote: "修复"}}, Conclusion: "defect"},
	}
	current := []AuditConclusion{
		{Domain: "unit", Reason: "仍然存在", Evidence: []Evidence{ref}, Conclusion: "pending"},
		{Domain: "unit", Reason: "发生变化", Evidence: []Evidence{{AttachmentID: "form", Location: "第 2 段", Quote: "旧"}}, Conclusion: "defect"},
		{Domain: "business", Reason: "新增事项", Evidence: []Evidence{{AttachmentID: "form", Location: "第 4 段", Quote: "新"}}, Conclusion: "pending"},
	}
	got, fixed, diff := CompareAuditConclusions(current, previous)
	if len(got) != 3 || len(fixed) != 1 || diff.New != 1 || diff.Changed != 1 || diff.Existing != 1 || diff.Fixed != 1 {
		t.Fatalf("结论变化统计不符：got=%+v fixed=%+v diff=%+v", got, fixed, diff)
	}
	if got[0].Change != "existing" || got[1].Change != "changed" || got[2].Change != "new" || fixed[0].Change != "fixed" {
		t.Fatalf("结论变化标记不符：%+v", got)
	}
}

// TestCompareAuditConclusionsRecall 用途 验证历史缺陷召回率按上一批次缺陷中被本次保留的比例计算。
func TestCompareAuditConclusionsRecall(t *testing.T) {
	a := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "A"}
	b := Evidence{AttachmentID: "form", Location: "第 2 段", Quote: "B"}
	previous := []AuditConclusion{
		{Domain: "unit", Reason: "问题 A", Evidence: []Evidence{a}, Conclusion: "defect"},
		{Domain: "unit", Reason: "问题 B", Evidence: []Evidence{b}, Conclusion: "defect"},
	}
	current := []AuditConclusion{{Domain: "unit", Reason: "问题 A", Evidence: []Evidence{a}, Conclusion: "defect"}}
	_, _, diff := CompareAuditConclusions(current, previous)
	if diff.RecallExpected != 2 || diff.RecallMatched != 1 || diff.RecallRate != 0.5 || diff.Fixed != 1 {
		t.Fatalf("召回率统计不符：%+v", diff)
	}
	if diff.PreviousTotal != 2 || diff.CurrentTotal != 1 || diff.Matched != 1 || diff.ConsistencyRate != 0.5 ||
		diff.Recalls["all"].Expected != 2 || diff.Recalls["all"].Matched != 1 || diff.Recalls["all"].Rate != 0.5 ||
		diff.PreviousCounts["defect"] != 2 || diff.CurrentCounts["defect"] != 1 {
		t.Fatalf("全量对照统计不符：%+v", diff)
	}
}

// TestBuildAuditConclusionsDoesNotConflictAcrossCheckpoints 用途 验证同规则但不同检查点不判冲突。
func TestBuildAuditConclusionsDoesNotConflictAcrossCheckpoints(t *testing.T) {
	ref := Evidence{AttachmentID: "form", FileName: "备案表.docx", Location: "第 157 段", Quote: "☑99其他"}
	issue := Issue{ID: "issue-industry-remark", RuleID: "unit_information", Status: "confirmed", Source: "local_rules",
		Message: "行业类别其他说明未填写", Evidence: []Evidence{ref}, CheckKey: "filing_industry_other_remark"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "unit_information", Key: "filing_industry", Title: "行业类别",
		Status: "checked", Message: "已核对完整选项，实际勾选1项", Evidence: []Evidence{ref}}}}
	got := BuildAuditConclusions(coverage, []Issue{issue})
	if len(got) != 1 || got[0].Conclusion != "defect" || got[0].Conflict != "" {
		t.Fatalf("不同检查点不应判冲突：%+v", got)
	}
}

// TestBuildAuditConclusionsDoesNotConflictAcrossScopes 用途 验证同检查点但不同表页不判冲突。
func TestBuildAuditConclusionsDoesNotConflictAcrossScopes(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 495 段", Quote: "☑3涉及一般个人信息"}
	issue := Issue{ID: "issue-personal", RuleID: "carried_data", Status: "confirmed", Source: "local_rules",
		Message: "个人信息万条栏空白", Evidence: []Evidence{ref}, CheckKey: "personal_count", OccurrenceKey: "scope-2"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "carried_data", Key: "personal_count", Status: "checked",
		Message: "万条栏已填写", Evidence: []Evidence{ref}, ScopeKey: "scope-1"}}}
	got := BuildAuditConclusions(coverage, []Issue{issue})
	if len(got) != 1 || got[0].Conclusion != "defect" || got[0].Conflict != "" {
		t.Fatalf("不同表页不应判冲突：%+v", got)
	}
}

// TestAuditConclusionBlocker 用途 验证待核原因分为材料、证据、人工和执行四类。
func TestAuditConclusionBlocker(t *testing.T) {
	cases := map[string]string{
		"暂未确认同一定级对象的双边材料": "object",
		"请核对原件中本项的实填内容":   "manual",
		"目前无法确认引用位置或坐标":   "evidence",
		"模型执行超时，未完成":      "execution",
	}
	for reason, want := range cases {
		if got := auditConclusionBlocker(reason); got != want {
			t.Errorf("%q 应归为 %s，实际 %s", reason, want, got)
		}
	}
}

// TestCompareAuditConclusionsMatchesCheckpointWhenWordingMoves 用途 验证同检查点同范围下文字或位置变化仍算保留而不是修复。
func TestCompareAuditConclusionsMatchesCheckpointWhenWordingMoves(t *testing.T) {
	previous := []AuditConclusion{{Domain: "unit", CheckKey: "unit_code", ScopeKey: "table-1", Reason: "旧表述",
		Evidence: []Evidence{{AttachmentID: "form", Location: "第 1 段", Quote: "旧原文"}}, Conclusion: "pending"}}
	current := []AuditConclusion{{Domain: "unit", CheckKey: "unit_code", ScopeKey: "table-1", Reason: "新表述",
		Evidence: []Evidence{{AttachmentID: "form", Location: "第 2 段", Quote: "新原文"}}, Conclusion: "pending"}}
	got, fixed, diff := CompareAuditConclusions(current, previous)
	if len(fixed) != 0 || diff.Changed != 1 || got[0].Change != "changed" {
		t.Fatalf("同检查点同范围应算保留并标记变化：got=%+v fixed=%+v diff=%+v", got, fixed, diff)
	}
}

// TestCompareAuditConclusionsMatchesQualityByLocation 用途 验证质量意见改写但位置不变时仍算保留。
func TestCompareAuditConclusionsMatchesQualityByLocation(t *testing.T) {
	previous := []AuditConclusion{{Domain: "other", Title: "文字质量", Quality: true, Conclusion: "attention",
		Reason: "“系统”重复。", Evidence: []Evidence{{AttachmentID: "doc", Location: "第 95 段", Quote: "系统系统"}}}}
	current := []AuditConclusion{{Domain: "other", Title: "文字质量", Quality: true, Conclusion: "attention",
		Reason: "“系统”连续重复，应删除一处。", Evidence: []Evidence{{AttachmentID: "doc", Location: "第 95 段", Quote: "系统系统系统"}}}}
	got, fixed, diff := CompareAuditConclusions(current, previous)
	if len(fixed) != 0 || diff.Matched != 1 || got[0].Change != "changed" {
		t.Fatalf("同位置质量意见应保留：got=%+v fixed=%+v diff=%+v", got, fixed, diff)
	}
}

// TestBuildAuditConclusionsConsolidatesObjectBlockers 用途 验证上游对象名称冲突时下游待核收敛为一个父问题。
func TestBuildAuditConclusionsConsolidatesObjectBlockers(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "名称"}
	issues := []Issue{
		{ID: "name", RuleID: "system_information", Status: "confirmed", Source: "local_rules",
			Message: "对象未确认：材料未配对", Evidence: []Evidence{ref}, CheckKey: "report_system_name_consistency"},
		{ID: "obj", RuleID: "system_information", Status: "pending", Source: "coverage",
			Message: "待核实该字段的同对象双边原件及坐标", Evidence: []Evidence{ref}, CheckKey: "core_object_name"},
		{ID: "tech", RuleID: "assets", Status: "pending", Source: "coverage",
			Message: "暂未确认同一定级对象的双边材料", Evidence: []Evidence{ref}, CheckKey: "form_report_technology_usage"},
	}
	got := BuildAuditConclusions(&Coverage{Subchecks: []AuditSubcheck{}}, issues)
	var parent *AuditConclusion
	for index := range got {
		if got[index].ID == "object-blocked:parent" {
			parent = &got[index]
		}
	}
	if len(got) != 2 || parent == nil || parent.RelatedCount != 1 || len(parent.BlockedChecks) != 1 {
		t.Fatalf("对象阻断应收敛为一个父问题：%+v", got)
	}
}

// TestDeduplicateConclusionsByCheckKey 用途 验证同一检查点在不同审核域重复出现时只保留一条。
func TestDeduplicateConclusionsByCheckKey(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "同一原文"}
	items := []AuditConclusion{
		{ID: "a", Domain: "system", Title: "单位信息", Conclusion: "pending", CheckKey: "report_data_classification", Evidence: []Evidence{ref}},
		{ID: "b", Domain: "carried_data", Title: "承载数据准确性", Conclusion: "pending", CheckKey: "report_data_classification", Evidence: []Evidence{ref}},
	}
	got := deduplicateConclusionsByCheckKey(items)
	if len(got) != 1 {
		t.Fatalf("同检查点同证据应去重：%+v", got)
	}
}

// TestBuildAuditConclusionsKeepsMatrixOutOfObjectParent 用途 验证表三矩阵检查不被对象父问题吞并。
func TestBuildAuditConclusionsKeepsMatrixOutOfObjectParent(t *testing.T) {
	ref := Evidence{AttachmentID: "form", Location: "第 1 段", Quote: "名称"}
	issues := []Issue{
		{ID: "name", RuleID: "system_information", Status: "confirmed", Source: "local_rules",
			Message: "对象未确认：材料未配对", Evidence: []Evidence{ref}, CheckKey: "report_system_name_consistency"},
		{ID: "matrix", RuleID: "protection_level", Status: "pending", Source: "coverage",
			Message: "对象归属待核，需核对矩阵", Evidence: []Evidence{ref}, CheckKey: "compare_business_matrix_selection"},
		{ID: "core", RuleID: "system_information", Status: "pending", Source: "coverage",
			Message: "待核实同对象双边原件", Evidence: []Evidence{ref}, CheckKey: "core_object_name"},
		{ID: "tech", RuleID: "assets", Status: "pending", Source: "coverage",
			Message: "暂未确认同一定级对象的双边材料", Evidence: []Evidence{ref}, CheckKey: "form_report_technology_usage"},
	}
	got := BuildAuditConclusions(&Coverage{}, issues)
	parentFound, matrixFound := false, false
	for _, item := range got {
		if item.ID == "object-blocked:parent" {
			parentFound = true
			if item.RelatedCount != 1 {
				t.Fatalf("父问题只应包含 core_object_name：%+v", item)
			}
		}
		if item.CheckKey == "compare_business_matrix_selection" {
			matrixFound = true
		}
	}
	if !parentFound || !matrixFound {
		t.Fatalf("矩阵检查不应并入对象父问题：%+v", got)
	}
}
