package filingaudit

import "testing"

// TestTerminalCodeMergeSkipsModel 验证开启纯代码终审时不发起模型请求。
func TestTerminalCodeMergeSkipsModel(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.TerminalCodeMerge = true
	model := newDeepSeek(config, "fixture-key")
	docs := checkpointDocuments()
	files := []reviewedDocument{{doc: docs[0]}, {doc: docs[1]}}
	results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
	if err != nil {
		t.Fatalf("纯代码终审失败：%v", err)
	}
	if len(results) != len(catalog) {
		t.Fatalf("纯代码终审应返回全部规则，实际 %d", len(results))
	}
}
