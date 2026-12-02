package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestReviewRequestsKeepShortQuotes 用途 验证跨材料和终审均在首包提供可定位的短引文。
// 参数 t 为合成原件和按实际指令产生模型响应的回环测试上下文。
// 返回值 无。
func TestReviewRequestsKeepShortQuotes(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		cross bool
	}{
		{name: "跨材料分组", cross: true},
		{name: "终审"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			docs := checkpointDocuments()[:2]
			rules := Rules()[:1]
			var calls atomic.Int32
			server := newShortQuoteModelFixture(t, &calls, scenario.cross)
			t.Cleanup(server.Close)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL

			var checks []Result
			var err error
			if scenario.cross {
				line := docs[0].Lines[1]
				file := reviewedDocument{doc: docs[1]}
				forms := []reviewedDocument{{doc: docs[0], checks: []Result{{
					RuleID: rules[0].ID, Status: "pass", Message: "前序已核对备案表对象编号",
					Evidence: []Evidence{docs[0].evidenceAt(line.Location, line.Text)},
				}}}}
				checks, err = model.requestFollowupGroup(t.Context(), file, forms, Unit{}, nil,
					ComparingMaterials, nil, auditRuleGroups[0], rules)
			} else {
				sources, _ := prepareAISources(docs[1])
				checks, err = model.requestSummary(t.Context(), nil, sources, rules, nil, Unit{}, nil)
			}

			if err != nil || len(checks) != 1 || checks[0].Status != "pass" || calls.Load() != 1 {
				t.Fatalf("短引文应在首包通过证据门禁：结果 %+v，请求 %d，错误 %v", checks, calls.Load(), err)
			}
			if !slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == docs[1].AttachmentID && ref.Quote == docs[1].Lines[1].Text
			}) || scenario.cross && !slices.ContainsFunc(checks[0].Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == docs[0].AttachmentID && ref.Quote == docs[0].Lines[1].Text
			}) {
				t.Fatalf("应保留实际短引文及各自原件定位：%+v", checks[0].Evidence)
			}
		})
	}
}

// newShortQuoteModelFixture 用途 按请求的证据指令模拟短引文生成，暴露仅返回编号会造成的核验失败。
// 参数 t、calls、cross 为测试上下文、实际模型请求次数及是否需要双边证据。
// 返回值 可接收真实审核请求并返回模型 JSON 的回环服务。
func newShortQuoteModelFixture(t *testing.T, calls *atomic.Int32, cross bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
			t.Errorf("无法读取审核请求：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		instructions, _ := request.Messages[0].Content.(string)
		user, _ := request.Messages[len(request.Messages)-1].Content.(string)
		var payload reviewFollowup
		if err := json.Unmarshal([]byte(user), &payload); err != nil || len(payload.Rules) != 1 {
			t.Errorf("未收到本轮目标规则：%v，%+v", err, payload.Rules)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		useQuote := strings.Contains(instructions, "短句时，quote 填完整原文") &&
			!strings.Contains(instructions, "仅返回 sourceId")
		if !useQuote {
			t.Error("模型请求必须明确要求短句也返回原文 quote")
		}
		citations := make(map[string]aiCitation)
		for _, source := range payload.Sources {
			if source.Text != "定级对象编号：TEST-001" || citations[source.Category].SourceID != "" {
				continue
			}
			citation := aiCitation{SourceID: source.ID}
			if useQuote {
				citation.Quote = source.Text
			}
			citations[source.Category] = citation
		}
		if citations[report].SourceID == "" || cross && citations[form].SourceID == "" {
			t.Errorf("请求缺少要核对的原文：%+v", payload.Sources)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items := []aiItem{{RuleID: payload.Rules[0].ID, Status: "pass", Message: "已核对对象编号",
			Evidence: []aiCitation{citations[report]}}}
		comparisons := []aiItem{}
		if cross {
			comparisons = append(comparisons, aiItem{RuleID: payload.Rules[0].ID, Status: "match",
				Message: "两份原件对象编号一致", Evidence: []aiCitation{citations[report], citations[form]}})
		}
		body, err := json.Marshal(map[string][]aiItem{"items": items, "comparisons": comparisons})
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
	}))
}
