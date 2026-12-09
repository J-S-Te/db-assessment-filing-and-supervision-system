package precheck

import (
	"testing"

	"grade-business/internal/filingaudit"
)

// TestWeakCarriedQualityEvidence 用途 验证泛化坐标或无证据的上次缺陷不再作为明确缺陷继承。
func TestWeakCarriedQualityEvidence(t *testing.T) {
	cases := []filingaudit.QualityFinding{
		{Message: "已定位原件候选位置，但模型未返回可核验的字段对应关系，请核对：第 29 段"},
		{Message: "无法确认引用位置或字段对应关系"},
		{Message: "明确问题", Evidence: nil},
	}
	for _, finding := range cases {
		if !weakCarriedQualityEvidence(finding) {
			t.Errorf("应判为弱证据：%+v", finding)
		}
	}
	if weakCarriedQualityEvidence(filingaudit.QualityFinding{Message: "明确冲突", Evidence: []filingaudit.Evidence{{AttachmentID: "doc", Location: "第 1 段", Quote: "原文"}}}) {
		t.Fatal("有具体证据的缺陷不应降级")
	}
}
