package filingaudit

import "slices"

// BenchmarkTypeStat 保存某一结论类型的标注召回和精确率。
type BenchmarkTypeStat struct {
	Expected, Matched, Actual, Correct int
	Recall, Precision                  float64
}

// BenchmarkReport 保存人工标注结论与本次结论的对照结果。
type BenchmarkReport struct {
	Expected, Actual, Matched, Correct, Detected int
	Recall, Precision, DetectionRecall           float64
	ByType                                       map[string]BenchmarkTypeStat
	Missing                                      []AuditConclusion
	FalsePositive                                []AuditConclusion
}

// EvaluateConclusionBenchmark 用途 用人工标注结论计算绝对召回率、精确率和漏报/误报明细。
// 参数 expected 为人工标注，actual 为本次统一结论。
// 返回值 总体与分类型指标，以及未召回和误报结论。
func EvaluateConclusionBenchmark(expected, actual []AuditConclusion) BenchmarkReport {
	used := make([]bool, len(actual))
	report := BenchmarkReport{Expected: len(expected), Actual: len(actual),
		ByType: make(map[string]BenchmarkTypeStat)}
	typeMatches := make([]int, len(expected))
	correctUsed := make([]bool, len(actual))
	for index, want := range expected {
		typeMatches[index] = bestMatch(actual, used, want, want.Conclusion)
		if typeMatches[index] >= 0 {
			used[typeMatches[index]] = true
			correctUsed[typeMatches[index]] = true
		}
	}
	for index, want := range expected {
		stat := report.ByType[want.Conclusion]
		stat.Expected++
		if typeMatches[index] >= 0 {
			report.Detected++
			report.Matched++
			stat.Matched++
		} else if any := bestMatch(actual, used, want, ""); any >= 0 {
			used[any] = true
			report.Detected++
		} else {
			report.Missing = append(report.Missing, want)
		}
		report.ByType[want.Conclusion] = stat
	}
	for index, got := range actual {
		stat := report.ByType[got.Conclusion]
		stat.Actual++
		if correctUsed[index] {
			stat.Correct++
			report.Correct++
		} else if !used[index] {
			report.FalsePositive = append(report.FalsePositive, got)
		}
		report.ByType[got.Conclusion] = stat
	}
	report.Recall = benchmarkRate(report.Matched, report.Expected)
	report.DetectionRecall = benchmarkRate(report.Detected, report.Expected)
	report.Precision = benchmarkRate(report.Correct, report.Actual)
	for kind, stat := range report.ByType {
		stat.Recall = benchmarkRate(stat.Matched, stat.Expected)
		stat.Precision = benchmarkRate(stat.Correct, stat.Actual)
		report.ByType[kind] = stat
	}
	return report
}

func benchmarkRate(part, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(part) / float64(total)
}

func bestMatch(actual []AuditConclusion, used []bool, want AuditConclusion, kind string) int {
	match, best := -1, 0
	for index, got := range actual {
		if used[index] || kind != "" && got.Conclusion != kind {
			continue
		}
		score := auditConclusionMatchScore(want, got)
		if score > best {
			best, match = score, index
		}
	}
	return match
}

// ReviewDecision 保存一条结论的人工复核决定。
type ReviewDecision struct {
	ConclusionID string `json:"conclusionId"`
	Decision     string `json:"decision"`
}

// ApplyConclusionReviews 用途 把人工复核叠加为有效结论：确认升级缺陷，不采纳/已核对从问题集中移除。
// 参数 actual 为系统原始结论，reviews 为最新人工复核。
// 返回值 不修改原始结论的有效结论副本。
func ApplyConclusionReviews(actual []AuditConclusion, reviews []ReviewDecision) []AuditConclusion {
	decisions := make(map[string]string, len(reviews))
	for _, review := range reviews {
		decisions[review.ConclusionID] = review.Decision
	}
	result := make([]AuditConclusion, 0, len(actual))
	for _, item := range actual {
		switch decisions[item.ID] {
		case "dismissed", "checked":
			continue
		case "confirmed":
			item.Conclusion = "defect"
			if !slices.Contains(item.Sources, "人工确认") {
				item.Sources = append(item.Sources, "人工确认")
			}
		}
		result = append(result, item)
	}
	return result
}
