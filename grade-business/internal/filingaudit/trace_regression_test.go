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

// TestTraceSupervisorExtraction 用途 复验报告明确任命的主管姓名能用于表一对比。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceSupervisorExtraction(t *testing.T) {
	formDoc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", Lines: []Line{
		{Location: "第 1 段", Text: "表一 单位基本情况"},
		{Location: "第 2 段", Text: "06 单位负责人：陈平"},
		{Location: "第 3 段", Text: "08 网络安全责任部门联系人：赵敏"},
		{Location: "第 4 段", Text: "10 数据安全管理部门联系人：王杰"},
		{Location: "第 5 段", Text: "表二 定级对象基本情况"},
		{Location: "第 6 段", Text: "定级对象名称：通用服务系统"},
	}}
	reportDoc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx", Lines: []Line{
		{Location: "第 1 段", Text: "定级对象名称：通用服务系统"},
		{Location: "第 2 段", Text: "安全责任"},
		{Location: "第 3 段", Text: "综合办公室刘颖（身份证号码：【身份证号已脱敏】）为直接负责的主管人员。"},
	}}
	d := &DeepSeek{}
	sources := d.semanticSources(reportDoc, "object")
	citation := sources[len(sources)-1]
	confirmed := true
	spec := checkpointRegistration{"responsible_person", "report_direct_supervisor", aiExtract, bundleA, onReport, "R05-02"}
	job := semanticJob{owner: "object", docs: []Document{formDoc, reportDoc}, compact: true, sources: sources}
	for _, tc := range []struct{ name, status string }{{"刘颖", "fail"}, {"颖", "manual"}} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(semanticFact{tc.name, &confirmed, citation.Prompt.Text, citation.Prompt.ID})
			if err != nil {
				t.Fatal(err)
			}
			receipt, _ := semanticFactReceipt(spec, []json.RawMessage{raw}, job, indexPreparedSources(sources))
			if receipt.result.Status != tc.status {
				t.Fatalf("期望 %s，实际 %+v", tc.status, receipt.result)
			}
			if tc.status == "fail" && (!receipt.result.CrossMaterial || len(receipt.result.Evidence) != 4) {
				t.Fatalf("应包含表一三栏和报告段落：%+v", receipt.result)
			}
		})
	}
}

// TestTraceSettlesInterconnectionPlaceholder 用途 验证同对象已核回执覆盖早期互联占位。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceSettlesInterconnectionPlaceholder(t *testing.T) {
	const key = "filing_interconnection_consistency"
	const rule = "business_description"
	formRef := Evidence{AttachmentID: "filing", FileName: "备案表", ScopeID: "object-a", Location: "第 30 段",
		Quote: "与门户系统互联"}
	reportRef := Evidence{AttachmentID: "report", FileName: "报告", ScopeID: "object-a", Location: "第 18 段",
		Quote: "本系统与门户系统互联"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: rule, Key: key, Status: "checked", ScopeKey: "paired", Evidence: []Evidence{formRef, reportRef}},
		{RuleID: rule, Key: key, Status: "insufficient_evidence", ScopeKey: "local",
			Message: "备案表明确勾选互联，报告中缺少可对照的当前连接依据，请核对对应链路", Evidence: []Evidence{formRef}},
	}}
	for _, scope := range []string{"object-a", "object-b"} {
		coverage.Gaps = append(coverage.Gaps, CoverageGap{SubcheckRuleID: rule, SubcheckKey: key,
			Kind: GapKindFieldUnverified, AttachmentID: formRef.AttachmentID, FileName: formRef.FileName,
			ScopeID: scope, Location: "第 30 段", Reason: "网络互联情况一致性待人工核验"})
	}
	conclusions := BuildAuditConclusions(coverage, nil)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].ScopeID != "object-b" || len(coverage.Subchecks) != 1 ||
		slices.ContainsFunc(conclusions, func(item AuditConclusion) bool {
			return item.CheckKey == key && slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return ref.ScopeID == "object-a"
			})
		}) {
		t.Fatalf("只应保留另一对象的缺口：%+v %+v", coverage, conclusions)
	}
}

// TestTraceQualityDropsOnlyFileNameAndRetries 用途 验证非思考请求、半切恢复和逐意见过滤。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceQualityDropsOnlyFileNameAndRetries(t *testing.T) {
	var calls atomic.Int32
	const reply = `{"findings":[{"type":"spelling_error","message":"文件名漏字","location":"文件名","wrong":"绩效管","correct":"绩效管理","evidence":[{"fileName":"绩效管.docx","location":"文件名","quote":"绩效管"}]},{"type":"spelling_error","message":"正文漏字","wrong":"绩效管","correct":"绩效管理","evidence":[{"fileName":"绩效管.docx","location":"第 2 段","quote":"开展绩效管工作"}]}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var wire struct {
			Thinking struct{ Type string } `json:"thinking"`
			Messages []aiMessage           `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
			t.Error(err)
			return
		}
		if wire.Thinking.Type != "disabled" {
			t.Errorf("质量复核要关闭思考，实际 %s", wire.Thinking.Type)
		}
		calls.Add(1)
		window, _ := wire.Messages[1].Content.(string)
		if strings.Contains(window, "正文首句。") && strings.Contains(window, "开展绩效管工作") {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"insufficient_system_resource","message":{"content":""}}]}`)
			return
		}
		if strings.Contains(window, "开展绩效管工作") {
			fmt.Fprint(w, visualCompletionFixture(reply))
			return
		}
		fmt.Fprint(w, visualCompletionFixture(`{"findings":[]}`))
	}))
	defer server.Close()
	d := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	d.endpoint = server.URL
	doc := Document{AttachmentID: "report", FileName: "绩效管.docx", Kind: report, Lines: []Line{
		{Location: "第 1 段", Text: "正文首句。"}, {Location: "第 2 段", Text: "开展绩效管工作。"},
	}}
	findings, dropped, err := d.reviewQualityWindow(t.Context(), "",
		"[原件 | 第 1 段] 正文首句。\n[原件 | 第 2 段] 开展绩效管工作。", []Document{doc}, map[string]bool{"text": true}, true)
	if err != nil || calls.Load() != 3 || dropped != 1 || len(findings) != 1 || findings[0].Message != "正文漏字" {
		t.Fatalf("应半切恢复正文意见并过滤文件名：调用 %d，丢弃 %d，意见 %+v，错误 %v", calls.Load(), dropped, findings, err)
	}
}

// TestTraceTargetVisionRequiresCapableModel 用途 验证支持图像的模型配置与动态调度使用同一判定。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceTargetVisionRequiresCapableModel(t *testing.T) {
	d := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	d.productionSemantic = true
	if d.TargetVisionEnabled() || !strings.Contains(d.VisionDiagnostic(), "DEEPSEEK_VISION_MODEL") {
		t.Fatalf("未指定视觉模型时不应走动态视觉：%q", d.VisionDiagnostic())
	}
	d.config.VisionModel = "fixture-vision"
	if !d.TargetVisionEnabled() || d.VisionDiagnostic() != "" {
		t.Fatalf("已配置视觉模型应可发出请求：%q", d.VisionDiagnostic())
	}
}

// TestTraceCausalTextSlotsKeepVerifiedEvidence 用途 验证错误的因果槽形状不会丢弃可核对的原句。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceCausalTextSlotsKeepVerifiedEvidence(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx", Lines: []Line{
		{Location: "第 36 段", Text: "2、业务信息受到破坏时所侵害客体的确定"},
		{Location: "第 37 段", Text: "侵害客体为公民、法人和其他组织的合法权益。"},
		{Location: "第 38 段", Text: "3、业务信息受到破坏时对侵害客体的侵害程度的确定"},
		{Location: "第 39 段", Text: "档案业务信息泄露将暴露敏感的办事材料。"},
		{Location: "第 40 段", Text: "上述结果的程度为严重损害，工作职能受到严重影响。"},
	}}
	d := &DeepSeek{}
	sources := d.semanticSources(doc, "object")
	spec := checkpointRegistration{"protection_level", "business_impact_reason", aiSemantic, bundleD, onReport, "R08-03"}
	job := semanticJob{owner: "object", docs: []Document{doc}, compact: true,
		sources: sources, checks: []checkpointRegistration{spec}}
	get := func(location string) preparedSource {
		for _, src := range sources {
			if src.Ref.Location == location {
				return src
			}
		}
		t.Fatalf("夹具缺少原文 %s", location)
		return preparedSource{}
	}
	for _, wrong := range []bool{false, true} {
		effect, degree := get("第 39 段"), get("第 40 段")
		quote := effect.Prompt.Text
		if wrong {
			quote = "其他系统发生数据泄露。"
		}
		wire := fmt.Sprintf(`{"checks":{"business_impact_reason":{"status":"pass",
		"causal":{"subject":"公民权益","degree":"严重损害","consequence":"业务材料泄露"},
		"evidence":[{"block_id":%q,"exact_quote":%q},{"block_id":%q,"exact_quote":%q}]}}}`,
			effect.Prompt.ID, quote, degree.Prompt.ID, degree.Prompt.Text)
		reply, ok := readSemanticBundleReply([]byte(wire), job)
		if !ok {
			t.Fatal("合法外层 JSON 不应因为槽位字段类型作废")
		}
		receipts := semanticJobReceipts(job, reply)
		want := "pass"
		if wrong {
			want = "manual"
		}
		if got := receipts[0].result; got.Status != want {
			t.Fatalf("预期 %s，实际 %+v", want, got)
		}
	}
}

// TestTraceStorageUsesExplicitCloudAndDatabaseDeployment 用途 验证明确写出的同对象云平台及数据库可补足 R04 的存储出处。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceStorageUsesExplicitCloudAndDatabaseDeployment(t *testing.T) {
	const key = "report_data_storage_location"
	spec := checkpointRegistration{"carried_data", key, aiExtract, bundleE, onReport, "R04-03"}
	doc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx"}
	const cloud = "公共服务系统部署在本单位私有云平台"
	for _, tc := range []struct {
		text string
		pass bool
	}{
		{cloud + "，采用分层架构；持久层位于内网，提供关系型数据库、缓存与对象存储。", true},
		{cloud + "，采用分层架构；持久层位于内网，提供缓存和消息转发服务。", false},
		{"其他业务系统部署在本单位私有云平台；持久层位于内网，提供关系型数据库。", false},
	} {
		ref := doc.evidenceAt("第 9 段", tc.text)
		ref.WordAnchor.Paragraph = 9
		src := preparedSource{Ref: ref, Prompt: promptSource{Text: tc.text,
			Metadata: &sourceMetadata{ObjectID: "object", DocType: report, SectionCode: "R02"}}}
		job := semanticJob{owner: "object", compact: true, docs: []Document{doc}, sources: []preparedSource{src},
			summary: &semanticObjectSummary{Name: "公共服务系统"}}
		if _, ok := mergedReportReceipt(spec, job); ok != tc.pass {
			t.Errorf("段落 %q 的核验结果为 %t，期望 %t", tc.text, ok, tc.pass)
		}
	}
}

// TestTraceMatrixIgnoresNegatedSubjects 用途 验证排除的侵害客体不会干扰正文与矩阵核对。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceMatrixIgnoresNegatedSubjects(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx", Lines: wordLines([]string{
		"2、业务信息受到破坏时所侵害客体的确定",
		"所侵害的客体是公民、法人和其他组织的合法权益，但不侵害社会秩序、公共利益。",
		"3、业务信息受到破坏时对侵害客体的侵害程度的确定",
		"上述结果属于严重损害，工作职能受到严重影响。",
	})}
	for _, coords := range [][2]int{{0, 1}, {2, 0}, {2, 1}} {
		cell := &matrixCell{Table: 1, X: coords[0], Y: coords[1], DirectFill: "A6A6A6"}
		cell.ActualText = matrixFixedText(cell)
		doc.Lines = append(doc.Lines, Line{Text: cell.ActualText, Matrix: cell})
	}
	if found, agrees := causalMatrixAgreement(doc, "R08"); !found || !agrees {
		t.Fatalf("正文明确否定其他客体，矩阵应核对通过：found=%t agrees=%t", found, agrees)
	}
}
