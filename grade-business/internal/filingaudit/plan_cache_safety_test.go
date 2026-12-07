package filingaudit

import "testing"

// TestPlanAuditSubchecksDeterministicAndNonMutating 用途 验证规划复用缓存时不改动入参且结果确定。
// 参数 t 为合成双对象材料测试上下文。
// 返回值 无。
func TestPlanAuditSubchecksDeterministicAndNonMutating(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportA := goldenReport("26001", "甲业务系统", "第二级", "", false)
	formB := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	docs := []Document{formA, reportA, formB, reportB}
	first := PlanAuditSubchecks(docs, Unit{})
	for index := range docs {
		if docs[index].proof != nil {
			t.Fatalf("规划不得把共享缓存写回调用方材料：%d", index)
		}
	}
	second := PlanAuditSubchecks(docs, Unit{})
	firstKey, firstErr := fingerprint(first)
	secondKey, secondErr := fingerprint(second)
	if firstErr != nil || secondErr != nil || firstKey != secondKey {
		t.Fatalf("同一输入的计划必须稳定：%v %v %s %s", firstErr, secondErr, firstKey, secondKey)
	}
	if len(first) == 0 || len(second) != len(first) {
		t.Fatalf("规划结果不应为空或数量漂移：%d %d", len(first), len(second))
	}
}

// TestReportedLevelFieldsCloneIsolation 用途 验证字段视图缓存返回可修改副本，调用方改动不污染后续读取。
// 参数 t 为单份报告材料测试上下文。
// 返回值 无。
func TestReportedLevelFieldsCloneIsolation(t *testing.T) {
	doc := auditFixture(report, "甲业务系统定级报告.docx", "最终安全保护等级：第二级", "定级对象名称：甲业务系统")
	doc.proof = &proofSections{doc: doc}
	first := reportedLevelFields(doc)
	if len(first["level"]) == 0 {
		t.Fatalf("应读取到最终等级字段：%+v", first)
	}
	first["level"] = nil
	first["system"] = append(first["system"], value{text: "污染"})
	second := reportedLevelFields(doc)
	if len(second["level"]) == 0 {
		t.Fatal("调用方修改返回值后不得影响后续读取")
	}
	for _, item := range second["system"] {
		if item.text == "污染" {
			t.Fatal("调用方追加内容不得进入共享缓存")
		}
	}
}
