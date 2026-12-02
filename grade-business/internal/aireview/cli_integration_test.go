package aireview

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestFormalReviewerCLI 用途：用合成 Parser 发布和正式 Reviewer CLI 验证运行器实际参数与最终结果。
// 参数：t 为测试上下文；GRADE_AI_REVIEW_TEST_CLI 必须显式指向本地构建的 Reviewer。
// 返回值：无；CLI、身份校验或重审工件异常时失败；不调用真实 MinerU 或模型服务。
func TestFormalReviewerCLI(t *testing.T) {
	realCLI := os.Getenv("GRADE_AI_REVIEW_TEST_CLI")
	if realCLI == "" {
		t.Skip("需要显式构建的 GRADE_AI_REVIEW_TEST_CLI；本测试不下载执行器")
	}
	base := t.TempDir()
	source := []byte("SYNTHETIC ORIGINAL FOR M8 CLI INTEGRATION ONLY")
	sha := hashBytes(source)
	count := func(n int) map[string]any { return map[string]any{"value": n, "printed": fmt.Sprint(n)} }
	location := map[string]any{"pages": []any{map[string]any{"physical_page": 1, "document_sha256": sha}}}
	publication := map[string]any{
		"contract":   "dbdp-parsed-report-31",
		"document":   map[string]any{"id": "sha256:" + sha, "sha256": sha, "page_count": 1, "read_pages": []int{1}, "observation_revision": strings.Repeat("a", 64), "observed_pages": []any{map[string]any{"physical_page": 1, "reading": "OBSERVED"}}},
		"template":   map[string]any{"id": "TemplatePack2025", "version": "2.21.2", "source_sha256": "33165f9b63649c27e67131f642f68e76cca7408e217b1955640150fe5db0f87e", "index_sha256": "5d3d280fafc0b83c96fdf4a1568274d8636e3a4b683e3b833dae1e421f271e6f", "publication": "SOURCE_RECEIVED_UNVERIFIED_PUBLICATION"},
		"evaluation": map[string]any{"section": map[string]any{"processing": "PARTIAL", "location": location}, "by_category": []any{map[string]any{"record": map[string]any{"id": "synthetic-grade-row", "location": location}, "total": count(5), "compliant": count(3), "partial": count(2), "noncompliant": count(1), "not_applicable": count(0)}}},
	}
	raw, _ := json.Marshal(publication)
	fixture := filepath.Join(base, "synthetic-publication.json")
	if err := os.WriteFile(fixture, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Parser 测试替身只输出固定合成发布，不能被误认为执行了正式解析。
	fixtureJSON, _ := json.Marshal(fixture)
	parser := writeProgram(t, "import sys\nassert sys.argv[1] == 'parse'\nassert '-multimodal=false' in sys.argv or '-model-env' in sys.argv\nassert sys.argv[sys.argv.index('-pages')+1] == '1'\nassert sys.argv[sys.argv.index('-model-calls')+1] == ('1' if '-model-env' in sys.argv else '-1')\nprint(open("+string(fixtureJSON)+").read())\n")
	cliJSON, _ := json.Marshal(realCLI)
	reviewer := writeProgram(t, "import os,sys\nargs=sys.argv[1:]\nif args[0]=='review-facts': args += ['--fixture-kind','SYNTHETIC']\nos.execv("+string(cliJSON)+",["+string(cliJSON)+"]+args)\n")
	mineru, config := filepath.Join(base, "mineru.json"), filepath.Join(base, "reviewer.json")
	for path, contents := range map[string]string{
		mineru:                                 `{"remote_url":"http://127.0.0.1:1","remote_token_file":"synthetic.token","remote_preprocess_locally":true,"remote_preflight_locally":true,"watermark":{"mode":"rust"}}`,
		config:                                 "{}",
		filepath.Join(base, "synthetic.token"): "synthetic-test-token",
	} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	engineConfig := filepath.Join(base, "engine.json")
	encoded, _ := json.Marshal(CLIConfig{ParserBinary: parser, ParserContract: "dbdp-parsed-report-31", ReviewerBinary: reviewer, MinerUConfig: mineru, ReviewerConfig: config, ProcessingNotice: "合成发布＋真实 Reviewer CLI，无外部请求", TimeoutSeconds: 60, MaxPages: 10, ParserCalls: -1, ReviewCalls: 0, MaxTokens: 0})
	if err := os.WriteFile(engineConfig, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	engine, err := LoadEngine(engineConfig)
	if err != nil {
		t.Fatal(err)
	}
	if hasMode(engine.Capabilities().Modes, "AI") {
		t.Fatal("没有模型配置却启用 AI")
	}
	job := Job{ID: "00000000-0000-0000-0000-000000000001", ReportID: "00000000-0000-0000-0000-000000000002", SourceSHA256: sha, Pages: "1", Mode: "DETERMINISTIC"}
	execute := func(id string, parent Input) Output {
		t.Helper()
		dir := filepath.Join(base, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "original.pdf"), source, 0600); err != nil {
			t.Fatal(err)
		}
		var stages []string
		out, err := engine.Execute(t.Context(), Input{Job: job, Directory: dir, ParentDirectory: parent.ParentDirectory, ParentSHA256: parent.ParentSHA256}, func(s string) error { stages = append(stages, s); return nil })
		if err != nil {
			parserLog, _ := os.ReadFile(filepath.Join(dir, "parser.log"))
			log, _ := os.ReadFile(filepath.Join(dir, "reviewer.log"))
			verification, _ := os.ReadFile(filepath.Join(dir, "verification.log"))
			t.Fatalf("正式 CLI 回环失败 %v\nParser: %s\nReviewer: %s\n验证: %s", err, parserLog, log, verification)
		}
		if strings.Join(stages, ",") != "PARSING,REVIEWING,VALIDATING" {
			t.Fatal(stages)
		}
		runConfig, err := os.ReadFile(filepath.Join(dir, "review-config.json"))
		var limits struct {
			Calls  *int `json:"max_model_calls"`
			Tokens *int `json:"max_total_tokens"`
		}
		calls, tokens := 0, 0
		if job.Mode == modeFull {
			calls, tokens = 4, 1000000
		}
		if err != nil || json.Unmarshal(runConfig, &limits) != nil || limits.Calls == nil || limits.Tokens == nil ||
			*limits.Calls != calls || *limits.Tokens != tokens {
			t.Fatalf("运行预算没有传给审核器：%v", err)
		}
		var final map[string]any
		if json.Unmarshal(out.Result, &final) != nil || final["fixture_kind"] != "SYNTHETIC" || final["status"] != "COMPLETED_WITH_GAPS" {
			t.Fatal("合成运行身份丢失")
		}
		if len(final["findings"].([]any)) == 0 || (job.Mode == "DETERMINISTIC" && final["metrics"].(map[string]any)["actual_network_calls"].(float64) != 0) {
			t.Fatal("算术发现缺失或发生网络调用")
		}
		return out
	}
	first := execute("first", Input{})
	var view pageView
	if err := projectPageItems(first.Result, job, &view, nil); err != nil {
		t.Fatal(err)
	}
	located := false
	for _, item := range view.Items {
		if item.Type == "FINDING" && item.Primary != nil && *item.Primary == 1 && len(item.Pages) == 1 && item.Pages[0] == 1 {
			located = true
			break
		}
	}
	if !located {
		t.Fatal("正式审核器的合成算术发现没有投影到原件第 1 页")
	}
	firstArchive, err := os.ReadFile(filepath.Join(base, "first", "result", "final-result.json"))
	if err != nil || first.archiveSHA256 != hashBytes(firstArchive) {
		t.Fatal("复审身份未绑定完整原始归档", err)
	}
	execute("second", Input{ParentDirectory: filepath.Join(base, "first"), ParentSHA256: first.archiveSHA256})

	var deny atomic.Bool
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if deny.Load() {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":{"code":"InsufficientQuota"}}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer SYNTHETIC_KEY" {
			t.Error("未使用本次显式模型配置")
		}
		var req map[string]any
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("请求不是 JSON")
			http.Error(w, "bad", 400)
			return
		}
		if req["tools"] != nil {
			t.Error("报告审核获得了工具")
		}
		messages, ok := req["messages"].([]any)
		if !ok || len(messages) < 2 {
			http.Error(w, "messages", 400)
			return
		}
		var payload map[string]any
		content, _ := messages[1].(map[string]any)["content"].(string)
		if json.Unmarshal([]byte(content), &payload) != nil {
			http.Error(w, "payload", 400)
			return
		}
		bundle, _ := payload["evidence_bundle"].(map[string]any)
		facts, _ := bundle["adopted_facts"].([]any)
		sources, _ := bundle["sources"].([]any)
		if len(facts) == 0 || len(sources) == 0 {
			http.Error(w, "facts", 400)
			return
		}
		fact := facts[0].(map[string]any)
		for _, value := range facts {
			candidate := value.(map[string]any)
			if candidate["record_id"] == bundle["record_id"] && candidate["role"] == "evaluation_description" {
				fact = candidate
				break
			}
		}
		refs, _ := fact["source_refs"].([]any)
		if len(refs) == 0 {
			http.Error(w, "refs", 400)
			return
		}
		ref := refs[0].(string)
		var source map[string]any
		for _, v := range sources {
			a := v.(map[string]any)
			if a["id"] == ref {
				source = a
			}
		}
		if source == nil {
			http.Error(w, "source", 400)
			return
		}
		checks := []any{}
		for _, v := range payload["instances"].([]any) {
			i := v.(map[string]any)
			checks = append(checks, map[string]any{"instance_id": i["instance_id"], "rule_id": i["rule_id"], "rule_version": i["rule_version"], "scope": i["scope"], "basis_mode": i["basis_mode"], "result": "NO_FINDING", "observed": "合成限定观察", "expected": "只采用交付事实", "reason": "本地协议回环，不是实报结论", "support_refs": []any{ref}, "counter_evidence_refs": []any{}, "missing_facts": []any{}, "limitations": []any{"SYNTHETIC_PROTOCOL_ONLY"}, "suggestion": "UNKNOWN", "proposed_report_label": nil, "problem_type": "REPORT_QUALITY", "fact_ids": []any{fact["fact_id"]}, "basis_ids": []any{}, "evidence": []any{map[string]any{"source_id": ref, "quote": source["quote"], "revision": source["revision"]}}, "exceptions_checked": []any{map[string]any{"kind": "RELEVANT_EXCEPTIONS", "status": "CHECKED", "reason": "只核对合成输入给定例外", "source_refs": []any{ref}}}})
		}
		answer, _ := json.Marshal(map[string]any{"schema_version": "lp-evidence-output-1", "request_id": payload["request_id"], "checks": checks})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(answer)}, "finish_reason": "stop"}}, "usage": map[string]any{"total_tokens": 17}})
	}))
	defer server.Close()
	publication["objects"] = []any{map[string]any{"id": "owner-a", "name": "合成设备", "location": location}}
	publication["item_records"] = map[string]any{"section": map[string]any{"processing": "PARTIAL", "location": location}, "records": []any{map[string]any{"record": map[string]any{"id": "synthetic-D-1", "location": location, "statement_context": map[string]any{"subject": "合成被测系统", "purpose": "REPORTED", "period": "CURRENT"}, "scope": map[string]any{"objects": []any{"owner-a"}, "requirements": map[string]any{"kind": "GENERAL", "level": "3"}}}, "item": "合成子要求", "description": "本对象已启用复杂度，最小长度12位", "conformance": map[string]any{"code": "COMPLIANT", "printed": "符合"}}}}
	raw, _ = json.Marshal(publication)
	if err := os.WriteFile(fixture, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"max_semantic_groups":1,"model":{"technical_retries":0,"schema_repair_retries":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	modelEnv, parserEnv := filepath.Join(base, "synthetic-model.env"), filepath.Join(base, "synthetic-parser.env")
	if err := os.WriteFile(modelEnv, []byte("REVIEW_MODEL_URL="+server.URL+"\nREVIEW_MODEL_NAME=SYNTHETIC_PROTOCOL_MODEL\nREVIEW_MODEL_API_KEY=SYNTHETIC_KEY\nREVIEW_MODEL_AUTHORIZED=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parserEnv, []byte("VLM_BASE_URL="+server.URL+"\nVLM_API_KEY=SYNTHETIC_KEY\n"), 0600); err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(CLIConfig{ParserBinary: parser, ParserContract: "dbdp-parsed-report-31", ReviewerBinary: reviewer, MinerUConfig: mineru, ReviewerConfig: config, ParserModelEnv: parserEnv, ReviewerModelEnv: modelEnv, ProcessingNotice: "仅本地合成协议回环", TimeoutSeconds: 60, MaxPages: 10, ParserCalls: 1, ReviewCalls: 4, MaxTokens: 1000000})
	if err := os.WriteFile(engineConfig, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	engine, err = LoadEngine(engineConfig)
	if err != nil {
		t.Fatal(err)
	}
	job.Mode = "AI"
	ai := execute("ai-loopback", Input{})
	var doc map[string]any
	_ = json.Unmarshal(ai.Result, &doc)
	semantic, _ := doc["metrics"].(map[string]any)["semantic_review"].(map[string]any)
	if calls.Load() == 0 || semantic["validated"].(float64) == 0 {
		var reasons []any
		for _, value := range doc["checks"].([]any) {
			if audit, ok := value.(map[string]any)["semantic_audit"].(map[string]any); ok {
				reasons = append(reasons, audit["error_code"])
			}
		}
		t.Fatalf("没有已校验的模型回环 %v，校验原因 %v", semantic, reasons)
	}
	deny.Store(true)
	denied := execute("ai-denied", Input{})
	var refusal struct {
		Requests []struct {
			Blocked bool `json:"profile_blocked"`
		} `json:"model_requests"`
	}
	if json.Unmarshal(denied.Result, &refusal) != nil {
		t.Fatal("拒绝回执格式异常")
	}
	blocked := false
	for _, request := range refusal.Requests {
		blocked = blocked || request.Blocked
	}
	if !blocked {
		t.Fatal("权限额度拒绝未记录封锁回执")
	}
	// 配置被替换后不得继续使用旧执行身份。
	if err := os.WriteFile(config, []byte("{\"max_model_calls\":2}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := engine.unchanged(); err == nil {
		t.Fatal("依赖变化未失效")
	}
}

// TestPrivateRootAndStrictConfig 用途：拒绝公开任务目录和多段配置，防止静默采用含糊输入。
// 参数：t 为测试上下文。
// 返回值：无；权限或配置边界未拒绝时失败。
func TestPrivateRootAndStrictConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(nil, nil, nil, dir); err == nil {
		t.Fatal("公开目录被接受")
	}
	config := filepath.Join(dir, "multiple.json")
	if err := os.WriteFile(config, []byte("{} {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEngine(config); err == nil {
		t.Fatal("多段 JSON 被接受")
	}
}
