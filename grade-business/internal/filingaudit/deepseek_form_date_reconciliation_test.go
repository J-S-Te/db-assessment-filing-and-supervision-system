package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestSummaryUsesFilingOperationDateFromLegacyCell 用途 复现备案表实际投入运行日期被误判漏填。
// 参数 t 为 Word 结构和回环终审服务的测试上下文。
// 返回值 无。
func TestSummaryUsesFilingOperationDateFromLegacyCell(t *testing.T) {
	formDoc := auditFixture(form, "合成备案表.doc", "系统名称：合成业务系统", "08 何时投入运行使用",
		"2022 年 5 月 6 日", "表三定级对象定级情况", "定级时间：2025年10月10日", "填表日期：2025年10月10日")
	formDoc.Lines[1].Location, formDoc.Lines[2].Location = "第 261 段", "第 262 段"
	formDoc.Lines[4].Location, formDoc.Lines[5].Location = "第 341 段", "第 359 段"
	reportDoc := auditFixture(report, "合成定级报告.doc", "系统名称：合成业务系统",
		"项目于2021年完成建设。", "单位（盖章）2025年10月10日")
	claimedMissing := "未见表二 08 实际投入运行日期，投入运行与定级时间关系待核。怎么处理：补充实际投入运行日期后再复核。"
	outcome := reconcileDateSummaryFixture(t, formDoc, reportDoc, claimedMissing)
	if outcome.Status != "pass" || strings.Contains(outcome.Message, "未见表二") ||
		strings.Contains(outcome.Message, "补充实际投入运行日期") {
		t.Fatalf("已填的表二08不应在终审中变成待核：%+v", outcome)
	}
	for _, index := range []int{2, 4, 5} {
		line := formDoc.Lines[index]
		if !slices.ContainsFunc(outcome.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == formDoc.AttachmentID && ref.Location == line.Location && ref.Quote == line.Text
		}) {
			t.Errorf("终审应保留实际值所在原文：%s", line.Location)
		}
	}
	if !strings.Contains(outcome.Message, "无同口径") {
		t.Fatal("应说明报告可比日期的范围")
	}
}

// TestSummaryKeepsAnIndependentDateQuestion 用途 保护未形成证据的其他日期与真实表内冲突。
// 参数 t 为回环终审和合成原件的测试上下文。
// 返回值 无。
func TestSummaryKeepsAnIndependentDateQuestion(t *testing.T) {
	cases := []struct {
		name, formDate, reportLine, summary, status string
	}{
		{"报告声明投运日期未填写", "2025年10月10日", "投入运行时间：未填写", "投入运行时间仍需核实。", "manual"},
		{"报告以运营表述日期", "2025年10月10日", "系统于2025年2月1日投入运营。",
			"未见可与备案表核对的实际投入运行日期。", "manual"},
		{"专家日期独立待核", "2025年10月10日", "项目于2021年完成建设。", "请复核专家评审日期。", "manual"},
		{"同句保留其他日期", "2025年10月10日", "项目于2021年完成建设。",
			"未见表二08实际投入运行日期，另需核对报告签署日期。", "manual"},
		{"保持表内实际差异", "2025年10月11日", "项目于2021年完成建设。", "未见表二08实际投入运行日期。", "fail"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			formDoc := auditFixture(form, "合成备案表.doc", "系统名称：合成业务系统",
				"何时投入运行使用", "2022年5月6日", "表三定级对象定级情况",
				"定级时间：2025年10月10日", "填表日期："+test.formDate)
			reportDoc := auditFixture(report, "合成定级报告.doc", "系统名称：合成业务系统", test.reportLine)
			result := reconcileDateSummaryFixture(t, formDoc, reportDoc, test.summary)
			if result.Status != test.status {
				t.Fatalf("想要 %s，得到 %+v", test.status, result)
			}
		})
	}
}

// TestPreserveTableDatesWhenConstructionPhaseIsUnclear 用途 防止只记载建设月的
// 报告引文被当作首次建设时间，影响此前已核实的表内日期。
// 参数 t 为合成备案表、定级报告与终审结论的测试上下文。
// 返回值 无。
func TestPreserveTableDatesWhenConstructionPhaseIsUnclear(t *testing.T) {
	for _, tc := range []struct {
		name, build, wording, extra, want string
	}{
		{name: "仅记载建设月份", build: "合成业务系统于2023年11月建设。", want: "manual"},
		{name: "原文明确首次建设", build: "合成业务系统于2023年11月首次建设。", want: "fail"},
		{name: "报告同段有实填投运日期", build: "合成业务系统于2023年11月建设，2024年3月1日投入运行。", want: "fail"},
		{name: "保留终审的独立日期待核", build: "合成业务系统于2023年11月建设。", want: "manual",
			wording: "投入运行早于建设时间，同一对象时间关系不一致",
			extra:   "【待比对】请核对两份材料同口径的实填定级日期。"},
		{name: "另有独立日期缺陷", build: "合成业务系统于2023年11月建设。", want: "fail",
			extra: "填表日期缺少盖章日期依据。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formDoc := auditFixture(form, "合成备案表.doc", "系统名称：合成业务系统",
				"何时投入运行使用 2022 年 5 月 6 日", "表三定级对象定级情况",
				"定级时间：2025年10月10日", "填表日期：2025年10月10日")
			reportDoc := auditFixture(report, "合成定级报告.doc", "系统名称：合成业务系统", tc.build)
			formDoc.AttachmentID, reportDoc.AttachmentID = "filing", "report"
			left := filingLineEvidence(formDoc, formDoc.Lines[1], formDoc.Lines[1].Text)
			right := reportDoc.evidenceAt(reportDoc.Lines[1].Location, tc.build)
			wording := tc.wording
			if wording == "" {
				wording = "投入运行与建设时间矛盾"
			}
			conflict := "备案表何时投入运行使用 2022年5月6日早于报告同一对象的2023年11月建设时间，" + wording
			checks := []Result{{RuleID: "classification_date", Status: "fail",
				Message:  "1、" + conflict + "。\n怎么处理：核实实际建设及投运日期后统一备案表与报告。\n" + tc.extra,
				Evidence: []Evidence{left, right}, findings: []reviewFinding{{Kind: "defect", Text: conflict}}}}
			ApplyProvenDateSubchecks(checks, nil, []Document{formDoc, reportDoc})
			check := checks[0]
			if check.Status != tc.want {
				t.Fatalf("日期范围状态 %s，期望 %s", check.Status, tc.want)
			}
			if tc.want == "manual" && (len(check.findings) != 1 || check.findings[0].Kind != "pending" ||
				!strings.Contains(check.Message, "【已核对】") || !slices.Contains(check.Evidence, left) ||
				!slices.Contains(check.Evidence, right)) {
				t.Fatal("建设阶段仍待核，但已核实的表内日期及双边引用必须保留")
			}
			if tc.extra != "" && !strings.Contains(check.Message, tc.extra) {
				t.Fatal("不应移除独立的日期意见")
			}
		})
	}
}

// reconcileDateSummaryFixture 用途 构建只替换模型回包的完整终审测试。
// 参数 t、formDoc、reportDoc、summary 为测试上下文、真实解析形态的合成材料及模型日期结论。
// 返回值 走完整终审归并后的日期规则结果。
func reconcileDateSummaryFixture(t *testing.T, formDoc, reportDoc Document, summary string) Result {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		var wire completionInput
		if err := json.NewDecoder(request.Body).Decode(&wire); err != nil || len(wire.Messages) < 2 {
			t.Error("终审请求不可读")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input summaryInput
		body, ok := wire.Messages[1].Content.(string)
		if !ok || json.Unmarshal([]byte(body), &input) != nil {
			t.Error("终审范围不可读")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var items []aiItem
		for _, rule := range input.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "需核对原件"}
			if rule.ID == "classification_date" {
				item.Message = summary
			}
			items = append(items, item)
		}
		raw, _ := json.Marshal(map[string][]aiItem{"items": items})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": string(raw)},
		}}})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	dateAnchors := formDateSubcheck(formDoc).Evidence
	beforeCrossCheck := Result{RuleID: "classification_date", Status: "manual", findings: []reviewFinding{{
		Kind: "pending", Field: "report_dates", Subject: "模型记录的定级对象",
		Text: "表内日期已经核对；定级报告未提供，报告定级日期及投入运行日期待比对。", Evidence: dateAnchors,
	}}}
	results, err := model.summarizeReviews(t.Context(),
		[]reviewedDocument{{doc: formDoc, checks: []Result{beforeCrossCheck}}, {doc: reportDoc}}, Unit{}, nil)
	if err != nil || len(results) != len(Rules()) {
		t.Fatalf("终审必须返回完整结果：数量 %d，错误 %v", len(results), err)
	}
	for _, result := range results {
		if result.RuleID == "classification_date" {
			return result
		}
	}
	t.Fatal("定级时间规则未落入终审")
	return Result{}
}
