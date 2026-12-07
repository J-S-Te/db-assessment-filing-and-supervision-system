package filingaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestVisionOnlyInvalidFollowupKeepsObservation 用途 验证视觉续审和终审失败时保留已批准图像的观察。
// 参数 t 为回环模型和只有一份报告的合成批次。
// 返回值 无。
func TestVisionOnlyInvalidFollowupKeepsObservation(t *testing.T) {
	for _, summaryOffline := range []bool{false, true} {
		t.Run(map[bool]string{false: "summarized", true: "summary-unavailable"}[summaryOffline], func(t *testing.T) {
			testVisionFallbackObservation(t, summaryOffline)
		})
	}
}

// testVisionFallbackObservation 用途 验证局部图像观察在不同终审状态下均可追溯。
// 参数 t 为回环测试上下文，summaryOffline 表示模拟终审供应商无法访问。
// 返回值 无。
func testVisionFallbackObservation(t *testing.T, summaryOffline bool) {
	var summaryCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch {
		case bytes.Contains(raw, []byte("data:image/png;base64,")):
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"observed\",\"value\":\"接入交换机通过边界设备连接核心区\"}"}}]}`)
		case bytes.Contains(raw, []byte(`\"stage\":\"visual_followup\"`)):
			_, _ = io.WriteString(w, wrongAuditResponseShape)
		case bytes.Contains(raw, []byte(`\"fileReviews\"`)):
			summaryCalls.Add(1)
			if summaryOffline {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var unused atomic.Int32
			if err := writeCheckpointFixture(w, r, &unused); err != nil {
				t.Error(err)
			}
		default:
			writeScopedFixture(w, Rules(), false)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	doc := checkpointDocuments()[1]
	doc.Images = []Image{{Approved: true, RuleID: "assets", Topology: true,
		Location: "第 3 段 · 批准区域", MIME: "image/png", Data: []byte("approved-crop")}}
	batch, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	if (summaryOffline && !errors.Is(err, modelUnavailable)) || (!summaryOffline && err != nil) ||
		summaryCalls.Load() == 0 || batch.Coverage == nil || batch.Coverage.Status != "partial" ||
		!IsRetryableReviewGap(batch.RecoverableReviewGap()) ||
		!slices.ContainsFunc(batch.Coverage.Gaps, func(gap CoverageGap) bool { return gap.Location == "图像关联续审" }) {
		t.Fatalf("续审失败需保留覆盖缺口并继续终审：终审 %d 次，覆盖 %+v，错误 %v", summaryCalls.Load(), batch.Coverage, err)
	}
	if !slices.ContainsFunc(batch.Checks, func(check Result) bool {
		return check.RuleID == "assets" && check.TopologyStatus == "observed" && slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.Kind == "image" && strings.Contains(ref.Quote, "通过边界设备连接核心区")
		})
	}) {
		t.Fatalf("丢失实际观察及原图位置：%+v", batch.Checks)
	}
}

// TestReportResponseFormatUsesGroupedRecovery 用途 验证整份报告格式失败或缺项后缩小补审范围。
// 参数 t 提供回环模型和短合成报告。
// 返回值 无。
func TestReportResponseFormatUsesGroupedRecovery(t *testing.T) {
	for _, mode := range []string{"invalid", "partial", "exhausted", "resume"} {
		t.Run(mode, func(t *testing.T) {
			partial := mode != "invalid"
			var whole, groups, objectCalls, businessCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request completionInput
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				switch value := request.Messages[len(request.Messages)-1].Content.(type) {
				case []any:
					whole.Add(1)
					if partial {
						_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"items\":[{\"ruleId\":\"object_number\",\"status\":\"pass\",\"message\":\"已核对定级对象编号\",\"evidence\":[{\"sourceId\":\"S2\",\"quote\":\"定级对象编号：TEST-001\"}]}]}"}}]}`)
					} else {
						_, _ = io.WriteString(w, wrongAuditResponseShape)
					}
				case string:
					var input struct {
						Rules []Rule
						Files []summaryFile `json:"fileReviews"`
						Group string        `json:"ruleGroup"`
					}
					if err := json.Unmarshal([]byte(value), &input); err != nil {
						t.Error(err)
						return
					}
					if input.Files == nil {
						groups.Add(1)
						if slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == "object_number" }) {
							objectCalls.Add(1)
						}
						if mode == "exhausted" {
							_, _ = io.WriteString(w, wrongAuditResponseShape)
							return
						}
						if mode == "resume" && input.Group == "business" && businessCalls.Add(1) == 1 {
							w.WriteHeader(http.StatusGatewayTimeout)
							return
						}
					}
					writeScopedFixture(w, input.Rules, false)
				}
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.endpoint = server.URL
			docs := []Document{checkpointDocuments()[1]}
			store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
			batch, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
			if mode == "resume" {
				if !IsReviewTimeout(err) {
					t.Fatalf("首轮应遇到单组超时：%v", err)
				}
				before := groups.Load()
				batch, err = model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
				if whole.Load() != 1 || groups.Load() != before+1 || businessCalls.Load() != 2 {
					t.Fatalf("重领只应补跑超时组：整件 %d 次，新增组 %d 次，业务组 %d 次",
						whole.Load(), groups.Load()-before, businessCalls.Load())
				}
			}
			if err != nil || groups.Load() == 0 || len(batch.Checks) != len(Rules()) || (partial && objectCalls.Load() != 0) {
				t.Fatalf("报告应只补未核验项并完成终审：分组 %d 次，编号补审 %d 次，结果 %d，错误 %v",
					groups.Load(), objectCalls.Load(), len(batch.Checks), err)
			}
			if mode == "exhausted" && (batch.Coverage == nil || batch.Coverage.Status != "partial" ||
				!IsRetryableReviewGap(batch.RecoverableReviewGap())) {
				t.Fatalf("报告格式补审耗尽仍应明确保留补审缺口：%+v", batch.Coverage)
			}
			if mode != "exhausted" && batch.RecoverableReviewGap() != nil {
				t.Fatalf("单件审核已恢复，不应再次补审：%v", batch.RecoverableReviewGap())
			}
		})
	}
}

const wrongAuditResponseShape = `{"choices":[{"finish_reason":"stop","message":{"content":"{\"results\":[]}"}}]}`

// TestSummaryFormatRetryExplainsCorrection 用途 验证终审格式纠正提供新指令并保持推理档位。
// 参数 t 提供回环模型和符合业务结构的合成响应。
// 返回值 无。
func TestSummaryFormatRetryExplainsCorrection(t *testing.T) {
	var initial string
	var effort string
	var corrected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		instructions, _ := request.Messages[0].Content.(string)
		if initial == "" {
			initial, effort = instructions, request.ReasoningEffort
		}
		if initial == instructions {
			_, _ = io.WriteString(w, wrongAuditResponseShape)
			return
		}
		if request.ReasoningEffort != effort {
			t.Error("格式纠正改变了推理档位")
		}
		corrected.Add(1)
		writeScopedFixture(w, []Rule{{ID: "object_number"}}, false)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	group := auditRuleGroups[0]
	group.rules = []string{"object_number"}
	checks, err := model.requestBoundedSummaryGroup(t.Context(), []byte(`{"rules":[{"id":"object_number"}]}`),
		nil, group.selectedRules(), "", nil)
	if err != nil || corrected.Load() != 1 || len(checks) != 1 {
		t.Fatalf("终审应收到一次有纠正指令的有限重试：纠正 %d 次，结果 %d，错误 %v", corrected.Load(), len(checks), err)
	}
}

// TestSummaryCorrectionRetainsVerifiedFailure 用途 验证单独纠正缺项时保留先前有依据的缺陷。
// 参数 t 为回环模型和报告原文的测试上下文。
// 返回值 无。
func TestSummaryCorrectionRetainsVerifiedFailure(t *testing.T) {
	const quote = "定级对象编号：TEST-001"
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		input := readSummaryRepairInput(t, request)
		if attempts.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"items\":[{\"ruleId\":\"object_number\",\"status\":\"fail\",\"message\":\"编号格式不符\",\"evidence\":[{\"sourceId\":\"S1\",\"quote\":\"`+quote+`\"}]},{\"ruleId\":\"unknown\"}]}"}}]}`)
			return
		}
		if len(input.Rules) != 1 || input.Rules[0].ID != "seals" {
			t.Errorf("已有原文证据的规则不应连同缺项重发：%+v", input.Rules)
		}
		writeScopedFixture(w, []Rule{{ID: "seals"}}, false)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	source := aiSource(1, checkpointDocuments()[1], "第 2 段")
	source.Prompt.Text, source.Prompt.RuleID = quote, "object_number"
	group := ruleGroup{id: "fixture", rules: []string{"object_number", "seals"}}
	rules := group.selectedRules()
	review := boundedSummaryGroup{group: group, sources: []preparedSource{source}}
	checks, err := model.summarizeBoundedGroup(t.Context(), review, rules, make(map[string]Result))
	if err != nil || len(checks) != 2 || checks[0].Status != "fail" || len(checks[0].Evidence) != 1 {
		t.Fatalf("纠正响应仍须保留原有缺陷及有效引文：%+v，错误 %v", checks, err)
	}
}

// TestScopedFormatErrorKeepsUnambiguousRows 用途 验证异常或重复条目不会抹掉其他合法行。
// 参数 t 为独立合成的结构响应和核验范围。
// 返回值 无。
func TestScopedFormatErrorKeepsUnambiguousRows(t *testing.T) {
	rules := []Rule{{ID: "object_number"}, {ID: UnitInformationRuleID}, {ID: "seals"}}
	checks, err := validateScopedItems([]byte(`{"items":[
		{"ruleId":"object_number","status":"manual","message":"需核对对象编号原件"},
		{"ruleId":"unit_information","status":"manual","message":"需核对单位名录"},
		{"ruleId":"unit_information","status":"manual","message":"重复项"},
		{"ruleId":"unknown","status":"fail","message":"组外项"},
		{"ruleId":"seals","status":{"unexpected":true}}
	]}`), nil, rules)
	if !errors.Is(err, modelInvalid) || len(checks) != 1 || checks[0].RuleID != "object_number" {
		t.Fatalf("只应保留唯一有效的范围内条目：%+v，错误 %v", checks, err)
	}
}

// TestVisualFollowupResumeKeepsAcceptedRules 用途 验证整轮漏项后分组补审与重领都能复用已有规则。
// 参数 t 提供回环模型、合成图像观察及检查点。
// 返回值 无。
func TestVisualFollowupResumeKeepsAcceptedRules(t *testing.T) {
	var whole, objectCalls, businessCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Error("无法解析视觉续审请求", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content, _ := request.Messages[len(request.Messages)-1].Content.(string)
		var scope reviewFollowup
		if err := json.Unmarshal([]byte(content), &scope); err != nil {
			t.Error("无法提取视觉续审范围", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch {
		case scope.RuleGroup == "":
			whole.Add(1)
			scope.Rules = []Rule{{ID: "object_number"}}
		case slices.ContainsFunc(scope.Rules, func(rule Rule) bool { return rule.ID == "object_number" }):
			objectCalls.Add(1)
		case scope.RuleGroup == "business" && businessCalls.Add(1) == 1:
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		items := make([]aiItem, 0, len(scope.Rules))
		for _, rule := range scope.Rules {
			items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "合成原件缺少可对应字段"})
		}
		result, _ := json.Marshal(map[string]any{"items": items, "comparisons": []aiItem{}})
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, result)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	reportDoc := checkpointDocuments()[1]
	visual := imageObservationSource(reportDoc, Image{RuleID: "assets", Location: "合成原图"}, 0,
		visualObservation{Status: topologyObserved, Value: "可见交换机"})
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	progress := func(string) error { return nil }
	if _, err := model.continueDocument(t.Context(), reviewedDocument{doc: reportDoc}, nil,
		Unit{}, []preparedSource{*visual}, store, "synthetic-visual", progress); !IsReviewTimeout(err) {
		t.Fatalf("首轮应只在业务规则补审中超时：%v", err)
	}
	checks, err := model.continueDocument(t.Context(), reviewedDocument{doc: reportDoc}, nil,
		Unit{}, []preparedSource{*visual}, store, "synthetic-visual", progress)
	if err != nil || !reusableChecks(checks) || whole.Load() != 1 ||
		objectCalls.Load() != 0 || businessCalls.Load() != 2 {
		t.Fatalf("续审应复用已核验编号：整轮 %d，编号 %d，业务 %d，错误 %v",
			whole.Load(), objectCalls.Load(), businessCalls.Load(), err)
	}
}
