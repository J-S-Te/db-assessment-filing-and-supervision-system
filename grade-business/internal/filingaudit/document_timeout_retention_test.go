package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// TestDocumentDeadlineRetainsVerifiedGroup 用途 验证单件审核截止后仍返回已核验的缺陷及原文。
// 参数 t 为合成原件、回环模型和内存检查点的测试上下文。
// 返回值 无。
func TestDocumentDeadlineRetainsVerifiedGroup(t *testing.T) {
	const quote = "承载业务：未填写"
	doc := Document{
		AttachmentID: "test-form", FileName: "合成备案表.doc", Kind: form,
		Lines: []Line{
			{Location: "第 1 段", Text: quote},
			{Location: "第 2 段", Text: "系统名称：合成系统"},
			{Location: "第 3 段", Text: "安全保护等级：第二级"},
		},
	}
	blocked := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		request, _ := readGroupFixture(t, raw)
		switch request.RuleGroup {
		case "identity", "assets_data", "filing_materials":
			writeScopedFixture(w, request.Rules, false)
		case "business":
			writeDeadlineBusinessFixture(t, w, request, quote)
		case "protection":
			close(blocked)
			<-r.Context().Done()
		default:
			t.Errorf("收到非预期的审核组 %q", request.RuleGroup)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	batch, err := model.AssessWithCheckpoints(ctx, []Document{doc}, Unit{}, nil, store)
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) || !IsReviewTimeout(err) {
		t.Fatalf("预期批次审核截止，实际上下文 %v，审核 %v", ctx.Err(), err)
	}
	select {
	case <-blocked:
	default:
		t.Fatal("截止前未进入后续安全保护等级组")
	}
	for _, checkpoint := range store.results {
		if slices.ContainsFunc(checkpoint.Checks, hasDeadlineBusinessEvidence) {
			if !slices.ContainsFunc(batch.Checks, hasDeadlineBusinessEvidence) {
				t.Fatal("批次截止返回时丢失了已保存的业务缺陷及原文")
			}
			return
		}
	}
	t.Fatal("截止前未保存核验有效的业务缺陷")
}

// writeDeadlineBusinessFixture 用途 用本轮来源编号返回有可定位原文的业务缺陷。
// 参数 t、w、request、quote 为测试、模拟响应、当前请求和需照录的原文。
// 返回值 无。
func writeDeadlineBusinessFixture(t *testing.T, w http.ResponseWriter, request groupFixtureRequest, quote string) {
	t.Helper()
	for _, source := range request.Sources {
		if source.Text == quote {
			item := aiItem{RuleID: "business_description", Status: "fail", Message: "备案表承载业务栏未填写。",
				Evidence: []aiCitation{{SourceID: source.ID, Quote: quote}}}
			body, err := json.Marshal(map[string][]aiItem{"items": {item}})
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
			return
		}
	}
	t.Error("未收到用于核验业务缺陷的原文")
	w.WriteHeader(http.StatusBadRequest)
}

// hasDeadlineBusinessEvidence 用途 检查超时前已通过验证的业务缺陷及原件定位。
// 参数 check 为审核结果或检查点中的规则结论。
// 返回值 该缺陷及其原文均保留时为真。
func hasDeadlineBusinessEvidence(check Result) bool {
	return check.RuleID == "business_description" && check.Status == "fail" &&
		slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == "test-form" && ref.Location == "第 1 段" && ref.Quote == "承载业务：未填写"
		})
}
