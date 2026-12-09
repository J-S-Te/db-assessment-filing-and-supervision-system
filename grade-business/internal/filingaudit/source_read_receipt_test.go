package filingaudit

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

// TestSourceReadRecorderCapturesWireSources 用途 验证从实际请求记录文件名+位置。
func TestSourceReadRecorderCapturesWireSources(t *testing.T) {
	content, _ := json.Marshal(map[string]any{
		"sources": []map[string]string{{"fileName": "备案表.docx", "location": "第 2 段"}},
	})
	wire, _ := json.Marshal(map[string]any{
		"messages": []map[string]any{{"role": "user", "content": string(content)}},
	})
	ctx, recorder := withSourceReadRecorder(context.Background())
	recordWireSourceReads(ctx, wire)
	keys := recorder.Keys()
	want := sourceReadKey("备案表.docx", "第 2 段")
	if len(keys) != 1 || keys[0] != want {
		t.Fatalf("实际来源记录不正确：%v", keys)
	}
}

// TestRecordRequiredReadGapsIsObservational 用途 验证只记录必读未发送，不改 Gaps/Status。
func TestRecordRequiredReadGapsIsObservational(t *testing.T) {
	plan := []AuditSubcheck{{
		RuleID: "unit_information", Key: "filing_unit_name", ReadMode: "model",
		RequiredRead: []string{sourceReadKey("备案表.docx", "第 2 段")},
	}}
	coverage := &Coverage{Status: "complete"}
	recordRequiredReadGaps(coverage, plan, []string{sourceReadKey("报告.docx", "第 3 段")})
	if len(coverage.ReadGaps) != 1 {
		t.Fatalf("应记录必读未发送：%+v", coverage.ReadGaps)
	}
	if len(coverage.Gaps) != 0 || coverage.Status != "complete" {
		t.Fatalf("观测不得改变结论：%+v", coverage)
	}
	coverage = &Coverage{Status: "complete"}
	recordRequiredReadGaps(coverage, plan, []string{sourceReadKey("备案表.docx", "第 2 段")})
	if len(coverage.ReadGaps) != 0 {
		t.Fatalf("已发送来源不应产生缺口：%+v", coverage.ReadGaps)
	}
}

// TestAuditCoveragePersistsActualRead 用途 验证实际来源列表随覆盖结果持久化。
func TestAuditCoveragePersistsActualRead(t *testing.T) {
	formDoc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportDoc := goldenReport("26001", "甲业务系统", "第二级", "", false)
	actual := []string{sourceReadKey("备案表.docx", "第 2 段")}
	coverage := AuditCoverage([]Document{formDoc, reportDoc}, BatchResult{ActualRead: actual}, nil, true)
	if !slices.Equal(coverage.ActualRead, actual) {
		t.Fatalf("覆盖结果应保留实际来源：%v", coverage.ActualRead)
	}
}

// TestCompactSemanticSourcesCarryReadFieldsWhenObserved 用途 验证观测开启时精简来源保留文件名和位置。
func TestCompactSemanticSourcesCarryReadFieldsWhenObserved(t *testing.T) {
	source := preparedSource{Prompt: promptSource{ID: "S1", File: "备案表.docx", Location: "第 1 段", Text: "原文"}}
	observed := compactSemanticWireSources([]preparedSource{source}, true)
	if len(observed) != 1 || observed[0].FileName != "备案表.docx" || observed[0].Location != "第 1 段" {
		t.Fatalf("观测来源应保留读取字段：%+v", observed)
	}
	plain := compactSemanticWireSources([]preparedSource{source}, false)
	if len(plain) != 1 || plain[0].FileName != "" || plain[0].Location != "" {
		t.Fatalf("关闭观测时不应增加发送字段：%+v", plain)
	}
}

// TestLocalReadModeDoesNotProduceReadGap 用途 验证本地子项不参与模型实际读取对比。
func TestLocalReadModeDoesNotProduceReadGap(t *testing.T) {
	plan := []AuditSubcheck{{
		RuleID: "unit_information", Key: "filing_unit_name", ReadMode: "local",
		RequiredRead: []string{sourceReadKey("备案表.docx", "第 2 段")},
	}}
	coverage := &Coverage{Status: "complete"}
	recordRequiredReadGaps(coverage, plan, []string{sourceReadKey("报告.docx", "第 3 段")})
	if len(coverage.ReadGaps) != 0 {
		t.Fatalf("本地子项不应产生模型读取缺口：%+v", coverage.ReadGaps)
	}
}
