package filingaudit

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// percentile 用途 从已排序时长中取最近秩分位数。
func percentile(sorted []time.Duration, ratio float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	index := int(float64(len(sorted)) * ratio)
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

// BenchmarkReviewDocumentsDistribution 用途 在回环模型下测量独立审核阶段的 wall time 分位数。
// 参数 b 为基准上下文，服务端延迟区分纯后端与含供应商模拟两种负载。
func BenchmarkReviewDocumentsDistribution(b *testing.B) {
	for _, latency := range []time.Duration{0, 20 * time.Millisecond} {
		b.Run(latency.String(), func(b *testing.B) {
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
			docs := []Document{
				auditFixture(form, "备案表.docx", benchmarkLines(1200)...),
				auditFixture(report, "报告.docx", benchmarkLines(1200)...),
			}
			durations := make([]time.Duration, 0, b.N)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				model := newDeepSeek(config.DeepSeekConfig, "fixture")
				model.endpoint = server.URL
				store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				started := time.Now()
				if _, err := model.reviewDocuments(ctx, docs, Unit{},
					func(string, []MaterialReview, int) error { return nil },
					&BatchResult{}, store, []string{"dist-k1", "dist-k2"}); err != nil {
					cancel()
					b.Fatalf("独立审核失败：%v", err)
				}
				durations = append(durations, time.Since(started))
				cancel()
			}
			sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
			b.ReportMetric(float64(percentile(durations, 0.50).Milliseconds()), "p50_ms")
			b.ReportMetric(float64(percentile(durations, 0.95).Milliseconds()), "p95_ms")
		})
	}
}

// BenchmarkGlobalAdmissionThroughput 用途 测量共享名额下多案并发的吞吐量。
// 每个案件使用独立材料名称，避免同请求合并掩盖实际发送。
func BenchmarkGlobalAdmissionThroughput(b *testing.B) {
	const casesPerRun = 4
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		time.Sleep(20 * time.Millisecond)
		requests.Add(1)
		group := benchmarkGroupRequest(raw)
		writeScopedFixture(w, group.Rules, false)
	}))
	defer server.Close()
	config, err := readDeepSeekConfig(strings.NewReader(`{"global_model_concurrency":2}`))
	if err != nil {
		b.Fatal(err)
	}
	model := newDeepSeek(config.DeepSeekConfig, "fixture")
	model.endpoint = server.URL
	cases := func(run, index int) ([]Document, []string) {
		name := fmt.Sprintf("run%d-case%d", run, index)
		docs := []Document{
			auditFixture(form, name+"备案表.docx", benchmarkLines(200)...),
			auditFixture(report, name+"报告.docx", benchmarkLines(200)...),
		}
		return docs, []string{"k-" + name + "-1", "k-" + name + "-2"}
	}
	b.ResetTimer()
	started := time.Now()
	for run := 0; run < b.N; run++ {
		var group sync.WaitGroup
		for index := 0; index < casesPerRun; index++ {
			group.Go(func() {
				docs, keys := cases(run, index)
				store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				if _, err := model.reviewDocuments(ctx, docs, Unit{},
					func(string, []MaterialReview, int) error { return nil },
					&BatchResult{}, store, keys); err != nil {
					return
				}
			})
		}
		group.Wait()
	}
	b.ReportMetric(casesPerRun*float64(b.N)/time.Since(started).Seconds(), "cases/s")
	b.ReportMetric(float64(requests.Load())/float64(b.N), "requests/run")
}
