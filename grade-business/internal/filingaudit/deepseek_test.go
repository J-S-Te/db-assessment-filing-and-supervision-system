package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDeepSeekAssessment 用途 检查 HTTP 请求中的推理档位及逐项结论的原件依据。
// 参数 t 提供本地模型替身和合成材料。
// 返回值 无。
func TestDeepSeekAssessment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"reasoning_effort"`
			Messages        []struct{ Content json.RawMessage }
		}
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key" ||
			json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Messages) != 2 {
			t.Error("请求没有通过 chat completions 发往模型")
			return
		}
		wire, err := json.Marshal(input)
		if err != nil {
			t.Error(err)
			return
		}
		request, grouped := readGroupFixture(t, wire)
		expectedEffort := "low"
		payload := string(input.Messages[1].Content)
		summary := strings.Contains(payload, "fileReviews")
		if summary && (len(request.Rules) != 1 || request.Rules[0].ID != "object_number") {
			expectedEffort = "high"
		} else if !summary && grouped && len(request.Rules) == 1 {
			switch request.Rules[0].ID {
			case "object_number", "classification_date", "responsible_person":
				expectedEffort = "none"
			}
		}
		if input.ReasoningEffort != expectedEffort {
			t.Errorf("推理档位为 %q，预期为 %q", input.ReasoningEffort, expectedEffort)
		}
		if input.Model != "deepseek-flash" || (!grouped && !strings.Contains(payload, "盖章状态：未盖章")) {
			t.Error("请求未携带配置的模型和该轮必要原文")
		}
		rows := make([]map[string]any, 0, len(request.Rules))
		for _, rule := range request.Rules {
			row := map[string]any{"ruleId": rule.ID, "status": "manual", "message": "缺少可核实证据"}
			switch rule.ID {
			case "seals":
				row["status"], row["message"] = "fail", "报告写明未盖章"
				row["evidence"] = []map[string]string{{"sourceId": "S1", "quote": "盖章状态：未盖章"}}
			case "responsible_person":
				row["status"], row["message"] = "pass", "报告已填写主管人员"
				row["evidence"] = []map[string]string{{"sourceId": "S2", "quote": "主管人员：合成主管"}}
			case "object_number":
				if !grouped {
					row["status"], row["message"] = "pass", "编号一致"
					row["evidence"] = []map[string]string{{"sourceId": "S1", "quote": "不存在的原文"}}
				}
			}
			rows = append(rows, row)
		}
		content, _ := json.Marshal(map[string]any{"items": rows})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{
			"finish_reason": "stop", "message": map[string]string{
				"content": string(content), "reasoning_content": "内部推理不应进入结果",
			},
		}}})
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{
		Model: "deepseek-flash", ReasoningEffort: "max", DocumentReasoningEffort: "low",
		MaxTokens: 16384, TimeoutSeconds: 15,
	}, "fixture-key")
	model.endpoint = server.URL + "/chat/completions"
	result, err := model.Assess(t.Context(), []Document{
		auditFixture("classification_report", "定级报告.docx", "盖章状态：未盖章", "主管人员：合成主管"),
	}, Unit{})
	if err != nil || len(result) != len(Rules()) {
		t.Fatalf("逐项结论未返回: %v", err)
	}
	checks := make(map[string]Result, len(result))
	for _, check := range result {
		checks[check.RuleID] = check
	}
	numberCheck, sealCheck := checks["object_number"], checks["seals"]
	if numberCheck.Status != "manual" || len(numberCheck.Evidence) != 0 || sealCheck.Status != "fail" ||
		len(sealCheck.Evidence) != 1 || sealCheck.Evidence[0].FileName != "定级报告.docx" {
		t.Fatalf("未正确区分虚构证据和原文引用: %+v %+v", numberCheck, sealCheck)
	}
	if check := checks["responsible_person"]; check.Status != "pass" || len(check.Evidence) != 1 {
		t.Fatalf("主管人员填写可由报告文字核对：%+v", check)
	}
}

// TestDeepSeekRedactsIdentityBeforeSending 用途 验证报告身份证号码在外发前被替换。
// 参数 t 为合成报告及本地模型替身的测试上下文。
// 返回值 无。
func TestDeepSeekRedactsIdentityBeforeSending(t *testing.T) {
	const formattedID = "１１０１０１－１９９００１０１－００１Ｘ"
	const filenameID = "11010119900101002X"
	const legacyID = "110101900101003"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, sensitive := range []string{formattedID, filenameID, legacyID, "1101011990", "0101004X", "image_url"} {
			if strings.Contains(string(body), sensitive) {
				t.Errorf("第 %d 轮请求包含未经脱敏的合成值或图像", call)
			}
		}
		if call == 1 && (!strings.Contains(string(body), "【身份证号已脱敏】") ||
			!strings.Contains(string(body), "主管人员：合成主管")) {
			t.Error("脱敏应保留主管人员文字及可识别的脱敏标记")
		}
		writeBatchCompletion(w, "S1", "主管人员：合成主管")
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.IncludeImages = true
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	doc := Document{Kind: report, FileName: "定级报告-" + filenameID + ".docx", Lines: []Line{
		{Location: "第 1 页", Text: "主管人员：合成主管 身份证号码：" + formattedID},
		{Location: "第 1 页", Text: "身份证号：" + legacyID},
		{Location: "第 2 页", Text: "身份证号码：1101011990"},
		{Location: "第 2 页", Text: "0101004X"},
	}, Images: []Image{{Location: "第 2 页", MIME: "image/png", Data: []byte(filenameID)}}}
	if result, err := model.Assess(t.Context(), []Document{doc}, Unit{}); err != nil ||
		calls.Load() != 2 || len(result) != len(Rules()) {
		t.Fatalf("报告脱敏后应完成逐件审核和终审，调用 %d，错误 %v", calls.Load(), err)
	}
}

// TestDeepSeekConfigEffort 用途 验证文件可设置官方四档思考程度并拒绝拼写错误。
// 参数 t 提供合成配置文本。
// 返回值 无。
func TestDeepSeekConfigEffort(t *testing.T) {
	for _, effort := range []string{"none", "low", "high", "max"} {
		config := `{"model":"deepseek-flash","reasoning_effort":"` + effort + `"}`
		value, err := readDeepSeekConfig(strings.NewReader(config))
		if err != nil || value.ReasoningEffort != effort || value.DocumentReasoningEffort != effort {
			t.Fatalf("合法参数 %s 被拒绝: %v", effort, err)
		}
	}
	if _, err := readDeepSeekConfig(strings.NewReader(`{"reasoning_effort":"highest"}`)); err == nil {
		t.Fatal("无效的思考程度被接受")
	}
	config, err := readDeepSeekConfig(strings.NewReader(`{"reasoning_effort":" Max "}`))
	if err != nil || config.ReasoningEffort != "max" {
		t.Fatalf("未兼容配置文件中的 Max 写法: %v", err)
	}
	if config.SummaryTimeoutSeconds != 0 {
		t.Fatalf("本地格式未指定终审单独时限，应沿用批次期限：%d", config.SummaryTimeoutSeconds)
	}
	config, err = readDeepSeekConfig(strings.NewReader(
		`{"reasoning_effort":"max","document_reasoning_effort":"low","summary_timeout_seconds":150}`))
	if err != nil || config.DocumentReasoningEffort != "low" || config.SummaryTimeoutSeconds != 150 {
		t.Fatalf("部署方显式指定的逐件档位及终审上限应保留：%+v，%v", config.DeepSeekConfig, err)
	}
}

// TestLoadDeepSeekFromEnvironment 验证没有本地配置文件时可使用部署提供的密钥。
// 参数 t 为隔离工作目录和预审客户端断言的测试上下文。
// 返回值 无。
func TestLoadDeepSeekFromEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	client, err := LoadDeepSeek("", "synthetic-deployment-test-key")
	if err != nil || client == nil || !reflect.DeepEqual(client.config, defaultDeepSeekConfig()) {
		t.Fatal("仅提供部署密钥时应使用默认参数")
	}
	client, err = LoadDeepSeek("", "")
	if err != nil || client != nil {
		t.Fatal("未配置部署密钥时应使用本地规则")
	}
}

// TestDeepSeekConfigPath 验证预审配置路径接受绝对路径并拒绝目录穿越和非 JSON 文件。
// 参数 t 提供合成路径用例。
// 返回值 无。
func TestDeepSeekConfigPath(t *testing.T) {
	for _, path := range []string{"config/filing-audit.deepseek.local.json",
		"/srv/grade-business/config/filing-audit.deepseek.local.json"} {
		if err := checkDeepSeekConfigPath(path); err != nil {
			t.Fatalf("合法配置路径 %s 被拒绝: %v", path, err)
		}
	}
	for _, path := range []string{"../secret.json", "config/../secret.json",
		`config\..\secret.json`, "config/filing-audit.toml", "/etc/passwd"} {
		if err := checkDeepSeekConfigPath(path); err == nil {
			t.Fatalf("不合规的配置路径 %s 被接受", path)
		}
	}
	if _, err := LoadDeepSeek("../config/filing-audit.deepseek.local.json", ""); err == nil {
		t.Fatal("LoadDeepSeek 接受了包含 .. 的配置路径")
	}
}

// TestSummaryReasoningOverride 用途 验证终审思考档位可按部署配置降低而不改变其他阶段。
func TestSummaryReasoningOverride(t *testing.T) {
	config, err := readDeepSeekConfig(strings.NewReader(
		`{"reasoning_effort":"max","document_reasoning_effort":"high","summary_reasoning_effort":"low"}`))
	if err != nil || config.SummaryReasoningEffort != "low" {
		t.Fatalf("终审档位应保留 low：%+v，%v", config.DeepSeekConfig, err)
	}
	model := newDeepSeek(config.DeepSeekConfig, "fixture-key")
	if got := model.reasoningForRules(SummarizingReview, []Rule{{ID: "protection_level"}}); got != "low" {
		t.Fatalf("终审应使用 low，实际 %s", got)
	}
}
