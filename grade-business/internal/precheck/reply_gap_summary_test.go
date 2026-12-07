package precheck

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestReplyReportsGapSummary 验证响应层把带缺口完成和缺口类别一起输出。
func TestReplyReportsGapSummary(t *testing.T) {
	job := cleanPrecheckJob()
	job.Coverage.Status = "partial"
	job.Coverage.Gaps = []filingaudit.CoverageGap{
		{Kind: filingaudit.GapKindBudgetSkipped, Reason: "已达到整案模型预算"},
		{Kind: filingaudit.GapKindVisualUnverified, Reason: "该处批准的图像区域缺少可复核的结论"},
	}
	recorder := httptest.NewRecorder()
	reply(recorder, 200, job, nil)
	var body struct {
		CompletedWithGaps bool     `json:"completedWithGaps"`
		GapCodes          []string `json:"gapCodes"`
		Integrity         []struct {
			Code string `json:"code"`
		} `json:"integrityProblems"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if !body.CompletedWithGaps {
		t.Fatal("存在缺口时应标记 completedWithGaps")
	}
	want := []string{string(filingaudit.GapKindBudgetSkipped), string(filingaudit.GapKindVisualUnverified)}
	if len(body.GapCodes) != len(want) || body.GapCodes[0] != want[0] || body.GapCodes[1] != want[1] {
		t.Fatalf("gapCodes = %v，期望 %v", body.GapCodes, want)
	}
}
