package aireview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPageSelection 用途：验证显式选页不会放大范围或默默接受重复页。
// 参数：t 为测试上下文。
// 返回值：无；选页边界偏差时失败。
func TestPageSelection(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		valid     bool
	}{
		{"1", "1", true}, {"3,1-2,7", "1-3,7", true}, {"1-3,3", "", false}, {"0", "", false}, {"3-1", "", false}, {"1-100000", "", false}, {"1;curl evil", "", false}, {"", "", false}, {"100001", "", false},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			_, got, err := ParsePages(tc.raw, 100)
			if (err == nil) != tc.valid || got != tc.want {
				t.Fatalf("got=%q err=%v", got, err)
			}
		})
	}
}

func fixtureResult(t *testing.T, j Job, publication string) map[string]any {
	t.Helper()
	run := "synthetic-formal-run"
	return map[string]any{
		"schema_version": "lp-final-review-result-1", "fixture_kind": "SYNTHETIC", "run_id": run, "status": "COMPLETED_WITH_GAPS",
		"identity":        map[string]any{"tenant_id": tenantID, "source_sha256": j.SourceSHA256, "report_id": j.SourceSHA256, "publication_sha256": publication},
		"intake_identity": map[string]any{"publication_contract": "dbdp-parsed-report-29", "source_sha256": j.SourceSHA256, "publication_sha256": publication, "tenant_id": tenantID, "access_scope": scopeFor(j)},
		"evidence_index":  map[string]any{"access_scope": scopeFor(j), "anchors": []any{map[string]any{"id": "source-1", "source_kind": "REPORT_OBSERVATION", "source_sha256": j.SourceSHA256, "page_no_1based": 1, "quote": "合成原文 <script>不执行</script>", "localization": "PAGE", "revision": "synthetic"}}},
		"checks":          []any{map[string]any{"instance_id": "instance-1", "run_id": run, "rule_id": "SYNTHETIC-RULE", "result": "FINDING", "source_refs": []string{"source-1"}, "finding_ids": []string{"finding-1"}, "counter_evidence_refs": []string{}}},
		"findings":        []any{map[string]any{"finding_id": "finding-1", "run_id": run, "instance_id": "instance-1", "title": "合成算术矛盾", "priority": "P1", "kind": "REPORT_QUALITY", "source_refs": []string{"source-1"}, "counter_evidence_refs": []string{}}},
		"metrics":         map[string]any{"execution_mode": "OFFLINE_DETERMINISTIC", "actual_network_calls": 0, "result_counts": map[string]int{"FINDING": 1}},
		"coverage":        map[string]int{"planned_checks": 1, "terminal_checks": 1}, "versions": map[string]string{"rulepack_sha256": strings.Repeat("b", 64)}, "limitations": []string{"合成适配测试，不是真实审核"},
	}
}

// TestResultArchiveProjection 用途：验证归档摘要、平台全部证据查询字段与读取上限。
// 参数：t 为测试上下文。
// 返回值：无，缺失查询字段、摘要变更或超限结果获准时失败。
func TestResultArchiveProjection(t *testing.T) {
	job := Job{ReportID: "00000000-0000-0000-0000-000000000001", SourceSHA256: strings.Repeat("a", 64), Pages: "1", Mode: "DETERMINISTIC"}
	publication := strings.Repeat("c", 64)
	fixture := fixtureResult(t, job, publication)
	fixture["evidence_requests"] = []any{map[string]any{"id": "只保留在原始归档中"}}
	fixture["gaps"] = []any{map[string]any{"id": "页面待核"}}
	fixture["model_requests"] = []any{map[string]any{"profile_blocked": true}}
	archive, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	projection, digest, err := readResultProjection(t.Context(), strings.NewReader(string(archive)), int64(len(archive)))
	if err != nil || digest != hashBytes(archive) {
		t.Fatal("无法核对归档原始字节", err)
	}
	if _, err := ValidateResult(projection, job, publication); err != nil {
		t.Fatal(err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(projection, &stored); err != nil {
		t.Fatal(err)
	}
	delete(fixture, "evidence_requests")
	if len(stored) != len(fixture) {
		t.Fatalf("平台字段个数不符：%d != %d", len(stored), len(fixture))
	}
	for field, value := range fixture {
		want, _ := json.Marshal(value)
		if string(stored[field]) != string(want) {
			t.Fatalf("平台查询字段 %s 发生变化", field)
		}
	}
	if _, _, err := readResultProjection(t.Context(), strings.NewReader(string(archive)), int64(len(archive)-1)); err == nil {
		t.Fatal("接受超限归档")
	}
	if _, _, err := readResultProjection(t.Context(), strings.NewReader(string(archive)+" {}"), maxResultArchiveBytes); err == nil {
		t.Fatal("接受多余 JSON")
	}
}

// TestResultIdentity 用途：拒收跨报告、伪造引用和范围越界的最终结果。
// 参数：t 为测试上下文。
// 返回值：无；原件、模式、账本或来源绑定失守时失败。
func TestResultIdentity(t *testing.T) {
	job := Job{ReportID: "00000000-0000-0000-0000-000000000001", SourceSHA256: strings.Repeat("a", 64), Pages: "1", Mode: "DETERMINISTIC"}
	pub := strings.Repeat("c", 64)
	tests := []struct {
		name   string
		change func(map[string]any)
	}{
		{"原件错配", func(d map[string]any) { d["identity"].(map[string]any)["source_sha256"] = strings.Repeat("d", 64) }},
		{"权限域错配", func(d map[string]any) { d["intake_identity"].(map[string]any)["access_scope"] = "another-report" }},
		{"未采用正式发布", func(d map[string]any) { d["intake_identity"].(map[string]any)["publication_contract"] = "legacy" }},
		{"未知来源", func(d map[string]any) { d["checks"].([]any)[0].(map[string]any)["source_refs"] = []string{"missing"} }},
		{"反证来源错误", func(d map[string]any) {
			d["findings"].([]any)[0].(map[string]any)["counter_evidence_refs"] = []string{"missing"}
		}},
		{"跨页范围", func(d map[string]any) {
			d["evidence_index"].(map[string]any)["anchors"].([]any)[0].(map[string]any)["page_no_1based"] = 2
		}},
		{"跨运行发现", func(d map[string]any) { d["findings"].([]any)[0].(map[string]any)["run_id"] = "another-run" }},
		{"未完成结果", func(d map[string]any) { d["status"] = "CANCELLED" }},
	}
	good, _ := json.Marshal(fixtureResult(t, job, pub))
	if status, err := ValidateResult(good, job, pub); err != nil || status != "COMPLETED_WITH_GAPS" {
		t.Fatalf("%s %v", status, err)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := fixtureResult(t, job, pub)
			tc.change(doc)
			raw, _ := json.Marshal(doc)
			if _, err := ValidateResult(raw, job, pub); err == nil {
				t.Fatal("坏结果被接受")
			}
		})
	}
	if _, err := ValidateResult(good, Job{ReportID: job.ReportID, SourceSHA256: job.SourceSHA256, Pages: "1", Mode: "AI"}, pub); err == nil {
		t.Fatal("离线结果冒充 AI 执行")
	}
	for _, mode := range []string{modeSemantic, modeFull} {
		modelJob := job
		modelJob.Mode = mode
		if _, err := ValidateResult(good, modelJob, pub); err == nil {
			t.Fatalf("离线结果冒充模型审核 %s", mode)
		}
		model := fixtureResult(t, modelJob, pub)
		model["metrics"].(map[string]any)["execution_mode"] = "AUTHORIZED_REAL_MODEL_REVIEW"
		raw, _ := json.Marshal(model)
		if _, err := ValidateResult(raw, modelJob, pub); err != nil {
			t.Fatalf("模型结果被拒绝 %s: %v", mode, err)
		}
	}
}

// TestReviewModeCapabilities 验证模式按实际部署的解析模型与审核模型开放。
func TestReviewModeCapabilities(t *testing.T) {
	for _, test := range []struct {
		parser, reviewer string
		want             []string
	}{
		{"", "", []string{modeDeterministic}},
		{"parser.env", "", []string{modeDeterministic}},
		{"", "reviewer.env", []string{modeDeterministic, modeSemantic}},
		{"parser.env", "reviewer.env", []string{modeDeterministic, modeSemantic, modeFull}},
	} {
		engine := CLIEngine{config: CLIConfig{ParserModelEnv: test.parser, ReviewerModelEnv: test.reviewer}}
		if got := engine.Capabilities().Modes; !slices.Equal(got, test.want) {
			t.Fatalf("能力 = %v，期望 %v", got, test.want)
		}
	}
}

func writeProgram(t *testing.T, code string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program.py")
	if err := os.WriteFile(path, []byte("#!/usr/bin/env python3\n"+code), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestCommandBoundary 用途：验证子进程凭据隔离、输出限额与取消。
// 参数：t 为测试上下文；所有程序均在临时目录内生成且只处理合成内容。
// 返回值：无；泄露平台凭据、无界输出或取消失效时失败。
func TestCommandBoundary(t *testing.T) {
	t.Setenv("GRADE_BUSINESS_DSN", "synthetic-private-dsn")
	t.Setenv("DEEPSEEK_API_KEY", "synthetic-private-key")
	t.Setenv("REVIEW_MODEL_API_KEY", "synthetic-private-key")
	t.Run("不继承平台凭据", func(t *testing.T) {
		dir := t.TempDir()
		program := writeProgram(t, "import os,json\nprint(json.dumps({k: k in os.environ for k in ['GRADE_BUSINESS_DSN','DEEPSEEK_API_KEY','REVIEW_MODEL_API_KEY']}))\n")
		out := filepath.Join(dir, "out.json")
		if err := runCommand(t.Context(), program, nil, out, filepath.Join(dir, "log"), 1024); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(out)
		var values map[string]bool
		if json.Unmarshal(raw, &values) != nil {
			t.Fatal("无效测试输出")
		}
		for key, value := range values {
			if value {
				t.Fatalf("泄露 %s", key)
			}
		}
	})
	t.Run("输出有界", func(t *testing.T) {
		dir := t.TempDir()
		program := writeProgram(t, "print('x'*10000)\n")
		if err := runCommand(t.Context(), program, nil, filepath.Join(dir, "out"), filepath.Join(dir, "log"), 32); err == nil {
			t.Fatal("未拒绝超限输出")
		}
	})
	t.Run("取消停止子进程", func(t *testing.T) {
		dir := t.TempDir()
		program := writeProgram(t, "import time\ntime.sleep(30)\n")
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		if err := runCommand(ctx, program, nil, filepath.Join(dir, "out"), filepath.Join(dir, "log"), 1024); err == nil || time.Since(start) > 4*time.Second {
			t.Fatalf("取消失败 %v", err)
		}
	})
}

// TestDisabledAndFilters 用途：验证未部署模式可查询能力，筛选不能成为 SQL 或执行路径。
// 参数：t 为测试上下文。
// 返回值：无；不合法状态、越界分页或未配置模式未拒绝时失败。
func TestDisabledAndFilters(t *testing.T) {
	if service, err := New(nil, nil, nil, ""); err != nil || service == nil {
		t.Fatal("禁用模式应允许路由初始化")
	}
	for _, raw := range []string{"limit=0", "offset=-1", "q=a&q=b", "actor=admin", "result=PASS", "priority=P4"} {
		if _, err := collectionFilters(raw, false); err == nil {
			t.Fatalf("错误筛选未拒绝 %s", raw)
		}
	}
	if _, err := collectionFilters("priority=P1&kind=REPORT_QUALITY&q=%E5%90%88%E6%88%90", true); err != nil {
		t.Fatal(err)
	}
}

// TestValidateMinerURoute 用途：验证审核配置只能授权主服务器预处理后交给 GPU 初读。
// 参数：t 为合成配置测试上下文。
// 返回值：无；本地降级、跳过去水印或明文跨主机配置被接受时失败。
func TestValidateMinerURoute(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gpu.token"), []byte("synthetic-test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, endpoint, token, watermark string
		preprocess, preflight, valid     bool
	}{
		{"本机隧道", "http://127.0.0.1:18447", "gpu.token", "rust", true, true, true},
		{"GPU TLS 地址", "https://gpu.example.invalid", "gpu.token", "rust", true, true, true},
		{"本地回退", "", "gpu.token", "rust", true, true, false},
		{"明文远端", "http://gpu.example.invalid", "gpu.token", "rust", true, true, false},
		{"跳过水印", "http://127.0.0.1:18447", "gpu.token", "off", true, true, false},
		{"未在主服务器预处理", "http://127.0.0.1:18447", "gpu.token", "rust", false, true, false},
		{"未使用计划交接", "http://127.0.0.1:18447", "gpu.token", "rust", true, false, false},
		{"鉴权文件缺失", "http://127.0.0.1:18447", "missing.token", "rust", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mineru.json")
			token := filepath.Join(dir, tc.token)
			config, err := json.Marshal(map[string]any{
				"remote_url": tc.endpoint, "remote_token_file": token,
				"remote_preprocess_locally": tc.preprocess, "remote_preflight_locally": tc.preflight,
				"watermark": map[string]string{"mode": tc.watermark},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, config, 0600); err != nil {
				t.Fatal(err)
			}
			if err := validateMinerURoute(path); (err == nil) != tc.valid {
				t.Fatalf("配置验入结果不符：%v", err)
			}
		})
	}
}
