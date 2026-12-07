package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestTerminalSummaryPreservesDistinctFindings 用途 验证共享原文的独立事项各自发布，同一回执重复投递幂等。
// 参数 t 为隔离终审模型和真实原文验证测试上下文。
// 返回值 无。
func TestTerminalSummaryPreservesDistinctFindings(t *testing.T) {
	formSource := terminalTestSource("form", form, "实际应急值班人员：甲某")
	reportSource := terminalTestSource("report", report, "实际应急值班人员：乙某")
	first := map[string]any{"findingId": "conflict", "kind": "cross_defect",
		"field": "duty", "subject": "测试系统", "place": "应急值班",
		"text": "两份材料的应急值班人员不一致。", "evidence": []aiCitation{{SourceID: "form"}, {SourceID: "report"}}}
	second := map[string]any{"findingId": "assignment", "kind": "defect",
		"field": "duty", "subject": "测试系统", "place": "应急值班",
		"text": "定级报告未说明值班人员交接责任。", "evidence": []aiCitation{{SourceID: "report"}}}
	third := map[string]any{"findingId": "assignment", "kind": "defect",
		"field": "duty", "subject": "测试系统", "place": "应急值班",
		"text": "定级报告未说明值班人员上报责任。", "evidence": []aiCitation{{SourceID: "report"}}}
	pending := map[string]any{"findingId": "emergency", "kind": "pending",
		"field": "duty", "subject": "测试系统", "place": "应急值班",
		"text": "应急值班安排是否已生效仍待核。", "evidence": []aiCitation{{SourceID: "report"}}}
	model := terminalTestModel(t, func(w http.ResponseWriter, _ *http.Request) {
		writeTerminalTestItems(t, w, []map[string]any{{
			"ruleId": "responsible_entity", "status": "fail", "message": "应急值班情况存在问题。",
			"evidence": []aiCitation{{SourceID: "form"}, {SourceID: "report"}},
			"findings": []any{first, first, second, third, pending},
		}})
	})
	checks, err := model.requestSummary(t.Context(), nil, []preparedSource{formSource, reportSource},
		[]Rule{{ID: "responsible_entity"}}, nil, Unit{}, nil)
	if err != nil || len(checks) != 1 || checks[0].Status != "fail" || len(checks[0].findings) != 4 {
		t.Fatalf("需要保留三条不同缺陷和一条待核事项：%+v，%v", checks, err)
	}
	cross := checks[0].findings[0]
	if cross.Kind != "cross_defect" || len(cross.Evidence) != 2 ||
		cross.Evidence[0].Quote != "实际应急值班人员：甲某" || cross.Evidence[1].Quote != "实际应急值班人员：乙某" {
		t.Fatalf("跨材料缺陷应保留双方原文：%+v", cross)
	}
	issued := AuditIssues(checks, nil)
	if len(issued) != 4 {
		t.Fatalf("发布应保留已证实缺陷和独立待核：%+v", issued)
	}
	checks[0].findings = preservePendingFieldIssues(checks[0])
	afterLocalMerge := AuditIssues(checks, nil)
	if !slices.EqualFunc(issued, afterLocalMerge, func(a, b Issue) bool {
		return a.ID == b.ID && a.Status == b.Status
	}) {
		t.Fatalf("本地规则归并前后须沿用每条事项身份：%+v，%+v", issued, afterLocalMerge)
	}
}

// TestTerminalSummaryRecoversOnlyRulesWithInvalidReferences 用途 验证未知、越界和缺项不会覆盖已核验规则。
// 参数 t 为本地 HTTP 模型与当前真实证据表的测试上下文。
// 返回值 无。
func TestTerminalSummaryRecoversOnlyRulesWithInvalidReferences(t *testing.T) {
	source := terminalTestSource("report", report, "报告明确列出应急管理职责。")
	wrongRole := terminalTestSource("data", report, "业务数据保存在交换区。")
	wrongRole.Prompt.RuleID = "carried_data"
	var calls atomic.Int32
	model := terminalTestModel(t, func(w http.ResponseWriter, r *http.Request) {
		input := readSummaryRepairInput(t, r)
		call := calls.Add(1)
		if call == 1 {
			writeTerminalTestItems(t, w, []map[string]any{
				{"ruleId": "responsible_entity", "status": "pass", "message": "已明确职责。",
					"evidence": []aiCitation{{SourceID: "report"}, {SourceID: "missing"}}},
				{"ruleId": "assets", "status": "manual", "message": "应急隔离设备位置待核。",
					"evidence": []aiCitation{{SourceID: "data"}}},
				{"ruleId": "business_description", "status": "manual", "message": "服务对象待核。"},
			})
			return
		}
		var items []map[string]any
		for _, rule := range input.Rules {
			switch rule.ID {
			case "responsible_entity":
				items = append(items, map[string]any{"ruleId": rule.ID, "status": "pass",
					"message": "已明确职责。", "evidence": []aiCitation{{SourceID: "report", Quote: "应急管理职责"}}})
			case "assets", "carried_data":
				items = append(items, map[string]any{"ruleId": rule.ID, "status": "manual", "message": "实际范围待核。"})
			default:
				t.Errorf("已核验规则被重新发送：%s", rule.ID)
			}
		}
		writeTerminalTestItems(t, w, items)
	})
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool {
		return !slices.Contains([]string{"responsible_entity", "assets", "business_description", "carried_data"}, rule.ID)
	})
	checks, err := model.requestSummary(t.Context(), nil, []preparedSource{source, wrongRole},
		rules, nil, Unit{}, nil)
	if err != nil || len(checks) != 4 || calls.Load() < 2 {
		t.Fatalf("应仅续审未知来源、越界来源和缺项：%+v，%v，共 %d 次请求", checks, err, calls.Load())
	}
	for _, check := range checks {
		switch check.RuleID {
		case "responsible_entity":
			if check.Status != "pass" || len(check.Evidence) != 1 || check.Evidence[0].Quote != "应急管理职责" {
				t.Fatalf("旧协议的逐字引证应通过当前验证：%+v", check)
			}
		case "assets":
			if check.Message != "实际范围待核。" || len(check.Evidence) != 0 {
				t.Fatalf("其他规则原文不得用于证明本项：%+v", check)
			}
		}
	}
}

// terminalTestSource 用途 构造当前终审请求内一个可逐字核实且职责明确的原文。
// 参数 id、kind、quote 分别为来源编号、原件类别和合成摘录。
// 返回值 附原件身份与可引用位置的终审来源。
func terminalTestSource(id, kind, quote string) preparedSource {
	return preparedSource{
		Prompt: promptSource{ID: id, Category: kind, File: id + ".docx",
			Location: "第 3 段", Text: quote, RuleID: "responsible_entity"},
		Ref: Evidence{AttachmentID: id, FileName: id + ".docx", Location: "第 3 段", Quote: quote},
	}
}

// terminalTestModel 用途 通过终审实际请求入口连接测试 HTTP 服务并启用紧凑引用。
// 参数 t、handle 分别为测试上下文与该测试的模型响应。
// 返回值 仅连接已注册本地替身的终审客户端。
func terminalTestModel(t *testing.T, handle http.HandlerFunc) *DeepSeek {
	t.Helper()
	config := defaultDeepSeekConfig()
	if err := json.Unmarshal([]byte(`{"optimize_terminal_summary":true}`), &config); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handle)
	t.Cleanup(server.Close)
	model := newDeepSeek(config, "test-only")
	model.endpoint = server.URL
	return model
}

// writeTerminalTestItems 用途 写入通过常规模型 HTTP 响应解析的终审事项。
// 参数 t、w、items 分别为测试上下文、响应设备和合成模型事项。
// 返回值 无。
func writeTerminalTestItems(t *testing.T, w http.ResponseWriter, items any) {
	t.Helper()
	content, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Error(err)
		return
	}
	if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"finish_reason": "stop", "message": map[string]string{"content": string(content)},
	}}}); err != nil {
		t.Error(err)
	}
}

// TestTerminalSummaryKeepsIndependentDateObligations 用途 验证已配对日期与未结清的独立日期义务分别处理。
// 参数 t 为两份可配对主材料及独立待核的合成测试上下文。
// 返回值 无。
func TestTerminalSummaryKeepsIndependentDateObligations(t *testing.T) {
	for _, priorPending := range []bool{false, true} {
		name := map[bool]string{false: "原文可确定", true: "独立日期事项待核"}[priorPending]
		t.Run(name, func(t *testing.T) {
			files := summaryFindingFixtures()
			files[0].doc.Lines[2].Text = "填表日期：2026年10月22日"
			files[0].doc.Lines = append(files[0].doc.Lines,
				Line{Text: "投入运行日期：2024年4月2日", Location: "表二 08"})
			files[1].doc.Lines = append(files[1].doc.Lines,
				Line{Text: "定级时间：2026年10月22日", Location: "报告定级时间"},
				Line{Text: "投入运行日期：2024年4月2日", Location: "报告投入运行日期"})
			if priorPending {
				files[1].checks = append(files[1].checks, Result{RuleID: "classification_date", Status: "manual",
					Message: "签发时间的角色待核。", findings: []reviewFinding{
						{Kind: "pending", Field: "report_issue_date_role", Text: "签发时间的角色待核。"},
					}})
			}
			var dateCalls, semanticCalls atomic.Int32
			model := terminalTestModel(t, func(w http.ResponseWriter, r *http.Request) {
				input := readSummaryRepairInput(t, r)
				var items []map[string]any
				for _, rule := range input.Rules {
					switch rule.ID {
					case "classification_date":
						dateCalls.Add(1)
					case "assets", "carried_data", "protection_level", "responsible_person":
						semanticCalls.Add(1)
					}
					items = append(items, map[string]any{"ruleId": rule.ID, "status": "manual", "message": "独立事项待核。"})
				}
				writeTerminalTestItems(t, w, items)
			})
			results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
			if err != nil || len(results) != len(Rules()) || semanticCalls.Load() != 4 {
				t.Fatalf("终审应继续核对资产、数据、定级论证及职责：%v，语义项 %d", err, semanticCalls.Load())
			}
			dates := filingRuleResult(t, results, "classification_date")
			if priorPending {
				if dateCalls.Load() != 1 || dates.Status != "manual" ||
					!slices.ContainsFunc(dates.findings, func(finding reviewFinding) bool {
						return finding.Field == "report_issue_date_role"
					}) {
					t.Fatalf("应继续核对独立日期事项：%+v，请求数 %d", dates, dateCalls.Load())
				}
			} else if dateCalls.Load() != 0 || dates.Status != "pass" || len(dates.Evidence) < 4 {
				t.Fatalf("明确日期由本地完成并保留双边出处：%+v，请求数 %d", dates, dateCalls.Load())
			}
		})
	}
}

// TestTerminalSummaryRequiresCompleteStatusAndPairedEvidence 用途 拦截丢失一侧的比对和以通过掩盖待核的结果。
// 参数 t 为可定位原文与逐项终审校验的测试上下文。
// 返回值 无。
func TestTerminalSummaryRequiresCompleteStatusAndPairedEvidence(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.OptimizeTerminalSummary = true
	model := newDeepSeek(config, "test-only")
	ref := terminalTestSource("report", report, "报告明确列出应急管理职责。")
	rules := []Rule{{ID: "responsible_entity"}}
	inputs := []struct {
		status, kind string
	}{
		{status: "pass", kind: "pending"},
		{status: "fail", kind: "cross_defect"},
	}
	for _, tc := range inputs {
		t.Run(tc.kind, func(t *testing.T) {
			raw := map[string][]aiItem{"items": {{
				RuleID: "responsible_entity", Status: tc.status, Message: "应急管理职责已经审核。",
				Evidence: []aiCitation{{SourceID: "report"}},
				Findings: []aiFinding{{Kind: tc.kind, Field: "duty", Text: "值班角色仍需核实。",
					Evidence: []aiCitation{{SourceID: "report"}}}},
			}}}
			body, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			checks, err := model.validateTerminalSummaryItems(body, []preparedSource{ref}, rules)
			if err == nil || len(checks) != 0 {
				t.Fatalf("矛盾状态与单侧跨材料引文必须补查：%+v，%v", checks, err)
			}
		})
	}
}

// TestTerminalSummaryKeepsPriorDefectIdentities 用途 验证旧检查点的独立缺陷进入终审归并后仍分别发布。
// 参数 t 为旧结构化发现、当前真实原文与隔离终审服务的测试上下文。
// 返回值 无。
func TestTerminalSummaryKeepsPriorDefectIdentities(t *testing.T) {
	files := summaryFindingFixtures()
	line := Line{Text: "工单复核职责：空白，工单审批职责：空白", Location: "项目职责"}
	files[1].doc.Lines = append(files[1].doc.Lines, line)
	ref := filingLineEvidence(files[1].doc, line, line.Text)
	first := reviewFinding{Kind: "defect", Field: "duty", Subject: "工单系统", Place: "项目职责",
		Text: "未明确工单复核职责。", Evidence: []Evidence{ref}}
	second := first
	second.Text = "未明确工单审批职责。"
	pending := reviewFinding{Kind: "pending", Field: "duty", Subject: "工单系统", Text: "值班审批生效时间仍待核。"}
	files[0].checks = append(files[0].checks, Result{RuleID: "responsible_entity", Status: "manual",
		Message: pending.Text, findings: []reviewFinding{pending}})
	files[1].checks = append(files[1].checks, Result{RuleID: "responsible_entity", Status: "fail",
		Message: first.Text + "\n" + second.Text, Evidence: []Evidence{ref},
		findings: []reviewFinding{first, second, first, pending}})
	model := terminalTestModel(t, func(w http.ResponseWriter, r *http.Request) {
		input := readSummaryRepairInput(t, r)
		var items []map[string]any
		for _, rule := range input.Rules {
			items = append(items, map[string]any{"ruleId": rule.ID, "status": "manual", "message": "其他事项待核。"})
		}
		writeTerminalTestItems(t, w, items)
	})
	results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	check := filingRuleResult(t, results, "responsible_entity")
	if check.Status != "fail" || len(check.findings) != 4 ||
		check.findings[0].Text != first.Text || check.findings[1].Text != second.Text {
		t.Fatalf("同一出处的独立旧问题应各保留一次：%+v", check)
	}
	if files[1].checks[2].findings[0].TerminalIdentity != "" {
		t.Fatal("共享的前序检查点内容不能因终审的身份绑定而修改")
	}
}

// TestTerminalSummaryRecoversContradictionsAfterEvidenceValidation 用途 验证原件核验后的矛盾状态只补查本项。
// 参数 t 为同值双边引文、已证实单件缺陷和隔离模型服务的测试上下文。
// 返回值 无。
func TestTerminalSummaryRecoversContradictionsAfterEvidenceValidation(t *testing.T) {
	for _, tc := range []struct {
		name, status, kind, expectedStatus, expectedKind, expectedIssueStatus string
	}{
		{"同值比对不能发布失败概述", "fail", "cross_defect", "manual", "pending", "pending"},
		{"明确缺陷不能计成待核", "manual", "defect", "fail", "defect", "confirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := terminalTestSource("left", form, "实际应急值班人员：甲某")
			right := terminalTestSource("right", report, "实际应急值班人员：甲某")
			sources := []preparedSource{left, right}
			rules := []Rule{{ID: "responsible_entity"}, {ID: "business_description"}}
			both := []aiCitation{{SourceID: "left"}, {SourceID: "right"}}
			actual := "实际应急值班人员仍待核实。"
			if tc.kind == "defect" {
				right = terminalTestSource("right", report, "值班交接责任：未指定")
				sources[1] = right
				actual = "定级报告未指定值班交接责任。"
			}
			initial := aiItem{RuleID: "responsible_entity", Status: tc.status,
				Message: "备案表与定级报告的值班职责安排不符合要求。", Evidence: both,
				Findings: []aiFinding{{Kind: tc.kind, Field: "duty", Text: actual, Evidence: both}}}
			if tc.kind == "cross_defect" {
				initial.Findings[0].Text = "应急值班人员不一致。"
			}
			legacy, err := json.Marshal(map[string][]aiItem{"items": {initial}})
			if err != nil {
				t.Fatal(err)
			}
			legacyModel := newDeepSeek(defaultDeepSeekConfig(), "test-only")
			legacyChecks, err := legacyModel.validateTerminalSummaryItems(legacy, sources, rules[:1])
			if err != nil || len(legacyChecks) != 1 || legacyChecks[0].Status != tc.status {
				t.Fatalf("未开启终审新协议时仍按原有业务流程处理：%+v，%v", legacyChecks, err)
			}
			var calls atomic.Int32
			model := terminalTestModel(t, func(w http.ResponseWriter, r *http.Request) {
				input := readSummaryRepairInput(t, r)
				var items []aiItem
				for _, rule := range input.Rules {
					if rule.ID == "business_description" {
						if calls.Load() != 0 {
							t.Error("已完成的业务描述规则被重新发送")
						}
						items = append(items, aiItem{RuleID: rule.ID, Status: "manual",
							Message: "业务服务对象待核。"})
						continue
					}
					if calls.Load() == 0 {
						items = append(items, initial)
						continue
					}
					items = append(items, aiItem{RuleID: rule.ID, Status: tc.expectedStatus, Message: actual,
						Evidence: both, Findings: []aiFinding{{Kind: tc.expectedKind, Field: "duty",
							Text: actual, Evidence: both}}})
				}
				calls.Add(1)
				writeTerminalTestItems(t, w, items)
			})
			got, err := model.requestSummary(t.Context(), nil, sources, rules, nil, Unit{}, nil)
			if err != nil || len(got) != 2 || calls.Load() != 2 {
				t.Fatalf("仅补查一条矛盾的终审结论：%+v，%v，共 %d 次请求", got, err, calls.Load())
			}
			result := filingRuleResult(t, got, "responsible_entity")
			issues := AuditIssues([]Result{result}, nil)
			if result.Status != tc.expectedStatus || len(issues) != 1 || issues[0].Status != tc.expectedIssueStatus ||
				len(issues[0].Evidence) != 2 {
				t.Fatalf("发布应沿用核验后状态和实证：%+v，%+v", result, issues)
			}
		})
	}
}

// TestTerminalDataPassRequiresIndependentObligationReceipts 用途 验证数据规则必须逐项回执才能通过。
// 参数 t 为表六、报告 R04/R06 事实及终审回包的测试上下文。
// 返回值 无。
func TestTerminalDataPassRequiresIndependentObligationReceipts(t *testing.T) {
	sources := []preparedSource{
		terminalTestSource("survey", form, "表六 工单数据：一般数据"),
		terminalTestSource("data", report, "工单数据保存在内网，由工单管理部门负责"),
		terminalTestSource("volume", report, "业务记录规模：10万条"),
	}
	for i := range sources {
		sources[i].Prompt.RuleID = "carried_data"
	}
	sources[1].Prompt.DataSection, sources[2].Prompt.DataSection = "R04", "R06"
	reportReceipt := []aiCitation{{SourceID: "data"}}
	bothReceipts := []aiCitation{{SourceID: "survey"}, {SourceID: "data"}}
	complete := []aiFinding{
		{Field: "terminal_data_scope", Kind: "checked", Text: "完成核对", Evidence: bothReceipts},
		{Field: "terminal_data_storage_roles", Kind: "checked", Text: "完成核对", Evidence: reportReceipt},
		{Field: "terminal_data_flows", Kind: "checked", Text: "完成核对", Evidence: reportReceipt},
		{Field: "terminal_data_volume", Kind: "checked", Text: "完成核对", Evidence: []aiCitation{{SourceID: "volume"}}},
		{Field: "terminal_data_survey", Kind: "checked", Text: "完成核对", Evidence: []aiCitation{{SourceID: "survey"}}},
		{Field: "terminal_data_independent", Kind: "checked", Text: "完成核对", Evidence: reportReceipt},
	}
	wrongSource := slices.Clone(complete)
	wrongSource[3].Evidence = reportReceipt
	duplicate := append(slices.Clone(complete), complete[0])
	unknown := slices.Clone(complete)
	unknown[5].Field = "terminal_asset_independent"
	for _, tc := range []struct {
		name, status, settings string
		receipts               []aiFinding
		accepted               bool
	}{
		{"完整回执", "pass", `{"require_terminal_obligation_receipts":true}`, complete, true},
		{"缺少独立复核回执", "pass", `{"require_terminal_obligation_receipts":true}`, complete[:5], false},
		{"规模需R06原文", "pass", `{"require_terminal_obligation_receipts":true}`, wrongSource, false},
		{"重复回执", "pass", `{"require_terminal_obligation_receipts":true}`, duplicate, false},
		{"其他规则回执", "pass", `{"require_terminal_obligation_receipts":true}`, unknown, false},
		{"语义待核保留", "manual", `{"require_terminal_obligation_receipts":true}`, nil, true},
		{"仅优化引用时仍沿用原协议", "pass", `{"optimize_terminal_summary":true}`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := defaultDeepSeekConfig()
			if err := json.Unmarshal([]byte(tc.settings), &config); err != nil {
				t.Fatal(err)
			}
			model := newDeepSeek(config, "test-only")
			item := aiItem{RuleID: "carried_data", Status: tc.status, Message: "数据情况已审核。",
				Evidence: reportReceipt, Findings: tc.receipts}
			payload, err := json.Marshal(map[string][]aiItem{"items": {item}})
			if err != nil {
				t.Fatal(err)
			}
			got, err := model.validateTerminalSummaryItems(payload, sources, []Rule{{ID: item.RuleID}})
			if tc.accepted {
				if err != nil || len(got) != 1 || got[0].Status != tc.status {
					t.Fatalf("应保留可核验的终审结果：%+v，%v", got, err)
				}
				if len(tc.receipts) > 0 && len(got[0].Evidence) != 3 {
					t.Fatalf("事实回执应合并表六、R04 与 R06 三处出处：%+v", got[0].Evidence)
				}
			} else if err == nil || len(got) != 0 {
				t.Fatalf("不完整或错范围的回执不能通过终审：%+v，%v", got, err)
			}
		})
	}
}

// TestTerminalAssetTopologyReceiptRequiresOriginalImage 用途 核验资产通过回执绑定同设备的真实图文。
// 参数 t 为同一报告的正文、实际图像及仅有位置的图像回执测试上下文。
// 返回值 无。
func TestTerminalAssetTopologyReceiptRequiresOriginalImage(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.RequireTerminalObligationReceipts = true
	model := newDeepSeek(config, "test-only")
	sources := []preparedSource{
		terminalTestSource("form", form, "FW-01 部署在内网边界"),
		terminalTestSource("report", report, "FW-01 防火墙部署在内网边界"),
		terminalTestSource("image", report, "FW-01 防火墙位于内网边界"),
	}
	for i := range sources {
		sources[i].Prompt.RuleID = "assets"
	}
	sources[2].Ref.AttachmentID, sources[2].Ref.FileName = sources[1].Ref.AttachmentID, sources[1].Ref.FileName
	sources[2].Ref.Location, sources[2].Prompt.Location = "第 4 段 · 内嵌图像", "第 4 段 · 内嵌图像"
	sources[2].Ref.VisualRegionID = "stable-fixture"
	both := []aiCitation{{SourceID: "form"}, {SourceID: "report"}}
	report := []aiCitation{{SourceID: "report"}}
	input := aiItem{RuleID: "assets", Status: "pass", Message: "资产与网络已审核。", Evidence: both,
		Findings: []aiFinding{
			{Field: "terminal_asset_object", Kind: "checked", Text: "已核对对象", Evidence: both},
			{Field: "terminal_asset_topology", Kind: "checked", Text: "已核对图文", Subject: "FW-01",
				Evidence: []aiCitation{{SourceID: "image"}, {SourceID: "report"}}},
			{Field: "terminal_asset_network", Kind: "checked", Text: "已核对网络", Evidence: report},
			{Field: "terminal_asset_deployment", Kind: "checked", Text: "已核对部署", Evidence: both},
			{Field: "terminal_asset_independent", Kind: "checked", Text: "独立复核已完成", Evidence: report},
		},
	}
	payload, err := json.Marshal(map[string][]aiItem{"items": {input}})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"image", "image_location"} {
		t.Run(kind, func(t *testing.T) {
			sources[2].Ref.Kind, sources[2].Prompt.Kind = kind, kind
			got, err := model.validateTerminalSummaryItems(payload, sources, []Rule{{ID: "assets"}})
			if kind == "image_location" {
				if err == nil || len(got) != 0 {
					t.Fatalf("图像位置不能替代真实图文证据：%+v，%v", got, err)
				}
				return
			}
			if err != nil || len(got) != 1 || len(got[0].Evidence) != 3 || got[0].Status != "pass" {
				t.Fatalf("已核对的图文和其他职责须保留；%+v，%v", got, err)
			}
		})
	}
}

// TestTerminalSummaryReceiptsRetryOnlyIncompleteAssetDataDuty 用途 经过整案及补查核验资产、数据职责。
// 参数 t 为可定位表六、R04、R06 摘录与本地终审替身的测试上下文。
// 返回值 无。
func TestTerminalSummaryReceiptsRetryOnlyIncompleteAssetDataDuty(t *testing.T) {
	files := summaryFindingFixtures()
	formLine := Line{Text: "表六（1/1）数据摸底调查表", Location: "表六标题"}
	files[0].doc.Lines = append(files[0].doc.Lines, formLine)
	files[0].checks = append(files[0].checks, Result{RuleID: "carried_data", Status: "pass", Message: "表六标题已核对",
		Evidence: []Evidence{filingLineEvidence(files[0].doc, formLine, formLine.Text)}})
	files[1].doc.Lines = append(files[1].doc.Lines,
		Line{Text: "R04 承载数据", Location: "第 22 段"},
		Line{Text: "工单数据保存在内网，工单管理部门负责归档", Location: "第 23 段"},
		Line{Text: "R06 业务信息描述", Location: "第 24 段"},
		Line{Text: "业务记录规模：10万条", Location: "第 25 段"})
	var calls atomic.Int32
	model := terminalTestModel(t, func(w http.ResponseWriter, r *http.Request) {
		var wire completionInput
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 {
			t.Errorf("读取终审请求失败 %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input summaryInput
		text, _ := wire.Messages[1].Content.(string)
		if err := json.Unmarshal([]byte(text), &input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		prompt, _ := wire.Messages[0].Content.(string)
		call := calls.Add(1)
		if !strings.Contains(prompt, "terminal_data_independent") ||
			strings.Contains(prompt, "terminal_asset_independent") != (call == 1) {
			t.Error("终审提示没有按本轮规则约束独立职责")
		}
		if call > 1 && (len(input.Rules) != 1 || input.Rules[0].ID != "carried_data") {
			t.Errorf("已完成规则不得重复发送：%+v", input.Rules)
		}
		citations := make(map[string]aiCitation)
		for _, source := range input.Sources {
			switch {
			case source.Category == form && source.Location == formLine.Location:
				citations["survey"] = aiCitation{SourceID: source.ID, Quote: source.Text}
			case source.DataSection == "R04":
				citations["data"] = aiCitation{SourceID: source.ID, Quote: source.Text}
			case source.DataSection == "R06":
				citations["volume"] = aiCitation{SourceID: source.ID, Quote: source.Text}
			}
		}
		if len(citations) != 3 {
			t.Errorf("请求须保留三处业务原文：%+v", citations)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		volume := citations["volume"]
		if call == 1 {
			volume = citations["data"]
		}
		data := []aiCitation{citations["data"]}
		items := make([]aiItem, 0, len(input.Rules))
		for _, rule := range input.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "其他适用事项待核。"}
			if rule.ID == "carried_data" {
				item.Status, item.Message, item.Evidence = "pass", "承载数据已核对。", data
				item.Findings = []aiFinding{
					{Field: "terminal_data_scope", Kind: "checked", Text: "已核对数据分类", Evidence: []aiCitation{citations["survey"], citations["data"]}},
					{Field: "terminal_data_storage_roles", Kind: "checked", Text: "已核对存储及职责", Evidence: data},
					{Field: "terminal_data_flows", Kind: "checked", Text: "已核对流转范围", Evidence: data},
					{Field: "terminal_data_volume", Kind: "checked", Text: "已核对规模", Evidence: []aiCitation{volume}},
					{Field: "terminal_data_survey", Kind: "checked", Text: "已核对表六", Evidence: []aiCitation{citations["survey"]}},
					{Field: "terminal_data_independent", Kind: "checked", Text: "已独立核对报告数据", Evidence: data},
				}
			}
			items = append(items, item)
		}
		writeTerminalTestItems(t, w, items)
	})
	model.config.RequireTerminalObligationReceipts = true
	checks, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
	if err != nil || len(checks) != len(Rules()) || calls.Load() != 2 {
		t.Fatalf("R06 引文错用后只补查数据，继续发布本案结果：%+v，%v，共 %d 次", checks, err, calls.Load())
	}
	got := filingRuleResult(t, checks, "carried_data")
	if got.Status != "pass" || !slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
		return ref.Location == "第 25 段" && ref.Quote == "业务记录规模：10万条"
	}) {
		t.Fatalf("补查后须发布真实的 R06 规模出处：%+v", got)
	}
}

// TestTerminalDataFlowRequiresSameReportDataCall 用途 验证承载数据主责保留实际 R03 与 R04 的同报告互证。
// 参数 t 为不同报告的合成调用及流转依据。
// 返回值 无。只有 R04 的一般流转可以独立核对，可定位的调用依据必须参加比对。
func TestTerminalDataFlowRequiresSameReportDataCall(t *testing.T) {
	doc := auditFixture(report, "合成定级报告.docx", "数据通过交换平台流入。", "本系统调用档案目录接口。")
	other := doc
	other.AttachmentID = "unrelated-report"
	flow := aiSource(1, doc, doc.Lines[0].Location)
	flow.Prompt.DataSection, flow.Prompt.Text = reportCarriedData, doc.Lines[0].Text
	flow.Ref = doc.evidenceAt(doc.Lines[0].Location, flow.Prompt.Text)
	call := aiSource(2, doc, doc.Lines[1].Location)
	call.Prompt.DataSection, call.Prompt.Text = reportDataCall, doc.Lines[1].Text
	call.Ref = doc.evidenceAt(doc.Lines[1].Location, call.Prompt.Text)
	stray := call
	stray.Prompt.ID = "S3"
	stray.Ref = other.evidenceAt(doc.Lines[1].Location, call.Prompt.Text)
	flowRef := aiCitation{flow.Prompt.ID, flow.Prompt.Text}
	callRef := aiCitation{call.Prompt.ID, call.Prompt.Text}
	strayRef := aiCitation{stray.Prompt.ID, stray.Prompt.Text}
	required := terminalR04Text
	for _, duty := range terminalDataDuties {
		if duty.field == "terminal_data_flows" {
			required = duty.evidence
		}
	}
	if !terminalDutyProof(required, aiFinding{Evidence: []aiCitation{flowRef}},
		map[string]preparedSource{flow.Prompt.ID: flow}) {
		t.Fatal("只有 R04 实际来源时应允许单独审核一般流转")
	}
	index := map[string]preparedSource{flow.Prompt.ID: flow, call.Prompt.ID: call, stray.Prompt.ID: stray}
	for _, row := range []struct {
		evidence []aiCitation
		want     bool
	}{{[]aiCitation{flowRef}, false}, {[]aiCitation{flowRef, callRef}, true}, {[]aiCitation{flowRef, strayRef}, false}} {
		if got := terminalDutyProof(required, aiFinding{Evidence: row.evidence}, index); got != row.want {
			t.Fatalf("R03 与 R04 必须来自同一个报告，证据 %+v，结果 %t", row.evidence, got)
		}
	}
}
