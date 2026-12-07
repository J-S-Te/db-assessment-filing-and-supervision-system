package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestOverlapRunsMatchedComparisonWhileUnrelatedReportIsPending 用途 验证实际 HTTP 调用在依赖齐备后有限交叠。
// 参数 t 为合成三份原件和阻塞另一份报告的回环服务。
// 返回值 无。
func TestOverlapRunsMatchedComparisonWhileUnrelatedReportIsPending(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		documents := checkpointDocuments()[:3]
		documents[1].Lines[0].Text = "系统名称：合成系统甲"
		documents[0].Lines[1].Text = "定级对象编号：26001"
		documents[1].Lines[1].Text = "定级对象编号：26001"
		documents[2].Kind, documents[2].FileName = report, "另一定级合成报告.docx"
		documents[2].Lines[0].Text = "系统名称：独立合成系统"
		documents[2].Lines[1].Text = "定级对象编号：26002"
		var processing, overlapped atomic.Bool
		var failSummary atomic.Int32
		var signalUnrelated sync.Once
		unrelatedStarted := make(chan struct{})
		release := make(chan struct{}, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var request struct{ Messages []json.RawMessage }
			if err := json.Unmarshal(data, &request); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			last := string(request.Messages[len(request.Messages)-1])
			if len(request.Messages) == 2 && strings.Contains(last, "独立合成系统") &&
				!strings.Contains(last, "合成系统甲") {
				processing.Store(true)
				defer processing.Store(false)
				if enabled {
					signalUnrelated.Do(func() { close(unrelatedStarted) })
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
			} else if enabled && len(request.Messages) == 2 &&
				strings.Contains(last, documents[1].FileName) {
				// 先让无关报告进入在途状态，再让匹配报告的结果触发提前比较。
				select {
				case <-unrelatedStarted:
				case <-r.Context().Done():
					return
				}
			} else if len(request.Messages) == 4 && strings.Contains(last, "cross_check") &&
				strings.Contains(last, "合成系统甲") && processing.Load() {
				overlapped.Store(true)
				select {
				case release <- struct{}{}:
				default:
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
				t.Errorf("回环提供方无法读取请求：%v", err)
			}
		}))
		config := defaultDeepSeekConfig()
		config.OverlapReviewStages = enabled
		config.GlobalModelConcurrency = 2
		model := newDeepSeek(config, "fixture-key")
		model.endpoint = server.URL
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		var usage []Usage
		ctx = WithUsageObserver(ctx, func(_ context.Context, call Usage) {
			usage = append(usage, call)
		})
		batch, err := model.AssessBatch(ctx, documents, Unit{}, nil)
		cancel()
		server.Close()
		if err != nil || len(batch.Checks) != len(Rules()) {
			t.Fatalf("交叠开关 %t 应完成既有全部规则：%+v，%v", enabled, batch.Checks, err)
		}
		if overlapped.Load() != enabled {
			t.Fatalf("交叠开关 %t，匹配报告的跨材料请求与无关报告并行 %t", enabled, overlapped.Load())
		}
		assertOverlapTrace(t, documents, usage, enabled)
		if slices.ContainsFunc(batch.Materials, func(material MaterialReview) bool { return material.Status == "pending" }) {
			t.Fatal("提前比较不能留下未消费的原件状态")
		}
	}
}

// assertOverlapTrace 用途 校验提前发出的请求只依赖实际配对的双方，且终审等待跨材料完成。
// 参数 t、docs、usage、enabled 为测试上下文、合成材料、真实 HTTP 计量和交叠开关。
// 返回值 无。
func assertOverlapTrace(t *testing.T, docs []Document, usage []Usage, enabled bool) {
	t.Helper()
	var early string
	index := make(map[string]Usage, len(usage))
	for _, call := range usage {
		if call.Trace == nil || call.Trace.CallID == "" {
			t.Fatal("每次 HTTP 应有物理尝试标识")
		}
		index[call.Trace.CallID] = call
		if !call.Trace.EarlyComparison {
			continue
		}
		early = call.Trace.CallID
		var subjects []string
		for _, predecessor := range call.Trace.Dependencies {
			input := index[predecessor]
			if input.Stage != ReviewingMaterials || input.Trace == nil {
				t.Fatalf("提前比较前驱必须已完成实发的单件审核：%s", predecessor)
			}
			subjects = append(subjects, input.Trace.MaterialDigest)
		}
		if !slices.Contains(subjects, auditTraceMaterial(docs[0])) ||
			!slices.Contains(subjects, auditTraceMaterial(docs[1])) ||
			slices.Contains(subjects, auditTraceMaterial(docs[2])) {
			t.Fatalf("提前比较前驱必须包含配对双方且排除无关报告：%+v", subjects)
		}
	}
	if (early != "") != enabled {
		t.Fatalf("轨迹未反映实际试验开关 %t", enabled)
	}
	if enabled && !slices.ContainsFunc(usage, func(call Usage) bool {
		return call.Stage == SummarizingReview && slices.Contains(call.Trace.Dependencies, early)
	}) {
		t.Fatal("终审回放路径遗漏已完成的提前比较")
	}
}
