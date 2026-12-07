package filingaudit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestTwoObjectPipelinePairsFormsAndAppliesR14 用途 验证甲乙双对象整条编排只送入同对象备案表并发布乙的 R14 冲突。
// 参数 t 为回环模型与共享检查点测试上下文。
// 返回值 无。
func TestTwoObjectPipelinePairsFormsAndAppliesR14(t *testing.T) {
	var failSummary atomic.Int32
	var mu sync.Mutex
	var followups []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte("cross_check")) {
			mu.Lock()
			followups = append(followups, string(body))
			mu.Unlock()
		}
		if err := writeCheckpointFixture(w, r, &failSummary); err != nil {
			t.Error(err)
			http.Error(w, "测试请求无效", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	model.endpoint = server.URL
	unit := Unit{Name: "合成测试单位", Code: "TEST-CREDIT-1", District: "测试区"}
	formA := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportA := goldenReport("26001", "甲业务系统", "第二级", "", false)
	formB := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	reportB := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	docs := []Document{formA, reportA, formB, reportB}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	published, err := model.AssessWithCheckpoints(ctx, docs, unit, nil, store)
	if err != nil && !errors.Is(err, ErrSummaryIncomplete) {
		t.Fatalf("双对象整案不应中断：%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(followups) < 2 {
		t.Fatalf("两份报告都应执行跨材料续审，实际 %d", len(followups))
	}
	for _, body := range followups {
		reportARequest := strings.Contains(body, "甲业务系统定级报告")
		reportBRequest := strings.Contains(body, "乙业务系统定级报告")
		switch {
		case reportARequest && strings.Contains(body, "乙业务系统备案表"):
			t.Fatalf("甲报告续审混入乙备案表：%s", body[:min(len(body), 300)])
		case reportBRequest && strings.Contains(body, "甲业务系统备案表"):
			t.Fatalf("乙报告续审混入甲备案表：%s", body[:min(len(body), 300)])
		}
	}
	var protection *Result
	for index := range published.Checks {
		if published.Checks[index].RuleID == "protection_level" {
			protection = &published.Checks[index]
		}
	}
	if protection == nil || protection.Status != "fail" {
		t.Fatalf("乙对象 R14 冲突应进入终审规则：%+v", protection)
	}
	var conflict reviewFinding
	for _, finding := range protection.findings {
		if finding.Code == "R14" && finding.Kind == "cross_defect" && finding.Subject == "26002" {
			conflict = finding
		}
	}
	if conflict.Code == "" {
		t.Fatalf("应保留乙对象 R14 冲突及对象标识：%+v", protection.findings)
	}
	for _, ref := range conflict.Evidence {
		if ref.materialKey() != formB.materialKey() && ref.materialKey() != reportB.materialKey() {
			t.Fatalf("乙冲突不得引用甲对象证据：%+v", conflict.Evidence)
		}
	}
	for _, finding := range protection.findings {
		if finding.Subject == "26001" && finding.Kind == "cross_defect" {
			t.Fatalf("甲对象等级一致不应产生缺陷：%+v", finding)
		}
	}
}
