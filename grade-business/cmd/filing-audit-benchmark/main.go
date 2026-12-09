package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"grade-business/internal/filingaudit"
)

func main() {
	expectedPath := flag.String("expected", "", "人工标注结论 JSON 文件")
	actualPath := flag.String("actual", "", "实际审核结论 JSON 文件")
	reviewsPath := flag.String("reviews", "", "可选的人工复核 JSON 文件")
	flag.Parse()
	if *expectedPath == "" || *actualPath == "" {
		fmt.Fprintln(os.Stderr, "用法: filing-audit-benchmark -expected labels.json -actual conclusions.json")
		os.Exit(2)
	}
	var expected, actual []filingaudit.AuditConclusion
	if err := read(*expectedPath, &expected); err != nil {
		fmt.Fprintln(os.Stderr, "读取标注失败:", err)
		os.Exit(1)
	}
	if err := read(*actualPath, &actual); err != nil {
		fmt.Fprintln(os.Stderr, "读取实际结论失败:", err)
		os.Exit(1)
	}
	if *reviewsPath != "" {
		var reviews []filingaudit.ReviewDecision
		if err := read(*reviewsPath, &reviews); err != nil {
			fmt.Fprintln(os.Stderr, "读取人工复核失败:", err)
			os.Exit(1)
		}
		actual = filingaudit.ApplyConclusionReviews(actual, reviews)
	}
	report := filingaudit.EvaluateConclusionBenchmark(expected, actual)
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		fmt.Fprintln(os.Stderr, "输出失败:", err)
		os.Exit(1)
	}
}

func read(path string, target any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
