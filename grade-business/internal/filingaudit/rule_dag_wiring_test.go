package filingaudit

import "testing"

// TestMathPrefilterBaseConflictPrunesAndCounts 用途 验证基础实体冲突会触发 DAG 剪枝并累计规则数。
func TestMathPrefilterBaseConflictPrunesAndCounts(t *testing.T) {
	doc := Document{AttachmentID: "obj-a", FileName: "甲.docx"}
	extra := []AuditSubcheck{{RuleID: "object_number", Key: "math_entity_object_number", Status: "issue_found",
		Message:  "表二缺少定级对象编号。",
		Evidence: []Evidence{{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Location: "表二 02", Quote: "260001"}}}}
	blocked := ruleDAGBlocked([]Document{doc}, nil, extra)
	if len(blocked) == 0 {
		t.Fatal("基础实体冲突应剪枝下游语义包")
	}
	results := MathPrefilterResults{Subchecks: extra, BlockedRules: blocked, PrunedRulesCount: len(blocked)}
	coverage := &Coverage{}
	AttachSkippedRuleExecutions(coverage, results.BlockedRules)
	if results.PrunedRulesCount == 0 || len(coverage.RuleExecutions) == 0 || coverage.RuleExecutions[0].Status != string(DAGStatusSkipped) {
		t.Fatalf("剪枝规则数或覆盖执行记录缺失：%+v / %+v", results, coverage.RuleExecutions)
	}
}

// TestRuleDAGBlockedIsObjectScoped 用途 验证某一对象的阻断规则不会剪枝另一对象的语义任务。
// 参数 t 为 DAG 接线测试上下文。
// 返回值 无。
func TestRuleDAGBlockedIsObjectScoped(t *testing.T) {
	a := Document{AttachmentID: "obj-a", FileName: "甲.docx"}
	b := Document{AttachmentID: "obj-b", FileName: "乙.docx"}
	plan := []AuditSubcheck{{RuleID: "object_number", Key: "object_number", Status: "issue_found",
		Message:  "表二缺少定级对象编号。",
		Evidence: []Evidence{{AttachmentID: a.AttachmentID, FileName: a.FileName, Location: "表二 02", Quote: "260001"}}}}
	blockedA := ruleDAGBlocked([]Document{a}, nil, plan)
	if blockedA["system_information"] == "" || blockedA["protection_level"] == "" {
		t.Fatalf("甲对象的 object_number 阻断应递归到下游：%+v", blockedA)
	}
	if blockedB := ruleDAGBlocked([]Document{b}, nil, plan); len(blockedB) != 0 {
		t.Fatalf("乙对象不得继承甲对象的阻断：%+v", blockedB)
	}
	coverage := &Coverage{}
	AttachSkippedRuleExecutions(coverage, blockedA)
	if coverage.RuleExecutions[0].Status != string(DAGStatusSkipped) {
		t.Fatalf("跳过规则应写入覆盖执行记录：%+v", coverage.RuleExecutions)
	}
}

// TestAuditMatrixKeepsOnlyObjectNumberBlocking 用途 验证名称/等级缺陷不再阻断后续语义包，材料编号仍保留阻断。
func TestAuditMatrixKeepsOnlyObjectNumberBlocking(t *testing.T) {
	specs, err := ruleDAGSpecifications()
	if err != nil {
		t.Fatal(err)
	}
	blocking := make(map[string]bool)
	for _, spec := range specs {
		blocking[spec.ID] = spec.Blocking
	}
	if !blocking["object_number"] || blocking["system_information"] || blocking["protection_level"] {
		t.Fatalf("DAG blocking 策略错误：%+v", blocking)
	}
}

// TestObjectNumberMismatchDoesNotSkipDownstream 用途 验证名称/编号写错只报缺陷，不阻断后续语义审核。
func TestObjectNumberMismatchDoesNotSkipDownstream(t *testing.T) {
	doc := Document{AttachmentID: "obj-a", FileName: "甲.docx"}
	mismatch := []AuditSubcheck{{RuleID: "object_number", Key: "object_number", Status: "issue_found",
		Message:  "表二编号与报告编号不一致。",
		Evidence: []Evidence{{AttachmentID: doc.AttachmentID, Location: "表二 02", Quote: "260001"}}}}
	if blocked := ruleDAGBlocked([]Document{doc}, nil, mismatch); len(blocked) != 0 {
		t.Fatalf("编号不一致不应阻断下游：%+v", blocked)
	}
	missing := []AuditSubcheck{{RuleID: "object_number", Key: "object_number", Status: "issue_found",
		Message:  "表二缺少定级对象编号。",
		Evidence: []Evidence{{AttachmentID: doc.AttachmentID, Location: "表二 02", Quote: ""}}}}
	if blocked := ruleDAGBlocked([]Document{doc}, nil, missing); len(blocked) == 0 {
		t.Fatal("材料缺编号时应保留阻断")
	}
}
