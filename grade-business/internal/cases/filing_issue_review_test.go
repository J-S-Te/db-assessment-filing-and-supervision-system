package cases

import (
	"testing"

	"grade-business/internal/filingaudit"
)

// TestCoverageIssueRequiresGroundedClosure 用途 验证未核验区域需要独立依据才能关闭。
// 参数 t 为覆盖问题处置的测试上下文。
// 返回值 无。
func TestCoverageIssueRequiresGroundedClosure(t *testing.T) {
	issue := filingaudit.Issue{Kind: "coverage"}
	if validIssueDecision(issue, "dismissed", "") || validIssueDecision(issue, "checked", " ") ||
		!validIssueDecision(issue, "checked", "已核对第 5 页盖章区域") {
		t.Fatal("覆盖问题只能用带原件核验说明的处置关闭")
	}
}
