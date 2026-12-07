package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// benchmarkLines 用途 构造指定规模的合成原件正文。
func benchmarkLines(count int) []string {
	lines := make([]string, count)
	for index := range lines {
		lines[index] = fmt.Sprintf("第%d项 系统名称：合成业务系统%d；服务对象：社会公众；网络互联：与政务外网互联。", index+1, index+1)
	}
	return lines
}

// benchmarkGroupRequest 用途 从回环请求中读取实际分配的规则，供基准回包使用。
func benchmarkGroupRequest(raw []byte) groupFixtureRequest {
	var request struct {
		Messages []struct{ Content json.RawMessage }
	}
	if json.Unmarshal(raw, &request) != nil || len(request.Messages) < 2 {
		return groupFixtureRequest{}
	}
	content := request.Messages[len(request.Messages)-1].Content
	var payload string
	if len(content) == 0 {
		return groupFixtureRequest{}
	}
	if content[0] == '"' {
		_ = json.Unmarshal(content, &payload)
	} else {
		var parts []aiContent
		_ = json.Unmarshal(content, &parts)
		if len(parts) != 0 {
			payload = parts[0].Text
		}
	}
	var group groupFixtureRequest
	_ = json.Unmarshal([]byte(payload), &group)
	return group
}

// BenchmarkDocumentWindows 用途 测量长文窗口切分的耗时和内存分配。
func BenchmarkDocumentWindows(b *testing.B) {
	for _, size := range []int{2000, 10000, 40000} {
		doc := auditFixture(report, "长文.docx", benchmarkLines(size)...)
		masked := maskedLineTexts(doc.Lines)
		b.Run(fmt.Sprintf("lines-%d", size), func(b *testing.B) {
			b.ReportAllocs()
			var windows int
			for range b.N {
				windows = len(documentWindows(doc.Lines, masked, windowTextBudget))
			}
			b.ReportMetric(float64(windows), "windows")
		})
	}
}

// BenchmarkPrepareAISources 用途 测量可发送原文的过滤、脱敏和引用上限处理。
func BenchmarkPrepareAISources(b *testing.B) {
	doc := auditFixture(report, "报告.docx", benchmarkLines(3000)...)
	b.ReportAllocs()
	for range b.N {
		sources, truncated := prepareAISources(doc)
		if truncated && len(sources) == 0 {
			b.Fatal("截断后不应丢失全部来源")
		}
	}
}

// BenchmarkPlanAuditSubchecks 用途 测量模型调用前的应审子项规划。
func BenchmarkPlanAuditSubchecks(b *testing.B) {
	docs := []Document{
		auditFixture(form, "备案表.docx", benchmarkLines(400)...),
		auditFixture(report, "报告.docx", benchmarkLines(2000)...),
	}
	b.ReportAllocs()
	for range b.N {
		if plan := PlanAuditSubchecks(docs, Unit{}); len(plan) == 0 {
			b.Fatal("应规划出审核子项")
		}
	}
}

// BenchmarkAuditCoverage 用途 测量终审覆盖、缺口和问题发布的后端耗时。
func BenchmarkAuditCoverage(b *testing.B) {
	docs := []Document{
		auditFixture(form, "备案表.docx", benchmarkLines(400)...),
		auditFixture(report, "报告.docx", benchmarkLines(2000)...),
	}
	checks := Evaluate(docs, Unit{}, time.Now())
	plan := PlanAuditSubchecks(docs, Unit{})
	b.ReportAllocs()
	for range b.N {
		batch := BatchResult{SubcheckPlan: plan}
		coverage := AuditCoverage(docs, batch, checks, true)
		_ = PublishTerminalAuditIssues(checks, coverage, docs)
	}
}

// BenchmarkReviewDocumentsLoopback 用途 在回环模型下测量独立审核编排开销与请求数。
// 参数 b 为基准上下文，模型延迟由子基准固定，用于区分后端编排和不可压缩的供应商耗时。
func BenchmarkReviewDocumentsLoopback(b *testing.B) {
	for _, latency := range []time.Duration{0, 10 * time.Millisecond, 50 * time.Millisecond} {
		b.Run(fmt.Sprintf("latency-%dms", latency.Milliseconds()), func(b *testing.B) {
			var requests atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				raw, _ := io.ReadAll(req.Body)
				if latency > 0 {
					time.Sleep(latency)
				}
				requests.Add(1)
				group := benchmarkGroupRequest(raw)
				writeScopedFixture(w, group.Rules, false)
			}))
			defer server.Close()
			config, err := readDeepSeekConfig(strings.NewReader(`{"global_model_concurrency":6}`))
			if err != nil {
				b.Fatal(err)
			}
			lines := benchmarkLines(1200)
			docs := []Document{
				auditFixture(form, "备案表.docx", lines...),
				auditFixture(report, "报告.docx", lines...),
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				model := newDeepSeek(config.DeepSeekConfig, "fixture")
				model.endpoint = server.URL
				store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				before := requests.Load()
				if _, err := model.reviewDocuments(ctx, docs, Unit{}, func(string, []MaterialReview, int) error { return nil },
					&BatchResult{}, store, []string{"k1", "k2"}); err != nil {
					cancel()
					b.Fatalf("独立审核失败：%v", err)
				}
				cancel()
				b.ReportMetric(float64(requests.Load()-before)/float64(b.N), "requests/op")
			}
		})
	}
}

// BenchmarkProofSourceSections 用途 测量证明材料分节扫描的耗时与分配，覆盖备案表和报告。
func BenchmarkProofSourceSections(b *testing.B) {
	for _, kind := range []string{form, report} {
		for _, size := range []int{400, 1200, 3000} {
			doc := auditFixture(kind, "分节材料.docx", benchmarkLines(size)...)
			b.Run(fmt.Sprintf("%s-%d", kind, size), func(b *testing.B) {
				b.ReportAllocs()
				for range b.N {
					sections := proofSourceSections(doc)
					if len(sections) != len(doc.Lines) {
						b.Fatal("分节结果应与原文行数一致")
					}
				}
			})
		}
	}
}
