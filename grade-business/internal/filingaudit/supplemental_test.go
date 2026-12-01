package filingaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSupplementalReviewReachesFinalSummary 验证辅助原件收到专项规则且核验结果参与终审。
// 参数 t 为使用模拟模型和合成材料的测试上下文。
// 返回值 无。
func TestSupplementalReviewReachesFinalSummary(t *testing.T) {
	const opinion = "专家组决定：本次对象需补审"
	const authorization = "委托范围：代理备案填写"
	var requests, supplemental, summaries, failure atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if bytes.Contains(raw, []byte("fileReviews")) {
			summaries.Add(1)
			for _, required := range []string{opinion, authorization, ExpertOpinion, AuthorizationLetter} {
				if !bytes.Contains(raw, []byte(required)) {
					t.Errorf("终审缺少 %q", required)
				}
			}
		} else if bytes.Contains(raw, []byte(opinion)) || bytes.Contains(raw, []byte(authorization)) {
			supplemental.Add(1)
			if err := writeSupplementalFixture(w, raw); err != nil {
				t.Error(err)
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &failure); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := append(checkpointDocuments()[:2],
		auditFixture(ExpertOpinion, "合成专家意见书.pdf", opinion),
		auditFixture(AuthorizationLetter, "合成委托书.docx", authorization))
	store := &memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	got, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if err != nil || supplemental.Load() != 2 || summaries.Load() != 1 ||
		len(got.Materials) != 4 || len(got.Checks) != 11 {
		t.Fatalf("辅助材料未贯通终审，辅助请求 %d，终审 %d，批次 %+v，错误 %v", supplemental.Load(), summaries.Load(), got, err)
	}
	before := requests.Load()
	if _, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store); err != nil || requests.Load() != before {
		t.Fatalf("完整的辅助材料审核结论没有复用：%v", err)
	}
}

// writeSupplementalFixture 校验辅助材料实际请求的规则范围并返回合成结论。
// 参数 w、raw 为模拟模型响应和收到的请求。
// 返回值 解码、范围校验或写入错误。
func writeSupplementalFixture(w http.ResponseWriter, raw []byte) error {
	var input struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return err
	}
	var systemPrompt string
	if err := json.Unmarshal(input.Messages[0].Content, &systemPrompt); err != nil {
		return err
	}
	var parts []aiContent
	if err := json.Unmarshal(input.Messages[1].Content, &parts); err != nil {
		return err
	}
	var payload struct {
		Rules   []Rule
		Sources []promptSource
	}
	if err := json.Unmarshal([]byte(parts[0].Text), &payload); err != nil {
		return err
	}
	source := payload.Sources[0]
	expected := documentRules(source.Category)
	if len(expected) != len(payload.Rules) || len(expected) == 11 || !strings.Contains(systemPrompt, "专项审核") {
		return fmt.Errorf("辅助单件提示或范围错误：%s", source.Category)
	}
	items := make([]aiItem, 0, len(expected))
	for i, rule := range expected {
		if payload.Rules[i].ID != rule.ID {
			return fmt.Errorf("辅助材料收到无关规则：%s", payload.Rules[i].ID)
		}
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "保留辅助证据待对照",
			Evidence: []aiCitation{{SourceID: source.ID, Quote: source.Text}}})
	}
	result, err := json.Marshal(map[string][]aiItem{"items": items})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, result)
	return err
}
