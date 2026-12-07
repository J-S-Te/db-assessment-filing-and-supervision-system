package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// TestAuditRefactorPhase3Sources 用途 验证模型来源跟随已拆分材料并保留正式章节。
// 参数 t 为当前 Go 测试。
// 返回值 无。
func TestAuditRefactorPhase3Sources(t *testing.T) {
	row := func(where, content string) Line { return Line{Location: where, Text: content} }
	filing := Document{AttachmentID: "original", FileName: "备案材料.docx", ScopeID: "a_form", Kind: form, Lines: []Line{
		row("第1段", "定级对象名称：系统甲"), row("第2段", "定级对象编号：A01001"),
		row("第3段", "表三"), row("第4段", "（ / ）"), row("第5段", "定级对象定级情况"),
		row("第6段", "安全保护等级：第二级"),
		row("第7段", "表六（ / ）数据摸底调查表"), row("第8段", "数据存储：本地机房"),
	}}
	rep := Document{AttachmentID: "original", FileName: "备案材料.docx", ScopeID: "a_report", Kind: report, Lines: []Line{
		row("第11段", "定级对象名称：系统甲"), row("第12段", "定级对象编号：A01001"),
		row("第13段", "业务信息描述"), row("第14段", "R07 业务信息受到破坏时所侵害客体的确定"),
		row("第15段", "R08 业务信息受到破坏时的侵害程度"), row("第16段", "定级结论"),
		row("第17段", "最终安全保护等级：第二级"),
	}}
	foreign := rep
	foreign.ScopeID = "b_report"
	foreign.Lines = slices.Clone(foreign.Lines)
	foreign.Lines[0].Text = "定级对象名称：系统乙"
	foreign.Lines[1].Text = "定级对象编号：B01001"
	objects := semanticObjects([]Document{filing, rep, foreign})
	if len(objects) != 2 || len(objects[0].documents) != 2 || len(objects[1].documents) != 1 {
		t.Fatalf("同附件的独立范围配对错误：%+v", objects)
	}
	model := &DeepSeek{}
	left := model.semanticSources(objects[0].documents[0], objects[0].id)
	right := model.semanticSources(objects[0].documents[1], objects[0].id)
	expected := map[string]string{"第3段": "F03", "第6段": "F03", "第8段": "F06", "第13段": "R06",
		"第14段": "R07", "第15段": "R08", "第17段": "R14"}
	seen := map[string]bool{}
	for _, src := range append(left, right...) {
		if src.Prompt.Metadata.ObjectID != objects[0].id || src.Prompt.Metadata.DocType != src.Prompt.Category {
			t.Fatalf("出处未绑定归属：%+v", src.Prompt)
		}
		if want := expected[src.Ref.Location]; want != "" {
			if src.Prompt.Metadata.SectionCode != want || seen[src.Prompt.ID] {
				t.Fatalf("出处编号或章节错误：%+v", src.Prompt)
			}
			seen[src.Prompt.ID] = true
		}
	}
	if len(seen) != len(expected) {
		t.Fatalf("应保留 %d 处原文，实际 %d", len(expected), len(seen))
	}
}

// TestAuditRefactorPhase3Firewall 用途 复验同附件跨对象引用和错误角色都不能形成姓名结论。
// 参数 t 为当前 Go 测试。
// 返回值 无。
func TestAuditRefactorPhase3Firewall(t *testing.T) {
	doc := Document{AttachmentID: "combined", FileName: "合订材料.docx", ScopeID: "report-a", Kind: report,
		Lines: []Line{{Location: "段落1", Text: "系统名称：甲系统"},
			{Location: "段落2", Text: "安全责任"},
			{Location: "段落3", Text: "直接负责的主管人员：李明"},
			{Location: "段落4", Text: "运维人员：张强"}}}
	other := doc
	other.ScopeID = "report-b"
	other.Lines = slices.Clone(doc.Lines)
	other.Lines[0].Text = "系统名称：乙系统"
	other.Lines[2].Text = "直接负责的主管人员：赵丽"
	d := &DeepSeek{}
	sources := d.semanticSources(doc, "甲")
	sources = append(sources, d.semanticSources(other, "乙")...)
	index := indexPreparedSources(sources)
	job := semanticJob{owner: "甲", docs: []Document{doc}, bundle: bundleA}
	spec := checkpointRegistration{"responsible_person", "report_direct_supervisor", aiExtract, bundleA, onReport, "R05-02"}
	for _, test := range []struct {
		name, nameValue string
		source          int
		role            bool
		status          string
	}{
		{"同对象明确主管", "李明", 2, true, "pass"},
		{"角色未确认", "李明", 2, false, "manual"},
		{"运维人员冒充主管", "张强", 3, true, "manual"},
		{"另一对象同附件", "赵丽", 6, true, "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := sources[test.source]
			raw, err := json.Marshal(semanticFact{test.nameValue, &test.role, source.Prompt.Text, source.Prompt.ID})
			if err != nil {
				t.Fatal(err)
			}
			receipt, _ := semanticFactReceipt(spec, []json.RawMessage{raw}, job, index)
			if receipt.result.Status != test.status || (test.status == "manual" && len(receipt.result.Evidence) != 0) {
				t.Fatalf("期望 %s，实际 %+v", test.status, receipt.result)
			}
		})
	}
	nonExact := aiCitation{sources[2].Prompt.ID, "直接负责的主管人员 李明"}
	if _, ok := semanticFindSource("甲", "responsible_person", nonExact, index); ok {
		t.Fatal("只能接受本轮原文的逐字子串，近似引文必须拒绝")
	}
	filing := Document{Kind: form, AttachmentID: "other", FileName: "其他.docx", Lines: []Line{
		{Location: "段落1", Text: "单位名称：某单位"},
		{Location: "段落2", Text: "单位名称：某单位 定级对象名称：乙系统"},
	}}
	global := d.semanticSources(filing, "乙")
	globalIndex := indexPreparedSources(global)
	first := aiCitation{global[0].Prompt.ID, "单位名称：某单位"}
	if _, ok := semanticFindSource("甲", UnitInformationRuleID, first, globalIndex); !ok {
		t.Fatal("真实独立单位字段应标记 GLOBAL")
	}
	second := aiCitation{global[1].Prompt.ID, "单位名称：某单位"}
	if _, ok := semanticFindSource("甲", UnitInformationRuleID, second, globalIndex); ok {
		t.Fatal("带有对象专属内容的段落不可借用 GLOBAL")
	}
	invalid := json.RawMessage(fmt.Sprintf(`{"extracted_value":"李明","role_verified":true,"exact_quote":"%s","block_id":"%s","verdict":"一致"}`, sources[2].Prompt.Text, sources[2].Prompt.ID))
	if receipt, _ := semanticFactReceipt(spec, []json.RawMessage{invalid}, job, index); receipt.result.Status != "manual" {
		t.Fatal("客观回包携带裁决字段，必须拒绝")
	}
}

// TestAuditRefactorPhase3CATI 用途 复验 CATI 真实原件的 R03 实填续行和模板等级联读。
// 参数 t 为测试上下文，GRADE_R03_CATI_DOCX 可指定当前本地原件。
// 返回值 无。
func TestAuditRefactorPhase3CATI(t *testing.T) {
	doc := subsystemReportFixture(t)
	expected := len(reportSubsystemRows(doc))
	if path := os.Getenv("GRADE_R03_CATI_DOCX"); path != "" {
		raw, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		info, err := raw.Stat()
		if err != nil {
			t.Fatal(err)
		}
		lines, err := Parse(t.Context(), filepath.Base(path), raw, info.Size(), nil)
		if err != nil {
			t.Fatal(err)
		}
		doc = Document{Kind: report, AttachmentID: "cati-local", FileName: filepath.Base(path), Lines: lines}
		expected = 11
	}
	d := &DeepSeek{}
	all := d.semanticSources(doc, "CATI")
	sources := semanticBundleSources(all, bundleC)
	index := indexPreparedSources(sources)
	spec := checkpointRegistration{"business_description", reportSubsystemRowField, aiExtract, bundleC, onSubsystemRows, "R03-07"}
	job := semanticJob{owner: "CATI", docs: []Document{doc}, bundle: bundleC,
		sources: sources, checks: []checkpointRegistration{spec}}
	var facts []json.RawMessage
	_, rows := subsystemTableRows(doc.Lines)
	if len(rows) != expected || expected == 0 {
		t.Fatalf("期望 %d 条实填续行，原件解析得到 %d 条", expected, len(rows))
	}
	trueRole := true
	for _, row := range rows {
		for _, i := range append(slices.Clone(row.name), row.function...) {
			j := slices.IndexFunc(sources, func(s preparedSource) bool { return s.Ref.Location == doc.Lines[i].Location })
			if j < 0 {
				t.Fatalf("实际第 %d 行没有整行进入业务包", row.number)
			}
			src := sources[j]
			if src.Prompt.Metadata.SectionCode != "R03" {
				t.Fatal("续行章节不属于 R03")
			}
			raw, err := json.Marshal(semanticFact{src.Prompt.Text, &trueRole, src.Prompt.Text, src.Prompt.ID})
			if err != nil {
				t.Fatal(err)
			}
			facts = append(facts, raw)
		}
	}
	full, _ := semanticFactReceipt(spec, facts, job, index)
	if full.result.Status != "pass" || len(full.result.findings) != expected {
		t.Fatalf("R03 逐行回执期望 %d，实际 %d，状态 %s", expected, len(full.result.findings), full.result.Status)
	}
	missing, _ := semanticFactReceipt(spec, facts[:len(facts)-1], job, index)
	if missing.result.Status != "manual" || strings.Contains(missing.result.Message, "空表") {
		t.Fatalf("漏行不得判通过或者空表，实际 %+v", missing.result)
	}
	wire := semanticReply{Facts: map[string][]json.RawMessage{spec.CheckpointID: facts}}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire completionInput
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%s}}]}`, mustPhase3JSON(t, string(raw)))
	}))
	defer server.Close()
	loopback := newDeepSeek(defaultDeepSeekConfig(), "loopback")
	loopback.endpoint, loopback.client = server.URL, server.Client()
	outcome := loopback.requestSemanticJob(t.Context(), job, Unit{}, nil)
	if outcome.err != nil || len(outcome.receipts) != 1 || len(outcome.receipts[0].result.findings) != expected {
		t.Fatalf("本地回环未取得全部逐行回执：%v", outcome.err)
	}
	t.Logf("R03 实填续行=%d，已绑定名称和功能回执=%d，省略末行功能后=%s", expected, len(full.result.findings), missing.result.Status)
	if expected == 11 {
		dSections := map[string]bool{}
		for _, src := range semanticBundleSources(all, bundleD) {
			dSections[src.Prompt.Metadata.SectionCode] = true
		}
		for _, section := range []string{"R06", "R07", "R08", "R09", "R10", "R11", "R12", "R13", "R14"} {
			if !dSections[section] {
				t.Fatalf("CATI 等级包缺少 %s 原件内容", section)
			}
		}
		t.Log("CATI 等级包实发章节 R06 R07 R08 R09 R10 R11 R12 R13 R14")
	}
}

// mustPhase3JSON 用途 为本地模型回包封装文本字符串。
// 参数 t、text 为测试上下文和已构造的模型正文。
// 返回值 可直接用于 JSON content 字段的带引号文本。
func mustPhase3JSON(t *testing.T, text string) []byte {
	t.Helper()
	raw, err := json.Marshal(text)
	if err != nil {
		t.Error(err)
	}
	return raw
}

// TestAuditRefactorPhase3Loopback 用途 从批次正常入口复验五包实发、双边联读和两个请求槽位。
// 参数 t 为本地回环供应商测试上下文。
// 返回值 无。用缺失回包注入技术缺项，测试不连接外部模型。
func TestAuditRefactorPhase3Loopback(t *testing.T) {
	f := Document{AttachmentID: "combined", ScopeID: "form-a", FileName: "合订材料.docx", Kind: form,
		Lines: []Line{{Location: "段落1", Text: "定级对象名称：甲系统"}, {Location: "段落2", Text: "定级对象编号：A01001"},
			{Location: "段落3", Text: "表一（ / ）单位基本情况"}, {Location: "段落4", Text: "单位名称：甲单位"},
			{Location: "段落5", Text: "表二（ / ）定级对象情况"}, {Location: "段落6", Text: "业务描述：受理预约"},
			{Location: "段落7", Text: "表三（ / ）定级对象定级情况"}, {Location: "段落8", Text: "安全保护等级：第二级"},
			{Location: "段落9", Text: "表六（ / ）数据摸底调查表"}, {Location: "段落10", Text: "数据存储地点：本地机房"}}}
	r := Document{AttachmentID: "combined", ScopeID: "report-a", FileName: "合订材料.docx", Kind: report,
		Lines: []Line{{Location: "段落11", Text: "定级对象名称：甲系统"}, {Location: "段落12", Text: "定级对象编号：A01001"},
			{Location: "段落13", Text: "（一）责任主体"}, {Location: "段落14", Text: "（二）定级对象构成"},
			{Location: "段落15", Text: "（三）承载业务"}, {Location: "段落16", Text: "（四）承载数据"},
			{Location: "段落17", Text: "1、业务信息描述"}, {Location: "段落18", Text: "业务项名称和业务规范"},
			{Location: "段落19", Text: "2、业务信息受到破坏时所侵害客体的确定"},
			{Location: "段落20", Text: "3、业务信息受到破坏时对侵害客体的侵害程度的确定"},
			{Location: "段落21", Text: "定级结论"}, {Location: "段落22", Text: "最终安全保护等级：第三级"}}}
	var mu sync.Mutex
	inflight, peak, calls, chars, summaries := 0, 0, 0, 0, 0
	seen := map[checkpointBundle]int{}
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var wire struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil || len(wire.Messages) < 2 {
			t.Error("请求未使用语义包协议")
			http.Error(w, "invalid fixture", http.StatusBadRequest)
			return
		}
		var input struct {
			Bundle      checkpointBundle `json:"semanticBundle"`
			Object      string           `json:"objectId"`
			Sources     []promptSource
			Checkpoints []checkpointRegistration
		}
		if json.Unmarshal([]byte(wire.Messages[1].Content), &input) != nil {
			t.Error("缺项后出现非语义包请求")
			http.Error(w, "invalid route", http.StatusBadRequest)
			return
		}
		if input.Bundle == "" {
			var summary summaryInput
			if json.Unmarshal([]byte(wire.Messages[1].Content), &summary) != nil || len(summary.Files) == 0 {
				t.Error("请求既非语义包也非原有终审")
			}
			for _, source := range summary.Sources {
				if source.Metadata == nil {
					t.Error("终审来源缺少服务端对象元数据")
				}
			}
			mu.Lock()
			summaries++
			mu.Unlock()
			http.Error(w, "fixture summary unavailable", http.StatusServiceUnavailable)
			return
		}
		mu.Lock()
		inflight++
		peak = max(inflight, peak)
		calls++
		seen[input.Bundle]++
		for _, msg := range wire.Messages {
			chars += utf8.RuneCountInString(msg.Content)
		}
		if calls == 2 {
			close(release)
		}
		mu.Unlock()
		defer func() { mu.Lock(); inflight--; mu.Unlock() }()
		select {
		case <-release:
		case <-time.After(time.Second):
			t.Error("独立包未进入两个并发槽位")
		}
		hasForm, hasReport := false, false
		chapters := map[string]bool{}
		for _, source := range input.Sources {
			meta := source.Metadata
			if meta == nil || (meta.ObjectID != input.Object && meta.ObjectID != "GLOBAL") || meta.DocType != source.Category {
				t.Errorf("来源元数据缺失或越界 %s", source.ID)
				continue
			}
			hasForm = hasForm || meta.DocType == form
			hasReport = hasReport || meta.DocType == report
			chapters[meta.SectionCode] = true
		}
		if !hasForm || !hasReport {
			t.Errorf("包 %s 缺同对象的双边材料", input.Bundle)
		}
		if input.Bundle == bundleD {
			for _, section := range []string{"R06", "R07", "R08", "R14", "F03"} {
				if !chapters[section] {
					t.Errorf("等级包缺少 %s", section)
				}
			}
		}
		for _, spec := range input.Checkpoints {
			if spec.Mode == codeOnly {
				t.Error("确定性检查点不应发送")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"facts\":{},\"checks\":{}}"}}]}`)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.SemanticSectionBundles = true
	d := newDeepSeek(config, "loopback")
	d.endpoint, d.client = server.URL, server.Client()
	started := time.Now()
	batch, err := d.AssessBatch(t.Context(), []Document{f, r}, Unit{}, nil)
	elapsed := time.Since(started)
	t.Logf("elapsed_ms=%d，边界为已解析材料到规则结果返回，使用本地回环", elapsed.Milliseconds())
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 5 || peak != 2 || len(seen) != 5 || summaries == 0 {
		t.Fatalf("调用=%d，并发=%d，章节包=%v", calls, peak, seen)
	}
	if batch.Coverage == nil || batch.Coverage.Status != "partial" {
		t.Fatalf("缺失回包必须发布覆盖缺口，实际 %+v", batch.Coverage)
	}
	for _, result := range batch.Checks {
		if result.Status == "pass" && slices.ContainsFunc(batch.Coverage.Gaps, func(gap CoverageGap) bool {
			return gap.SubcheckRuleID == result.RuleID
		}) {
			t.Fatalf("缺项规则被判为通过：%s", result.RuleID)
		}
	}
	t.Logf("A–E 实发各一次，语义包调用=%d，单案峰值并发=%d，语义包 Prompt 总字符数=%d，另有终审请求=%d，覆盖=%s", calls, peak, chars, summaries, batch.Coverage.Status)
}

// TestAuditRefactorPhase3GoComparison 用途 验证 Go 只用合订材料真实续表等级进行双边裁决。
// 参数 t 为当前 Go 测试。
// 返回值 无。
func TestAuditRefactorPhase3GoComparison(t *testing.T) {
	formDoc := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	reportDoc := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	formDoc.AttachmentID, reportDoc.AttachmentID = "combined", "combined"
	formDoc.FileName, reportDoc.FileName = "合订材料.docx", "合订材料.docx"
	formDoc.ScopeID, reportDoc.ScopeID = "乙备案表", "乙定级报告"
	objects := semanticObjects([]Document{formDoc, reportDoc})
	if len(objects) != 1 || len(objects[0].documents) != 2 {
		t.Fatalf("续表结论应与同对象备案表配对，得到 %d 组", len(objects))
	}
	obj := objects[0]
	d := &DeepSeek{}
	sources := d.semanticSources(reportDoc, obj.id)
	index := indexPreparedSources(sources)
	job := semanticJob{owner: obj.id, docs: obj.documents, bundle: bundleD}
	spec := checkpointRegistration{"protection_level", "report_actual_final_grade", aiExtract, bundleD, onReport, "R14-02"}
	yes := true
	final := sources[len(sources)-1]
	raw, err := json.Marshal(semanticFact{"第二级", &yes, final.Prompt.Text, final.Prompt.ID})
	if err != nil {
		t.Fatal(err)
	}
	actual, _ := semanticFactReceipt(spec, []json.RawMessage{raw}, job, index)
	findings := actual.result.findings
	if actual.result.Status != "fail" || !actual.result.CrossMaterial || len(findings) != 1 ||
		len(actual.result.Evidence) != 2 || actual.result.Evidence[1].Location != final.Ref.Location {
		t.Fatalf("Go 应保留备案表和 R14 实填续表原件，实际 %+v", actual.result)
	}
	suggestion := sources[1]
	raw, err = json.Marshal(semanticFact{"第四级", &yes, suggestion.Prompt.Text, suggestion.Prompt.ID})
	if err != nil {
		t.Fatal(err)
	}
	unverified, _ := semanticFactReceipt(spec, []json.RawMessage{raw}, job, index)
	if unverified.result.Status != "manual" || unverified.result.CrossMaterial {
		t.Fatal("建议等级不得形成双边结论")
	}
	otherDefect := Result{RuleID: spec.RuleID, Status: "fail", Message: "系统服务实际损害程度和矩阵标记不一致",
		Evidence: []Evidence{sources[5].Ref},
		findings: []reviewFinding{{Kind: "defect", Field: "service_impact_reason",
			Text: "系统服务实际损害程度和矩阵标记不一致", Evidence: []Evidence{sources[5].Ref}}}}
	all := map[string]Result{spec.RuleID: actual.result}
	mergeSemanticResult(all, otherDefect)
	mergeSemanticResult(all, unverified.result)
	if len(all[spec.RuleID].findings) != 2 || all[spec.RuleID].Status != "fail" {
		t.Fatal("级别差异和独立侵害论证问题均应保留")
	}
	t.Log("Go 按乙对象备案表和 R14 续表实填裁决，建议等级被拒绝，两个独立缺陷均保留")
}

// TestAuditRefactorCoreMatrixAndAnchors 用途 验证八项固定回执、Word 单元格以及 PDF 缺少定位时的发布门禁。
// 参数 t 为当前 Go 测试。
// 返回值 无。
func TestAuditRefactorCoreMatrixAndAnchors(t *testing.T) {
	filing := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	rep := goldenReport("26002", "乙业务系统", "第二级", "第四级", true)
	object := semanticObjects([]Document{filing, rep})[0]
	matrix := semanticCoreMatrix(object)
	if len(matrix) != 8 {
		t.Fatalf("六字段、等级公式及落款时序必须全量登记，实际 %d", len(matrix))
	}
	level := matrix[5]
	if level.Key != "core_final_level" || level.Status != "issue_found" || len(level.Evidence) != 2 ||
		level.Evidence[0].WordAnchor.Paragraph == 0 || level.Evidence[1].WordAnchor.Column == 0 {
		t.Fatalf("Word 双边需保留段落和可用单元格：%+v", level)
	}

	pdfForm, pdfReport := filing, rep
	pdfForm.FileName, pdfReport.FileName = "备案表.pdf", "报告.pdf"
	pdfForm.Lines, pdfReport.Lines = slices.Clone(filing.Lines), slices.Clone(rep.Lines)
	for i := range pdfForm.Lines {
		pdfForm.Lines[i].Location = "第 1 页"
	}
	for i := range pdfReport.Lines {
		pdfReport.Lines[i].Location = "第 1 页"
	}
	pdfObject := semanticObjects([]Document{pdfForm, pdfReport})[0]
	if result := semanticCoreMatrix(pdfObject)[5]; result.Status != "insufficient_evidence" {
		t.Fatalf("没有 BBox 不可发布 PDF 冲突：%+v", result)
	}
}

// TestAuditRefactorSemanticTimeoutCoverage 用途 验证请求超过单案预算时全部检查点都有待核回执。
// 参数 t 为回环超时测试上下文。
// 返回值 无。
func TestAuditRefactorSemanticTimeoutCoverage(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)
	cfg := defaultDeepSeekConfig()
	cfg.SemanticSectionBundles = true
	model := newDeepSeek(cfg, "loopback")
	model.endpoint, model.client = server.URL, server.Client()
	doc := goldenReport("26001", "甲业务系统", "第二级", "", false)
	started := time.Now()
	result, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	ms := time.Since(started).Milliseconds()
	if err != nil || result.Coverage == nil || result.Coverage.Status != "partial" {
		t.Fatalf("超时需返回规则及覆盖缺口，实际错误 %v", err)
	}
	if !slices.ContainsFunc(result.Coverage.Gaps, func(gap CoverageGap) bool {
		return gap.Kind == GapKindModelIncomplete && gap.SubcheckKey != ""
	}) {
		t.Fatal("模型超时必须记录未覆盖的具体检查点")
	}
	t.Logf("elapsed_ms=%d，已解析材料，本地服务故障注入，预算=%dms，缺口=%d",
		ms, semanticModelWindow.Milliseconds(), len(result.Coverage.Gaps))
}

// TestAuditRefactorReportSignatureOrder 用途 复验落款早于定级的双边锚点及缺少独立落款的降级。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestAuditRefactorReportSignatureOrder(t *testing.T) {
	left := Document{Kind: form, AttachmentID: "left", FileName: "备案表.docx", Lines: wordLines([]string{
		"定级对象编号：26001", "定级对象名称：同一系统", "定级日期：2025年6月20日",
	})}
	right := Document{Kind: report, AttachmentID: "right", FileName: "报告.docx", Lines: wordLines([]string{
		"定级对象编号：26001", "定级对象名称：同一系统", "定级结论",
		"定级日期：2025年6月20日", "报告落款日期：2025年6月19日",
	})}
	item := semanticSignatureOrder(left, right, false)
	if item.Status != "issue_found" || len(item.Evidence) != 2 ||
		item.Evidence[0].WordAnchor.Paragraph == 0 || item.Evidence[1].WordAnchor.Paragraph == 0 {
		t.Fatalf("报告落款早于定级且双边位置可查，应形成明示冲突：%+v", item)
	}
	right.Lines = right.Lines[:len(right.Lines)-1]
	item = semanticSignatureOrder(left, right, false)
	if item.Status != "insufficient_evidence" {
		t.Fatalf("报告正文定级日期不能代替独立落款：%+v", item)
	}
}
