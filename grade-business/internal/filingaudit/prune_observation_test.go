package filingaudit

import (
	"fmt"
	"testing"
	"time"
)

// pruneCandidatesByRule 用途 把候选列表压缩成便于比较的 rule:status 序列。
func pruneCandidatesByRule(candidates []PruneCandidate) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.RuleID+":"+candidate.Result.Status)
	}
	return out
}

// TestObservePruneCandidatesMatchesIndependentFunctions 用途 验证单次求值的三组观测与三个独立函数逐项一致。
// 参数 t 为合成材料测试上下文。
// 返回值 无。
func TestObservePruneCandidatesMatchesIndependentFunctions(t *testing.T) {
	asOf := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	unit := Unit{Name: "合成测试单位", Code: "TEST-CREDIT-1", District: "测试区"}
	docs := []Document{
		auditFixture(form, "合成备案表.docx", "定级对象名称：合成系统", "单位名称：合成测试单位",
			"统一社会信用代码：TEST-CREDIT-1", "定级对象编号：26001", "定级时间：2026年12月1日", "填表日期：2026年12月1日"),
		auditFixture(report, "合成定级报告.docx", "定级对象名称：合成系统", "单位名称：合成测试单位",
			"统一社会信用代码：TEST-CREDIT-1", "定级对象编号：26001", "最终安全保护等级：第二级"),
	}
	observation := ObservePruneCandidates(docs, unit, asOf)
	wantDetermined := pruneCandidatesByRule(DeterminedCandidates(docs, unit, asOf))
	var wantStrict []string
	for _, candidate := range StrictPruneCandidates(docs, unit, asOf) {
		if candidate.RuleID == UnitInformationRuleID {
			wantStrict = append(wantStrict, candidate.RuleID+":"+candidate.Result.Status)
		}
	}
	wantCandidates := pruneCandidatesByRule(PruneCandidates(docs, unit, asOf))
	if got := pruneCandidatesByRule(observation.Determined); fmt.Sprint(got) != fmt.Sprint(wantDetermined) {
		t.Fatalf("已结清集合不一致：%v vs %v", got, wantDetermined)
	}
	if got := pruneCandidatesByRule(observation.Strict); fmt.Sprint(got) != fmt.Sprint(wantStrict) {
		t.Fatalf("严格候选不一致：%v vs %v", got, wantStrict)
	}
	if got := pruneCandidatesByRule(observation.Candidates); fmt.Sprint(got) != fmt.Sprint(wantCandidates) {
		t.Fatalf("可剪枝候选不一致：%v vs %v", got, wantCandidates)
	}
	for _, candidate := range observation.Candidates {
		if candidate.RuleID != UnitInformationRuleID {
			t.Fatalf("可剪枝候选只应包含当前允许本地结清的规则：%+v", candidate)
		}
	}
}

// BenchmarkPruneObservationSingleVsTriple 用途 对比一次 Evaluate 观测与三次独立求值的成本。
func BenchmarkPruneObservationSingleVsTriple(b *testing.B) {
	asOf := time.Now()
	unit := Unit{Name: "合成测试单位", Code: "TEST-CREDIT-1", District: "测试区"}
	docs := []Document{
		auditFixture(form, "合成备案表.docx", benchmarkLines(1200)...),
		auditFixture(report, "合成定级报告.docx", benchmarkLines(1200)...),
	}
	b.Run("triple", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = DeterminedCandidates(docs, unit, asOf)
			_ = StrictPruneCandidates(docs, unit, asOf)
			_ = PruneCandidates(docs, unit, asOf)
		}
	})
	b.Run("single", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = ObservePruneCandidates(docs, unit, asOf)
		}
	})
}
