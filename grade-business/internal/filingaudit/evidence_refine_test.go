package filingaudit

import (
	"strings"
	"testing"
)

func evidenceRefineDoc(id, name string, lines ...[2]string) Document {
	doc := Document{AttachmentID: id, FileName: name, Kind: report}
	for i, item := range lines {
		doc.Lines = append(doc.Lines, Line{Location: item[0], Text: item[1]})
		_ = i
	}
	return doc
}

func TestEvidenceTitleRollDownAndEmptySection(t *testing.T) {
	doc := evidenceRefineDoc("a", "报告.docx",
		[2]string{"第 1 段", "五、安全责任"},
		[2]string{"第 2 段", "（一）责任人"},
		[2]string{"第 3 段", "系统负责人：张三"},
		[2]string{"第 4 段", "六、其他"},
	)
	ref := Evidence{AttachmentID: "a", FileName: "报告.docx", Location: "第 1 段", Quote: "五、安全责任"}
	got := LocateEvidence([]Document{doc}, []Result{{RuleID: "responsible_person", Evidence: []Evidence{ref}}})[0].Evidence[0]
	if got.Location != "第 3 段" || !strings.Contains(got.Quote, "张三") {
		t.Fatalf("标题应下钻到正文：%+v", got)
	}
	empty := evidenceRefineDoc("b", "报告.docx",
		[2]string{"第 1 段", "五、安全责任"},
		[2]string{"第 2 段", "六、其他"},
	)
	emptyRef := Evidence{AttachmentID: "b", FileName: "报告.docx", Location: "第 1 段", Quote: "五、安全责任"}
	emptyGot := LocateEvidence([]Document{empty}, []Result{{RuleID: "responsible_person", Evidence: []Evidence{emptyRef}}})[0].Evidence[0]
	if emptyGot.Location != "第 1 段" || emptyGot.VerificationStatus != evidenceUnverifiable {
		t.Fatalf("空白章节不得越界：%+v", emptyGot)
	}
}

func TestEvidenceFallbackAcrossChapters(t *testing.T) {
	doc := evidenceRefineDoc("a", "报告.docx",
		[2]string{"第 1 段", "五、安全责任"},
		[2]string{"第 2 段", "本章说明安全责任。"},
		[2]string{"第 8 段", "系统负责人：李四"},
	)
	ref := Evidence{AttachmentID: "a", FileName: "报告.docx", Location: "第 2 段", Quote: "系统负责人：李四"}
	got := LocateEvidence([]Document{doc}, []Result{{RuleID: "responsible_person", Evidence: []Evidence{ref}}})[0].Evidence[0]
	if got.Location != "第 8 段" || got.VerificationStatus != evidenceVerified {
		t.Fatalf("跨章节高阈值兜底失败：%+v", got)
	}
}

func TestEvidenceDeduplicatePreservesBilateralDocuments(t *testing.T) {
	left := Evidence{AttachmentID: "a", FileName: "报告A.docx", Location: "第 9 段", Quote: "甲"}
	right := Evidence{AttachmentID: "b", FileName: "报告B.docx", Location: "第 9 段", Quote: "乙"}
	got := DeduplicateAndSortEvidence([]Evidence{left, left, right})
	if len(got) != 2 || got[0].AttachmentID != "a" || got[1].AttachmentID != "b" {
		t.Fatalf("同位置双边应保留、同文件重复应删除：%+v", got)
	}
}

func TestEvidenceConclusionIsolation(t *testing.T) {
	a := AuditConclusion{ID: "a", CheckKey: "check_a", Evidence: []Evidence{{AttachmentID: "a", FileName: "A.docx", Location: "第 1 段"}}}
	b := AuditConclusion{ID: "b", CheckKey: "check_b", Evidence: []Evidence{{AttachmentID: "b", FileName: "B.docx", Location: "第 2 段"}}}
	got := DeduplicateConclusionEvidence([]AuditConclusion{a, b})
	if len(got[0].Evidence) != 1 || len(got[1].Evidence) != 1 || got[0].Evidence[0].AttachmentID != "a" || got[1].Evidence[0].AttachmentID != "b" {
		t.Fatalf("不同子项证据串位：%+v", got)
	}
}
