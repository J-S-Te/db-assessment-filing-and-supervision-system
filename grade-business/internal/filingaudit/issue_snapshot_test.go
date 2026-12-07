package filingaudit

import (
	"encoding/json"
	"testing"
)

// TestIssueSnapshotsSurviveReload 验证规则级问题快照序列化后仍能复算出同一批问题标识。
func TestIssueSnapshotsSurviveReload(t *testing.T) {
	checks := []Result{{
		RuleID: "seals", Status: "fail", Message: "原件明确记载存在未盖章材料。",
		findings: []reviewFinding{{
			Kind: "defect", Text: "原件明确记载存在未盖章材料。",
			Evidence: []Evidence{{AttachmentID: "att-1", FileName: "定级报告.docx",
				Location: "第 1 段", Quote: "盖章状态：未盖章"}},
		}},
	}}
	first := AuditIssues(checks, nil)
	if len(first) == 0 {
		t.Fatal("没有生成可持久化的问题")
	}
	AttachIssueSnapshots(checks, first)
	raw, err := json.Marshal(checks)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded []Result
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatal(err)
	}
	second := AuditIssues(reloaded, nil)
	if len(second) != len(first) {
		t.Fatalf("复算问题数 %d，期望 %d", len(second), len(first))
	}
	want := make(map[string]bool, len(first))
	for _, issue := range first {
		want[issue.ID] = true
	}
	for _, issue := range second {
		if !want[issue.ID] {
			t.Fatalf("复算出现未持久化的问题标识 %s", issue.ID)
		}
	}
	if snapshots := issuesForCheck(reloaded[0]); len(snapshots) != len(first) {
		t.Fatalf("快照未按规则返回：%d", len(snapshots))
	}
}
