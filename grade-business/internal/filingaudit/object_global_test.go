package filingaudit

import "testing"

// TestGlobalPublicSourceMarked 用途 验证公共单位信息字段标 GLOBAL，其他来源绑定对象。
func TestGlobalPublicSourceMarked(t *testing.T) {
	doc := auditFixture(form, "甲备案表.docx", "定级对象编号：26001", "单位名称：甲单位", "系统名称：甲系统")
	doc.objectID = "26001"
	sources, _ := prepareAISources(doc)
	global, object := false, false
	for _, source := range sources {
		switch source.Prompt.ObjectID {
		case "GLOBAL":
			global = true
		case "26001":
			object = true
		}
	}
	if !global || !object {
		t.Fatalf("公共字段应 GLOBAL、对象字段应 26001：global=%t object=%t", global, object)
	}
}

// TestFilterCitationsByObject 用途 验证回包引文按来源对象过滤，GLOBAL 证据保留，越对象即判违约。
func TestFilterCitationsByObject(t *testing.T) {
	index := map[string]preparedSource{
		"S1": {Prompt: promptSource{ID: "S1", ObjectID: "GLOBAL"}},
		"S2": {Prompt: promptSource{ID: "S2", ObjectID: "26001"}},
		"S3": {Prompt: promptSource{ID: "S3", ObjectID: "26002"}},
	}
	citations := []aiCitation{{SourceID: "S1", Quote: "单位名称：甲"}, {SourceID: "S2", Quote: "定级对象编号：26001"}, {SourceID: "S3", Quote: "定级对象编号：26002"}}
	kept, cross := filterCitationsByObject("26002", citations, index)
	if !cross || len(kept) != 2 || kept[0].SourceID != "S1" || kept[1].SourceID != "S3" {
		t.Fatalf("应保留 GLOBAL 与 26002、丢弃 26001 并标记违约：%+v cross=%t", kept, cross)
	}
	kept, cross = filterCitationsByObject("未知对象", citations, index)
	if cross || len(kept) != 3 {
		t.Fatalf("对象无法识别时不得过滤：%+v cross=%t", kept, cross)
	}
}

// TestGlobalPublicEvidenceKept 用途 验证问题卡不把公共单位信息按其他对象降级。
func TestGlobalPublicEvidenceKept(t *testing.T) {
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	issues := []Issue{{RuleID: "protection_level", Status: "confirmed", Kind: "cross_defect", Subject: "26002",
		Message: "乙对象等级待核", Evidence: []Evidence{{AttachmentID: formA.AttachmentID, Quote: "单位名称：甲单位"}}}}
	got := enforceObjectScopedIssues(issues, []Document{formA, reportB})
	if got[0].Kind != "cross_defect" || got[0].Status != "confirmed" {
		t.Fatalf("公共单位信息不应触发越对象降级：%+v", got[0])
	}
}
