package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestAuditRefactorProductionSemanticRequests 用途 验证显式允许五路时的生产并发、超时和故障缺口。
// 参数 t 为回环模型测试上下文。
// 返回值 无。
func TestAuditRefactorProductionSemanticRequests(t *testing.T) {
	cfg := defaultDeepSeekConfig()
	cfg.CaseModelConcurrency, cfg.caseConcurrencyExplicit = 5, true
	model := newDeepSeek(cfg, "synthetic").WithDefaultCaseConcurrency(2).WithDefaultSemanticBundles()
	if model.client.Timeout != 75*time.Second || model.Timeout() != 75*time.Second {
		t.Errorf("语义审核的单请求预算应为 75 秒，实际为 %s", model.client.Timeout)
	}
	arrived := make(chan struct{}, 5)
	var sends atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire completionInput
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) < 2 {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		content, _ := wire.Messages[1].Content.(string)
		var input struct {
			Bundle string `json:"semanticBundle"`
		}
		if json.Unmarshal([]byte(content), &input) != nil || input.Bundle == "" {
			http.Error(w, "terminal quota fixture", http.StatusPaymentRequired)
			return
		}
		current := sends.Add(1)
		arrived <- struct{}{}
		select {
		case <-release:
			if current == 1 {
				http.Error(w, "rate limit fixture", http.StatusTooManyRequests)
				return
			}
			http.Error(w, "quota fixture", http.StatusPaymentRequired)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	model.endpoint = server.URL

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	formDoc := goldenForm("26001", "甲业务系统", "第三级", [4]string{"0", "1", "0", "0"})
	formDoc.Lines = append(formDoc.Lines, wordLines([]string{
		"表六（ / ）数据摸底调查表", "数据存储地点：本地机房",
	})...)
	reportDoc := goldenReport("26001", "甲业务系统", "第二级", "", false)
	reportDoc.Lines = append(wordLines([]string{
		"定级对象名称：甲业务系统", "R01 责任主体", "R02 定级对象构成",
		"R03 承载业务情况", "报告正文中的业务说明", "R04 承载数据情况",
	}), reportDoc.Lines...)
	type reviewOutcome struct {
		batch BatchResult
		err   error
	}
	done := make(chan reviewOutcome, 1)
	go func() {
		batch, err := model.AssessBatch(ctx, []Document{formDoc, reportDoc}, Unit{}, nil)
		done <- reviewOutcome{batch, err}
	}()
	for i := range 5 {
		select {
		case <-arrived:
		case <-ctx.Done():
			close(release)
			<-done
			t.Fatalf("需要 5 个同时到达的物理请求，实际 %d 个", i)
		}
	}
	close(release)
	outcome := <-done
	if sends.Load() != 5 {
		t.Fatalf("429 不得绕过预算直接重发，实际发出 %d 次", sends.Load())
	}
	if outcome.err != nil || outcome.batch.Coverage == nil ||
		!slices.ContainsFunc(outcome.batch.Coverage.Gaps, func(gap CoverageGap) bool {
			return strings.Contains(gap.Reason, "额度不足，待人工复核")
		}) {
		t.Fatalf("额度耗尽时应返回待人工复核的部分结果，err=%v", outcome.err)
	}
}

// TestAuditRefactorProductionNetworkFailure 用途 验证不可达错误保留本地核验及待核缺口。
// 参数 t 为隔离回环测试上下文。
// 返回值 无。
func TestAuditRefactorProductionNetworkFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic").WithDefaultSemanticBundles()
	model.endpoint = server.URL
	result, err := model.AssessBatch(t.Context(), []Document{
		goldenReport("26001", "甲业务系统", "第二级", "", false),
	}, Unit{}, nil)
	if err != nil || result.Coverage == nil || result.Coverage.Status != "partial" ||
		!slices.ContainsFunc(result.Coverage.Gaps, func(gap CoverageGap) bool {
			return gap.SubcheckKey != "" && strings.Contains(gap.Reason, "待人工复核")
		}) {
		t.Fatalf("网络不可达应以检查点缺口收口，err=%v", err)
	}
}
