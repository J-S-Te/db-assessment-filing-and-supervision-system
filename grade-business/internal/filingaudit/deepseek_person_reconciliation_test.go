package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestSummaryKeepsVerifiedPersonnelAfterWindowReview 用途 验证终审保留表一 08 与 R05
// 的实证姓名比对，并留存前序备案表窗口的六条引文。
// 参数 t 为测试上下文。
// 返回值 无。
func TestSummaryKeepsVerifiedPersonnelAfterWindowReview(t *testing.T) {
	files := personnelReviewFiles()
	formDoc := files[0].doc
	refs := make([]Evidence, 0, 6)
	for _, line := range formDoc.Lines[2:8] {
		refs = append(refs, filingLineEvidence(formDoc, line, line.Text))
	}
	files[0].checks = append(files[0].checks, Result{
		RuleID: "responsible_person", Status: "fail", Evidence: refs,
		Message: "表一 06 未见单位负责人实际职务；表一 06 单位负责人需进一步确认；" +
			"表一 06 单位负责人职务待核；请确认 06 负责人职责；" +
			"表一 08 姓名待凭 R05 核对。【待核实】请核对本项实际字段与原件依据。",
	})
	got := runPersonnelSummary(t, files, "pass",
		"【已核对】表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。")
	if got.Status != "pass" || strings.Contains(got.Message, "单位负责人") ||
		strings.Contains(got.Message, "证据") || !strings.Contains(got.Message, "姓名一致") {
		t.Fatalf("备案表 06 不应覆盖已经核对的姓名比对：%s / %s", got.Status, got.Message)
	}
	for _, ref := range refs {
		if !slices.Contains(got.Evidence, ref) {
			t.Errorf("丢失备案表窗口引文 %s", ref.Location)
		}
	}
	if !slices.ContainsFunc(got.Evidence, func(ref Evidence) bool { return ref.AttachmentID == "report" }) {
		t.Fatal("丢失报告侧姓名引文")
	}
}

// TestSummaryAcceptsOtherCandidateMatchingReportSupervisor 用途 验证模型只比较表一 08 而报姓名不一致时，
// 终审按备案表另一候选栏目与报告一致判定通过，并指明通过的栏目。
// 参数 t 为报告主管人员分别与 06、10 一致的合成材料测试上下文。
// 返回值 无。
func TestSummaryAcceptsOtherCandidateMatchingReportSupervisor(t *testing.T) {
	for _, tc := range []struct {
		name, contact, unitHead, reportName, dataContact, matched string
	}{
		{name: "06 单位负责人与报告一致", contact: "网络安全责任部门联系人 姓名 孙样",
			unitHead: "单位负责人姓名：赵样", reportName: "赵样", matched: "06 单位负责人"},
		{name: "10 数据安全管理部门联系人与报告一致", contact: "网络安全责任部门联系人 姓名 孙样",
			dataContact: "数据安全管理部门联系人 姓名 赵样", matched: "10 数据安全管理部门联系人"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := personnelReviewFiles()
			formDoc := &files[0].doc
			formDoc.Lines[2].Text = tc.contact
			if tc.unitHead != "" {
				formDoc.Lines[3].Text = tc.unitHead
			}
			if tc.dataContact != "" {
				formDoc.Lines = append(formDoc.Lines, Line{Location: "第 20 段", Text: tc.dataContact})
			}
			ref := filingLineEvidence(*formDoc, formDoc.Lines[2], formDoc.Lines[2].Text)
			files[0].checks[0].Evidence = []Evidence{ref}
			files[0].checks[0].findings[0].Evidence = []Evidence{ref}
			files[1].doc.Lines[2].Text = "由赵样为直接负责的主管人员。"
			got := runPersonnelSummary(t, files, "fail",
				"备案表表一 08 联系人与定级报告 R05 直接负责的主管人员姓名不一致。")
			if got.Status != "pass" || !strings.Contains(got.Message, tc.matched) || !strings.Contains(got.Message, "姓名一致") {
				t.Fatalf("其他候选栏目与报告一致时应通过：%s / %s", got.Status, got.Message)
			}
		})
	}
}

// TestSummaryKeepsOnlyApplicablePersonnelChecks 用途 验证暂停的专家附件不会遮盖人员姓名及报告职责结论。
// 参数 t 为测试上下文。
// 返回值 无。
func TestSummaryKeepsOnlyApplicablePersonnelChecks(t *testing.T) {
	for _, tc := range []struct {
		name, expected, separateFinding string
		expert                          bool
	}{
		{name: "无专家附件", expected: "pass"},
		{name: "专家附件已暂停", expert: true, expected: "pass"},
		{name: "独立职责缺陷", expected: "fail", separateFinding: "安全工作应急巡检职责未明确"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := personnelReviewFiles()
			if tc.expert {
				files = append(files, reviewedDocument{doc: auditFixture(
					ExpertOpinion, "专家意见.docx", "专家意见书签字位置不可辨。")})
			}
			if tc.separateFinding != "" {
				ref := filingLineEvidence(files[1].doc, files[1].doc.Lines[3], files[1].doc.Lines[3].Text)
				issue := reviewFinding{Kind: "defect", Field: "incident_duty", Code: "R05",
					Text: tc.separateFinding, Evidence: []Evidence{ref}}
				files[1].checks = append(files[1].checks,
					Result{RuleID: "responsible_person", Status: "fail", Message: tc.separateFinding,
						Evidence: []Evidence{ref}, findings: []reviewFinding{issue}})
			}
			got := runPersonnelSummary(t, files, "manual",
				"专家签字未见原件图像支撑，需人工核验。专家意见的签字位置需查看原件。"+
					"【已核对】表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。")
			if got.Status != tc.expected || !strings.Contains(got.Message, "姓名一致") {
				t.Errorf("主管人员结论不正确：%s / %s", got.Status, got.Message)
			}
			if strings.Contains(got.Message, "专家签字") || strings.Contains(got.Message, "专家意见") {
				t.Errorf("暂停的材料仍留下辅助核验意见：%s", got.Message)
			}
			if tc.separateFinding != "" && !slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
				return finding.Kind == "defect" && finding.Field == "incident_duty"
			}) {
				t.Fatal("丢失独立的报告职责缺陷")
			}
			if slices.ContainsFunc(got.findings, func(finding reviewFinding) bool {
				return finding.Field == "responsibility_contact_name" && finding.Kind == "pending"
			}) {
				t.Error("仅备案表缺另一侧材料的旧待核覆盖了双边核对结论")
			}
		})
	}
}

// TestPreserveVerifiedPersonnelKeepsIndependentPending 用途 保留定位在其他材料、
// 适用原图或尚无法对应字段的真正待核。
// 参数 t 为测试上下文。
// 返回值 无。
func TestPreserveVerifiedPersonnelKeepsIndependentPending(t *testing.T) {
	other := Evidence{AttachmentID: "other", FileName: "other.docx", Location: "第 2 段", Quote: "其他对象"}
	image := Evidence{AttachmentID: "report", FileName: "report.docx", Location: "第 3 段",
		Quote: "专家签字位置局部不可辨", Kind: "image_location"}
	for _, tc := range []struct {
		name, message string
		evidence      []Evidence
		findings      []reviewFinding
	}{
		{name: "其他对象的姓名待核", message: "另有人员信息待核。",
			findings: []reviewFinding{{Kind: "pending", Field: personnelContactField,
				Subject: "其他对象", Evidence: []Evidence{other}}}},
		{name: "同份报告中实际签字位置", message: "专家签字局部不可辨。",
			evidence: []Evidence{image}},
		{name: "无逐件出处的通用证据待核", message: "【待核实】请核对本项实际字段与原件依据。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := []Result{{RuleID: "responsible_person", Status: "manual", Message: tc.message,
				Evidence: tc.evidence, findings: tc.findings}}
			preserveVerifiedPersonnel(checks, personnelReviewFiles())
			check := checks[0]
			if check.Status != "manual" || !strings.Contains(check.Message, tc.message) || len(check.findings) != len(tc.findings) {
				t.Fatalf("独立待核被错误清理：%s / %s", check.Status, check.Message)
			}
			for _, evidence := range tc.evidence {
				if !slices.Contains(check.Evidence, evidence) {
					t.Fatal("丢失独立待核的原图依据")
				}
			}
		})
	}
}

// TestPreserveVerifiedPersonnelClosesMissingReportFinding 用途 验证有名称的旧单件待核
// 只能由同一备案表同一姓名单元格和已读报告精确消除。
// 参数 t 为测试上下文。
// 返回值 无。
func TestPreserveVerifiedPersonnelClosesMissingReportFinding(t *testing.T) {
	files := personnelReviewFiles()
	formDoc := files[0].doc
	contact := formDoc.Lines[2]
	ref := filingLineEvidence(formDoc, contact, "姓名 赵样")
	for _, tc := range []struct {
		name, attachment, location, quote, extra string
		closed                                   bool
	}{
		{name: "同一备案表的同一姓名已补齐报告", closed: true},
		{name: "其他附件", attachment: "other-form"},
		{name: "同表其他位置", location: "第 26 段"},
		{name: "只引栏目未引用姓名", quote: "网络安全责任部门联系人"},
		{name: "还包含独立职责待核", extra: "主管人员的巡检职责也待核。"},
		{name: "同名但明确是另一对象", extra: "另一对象仍待确认。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := ref
			if tc.attachment != "" {
				old.AttachmentID = tc.attachment
			}
			if tc.location != "" {
				old.Location = tc.location
			}
			if tc.quote != "" {
				old.Quote = tc.quote
			}
			finding := reviewFinding{Kind: "pending", Code: "R05", Field: personnelContactField,
				Subject: "模型沿用的系统名称", Evidence: []Evidence{old},
				Text: "表一08为赵样，定级报告未提供，待核对R05直接负责的主管人员姓名是否相同。" + tc.extra}
			checks := []Result{{RuleID: "responsible_person", Status: "manual",
				Message:  "【已核对】表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。",
				findings: []reviewFinding{finding}, Evidence: []Evidence{old}}}
			preserveVerifiedPersonnel(checks, files)
			reconciled := checks[0]
			if got := reconciled.Status == "pass" && len(reconciled.findings) == 0; got != tc.closed {
				t.Errorf("旧待核关闭状态 %v，期望 %v；规则状态 %s，待核数 %d",
					got, tc.closed, reconciled.Status, len(reconciled.findings))
			}
			if !slices.Contains(reconciled.Evidence, old) {
				t.Error("旧原文引文丢失")
			}
		})
	}
}

// TestPreserveVerifiedPersonnelClosesPairedNameReminder 用途 复现已确认的姓名
// 被单件引用表一 08 的栏名和值格所产生的待比对提示覆盖。
// 参数 t 为合成同对象双边材料及已保存待比对提示的测试上下文。
// 返回值 无。
func TestPreserveVerifiedPersonnelClosesPairedNameReminder(t *testing.T) {
	files := personnelReviewFiles()
	line := files[0].doc.Lines[2]
	actual := filingLineEvidence(files[0].doc, line, "赵样")
	heading := filingLineEvidence(files[0].doc, line, "网络安全责任部门联系人")
	for _, tc := range []struct {
		name, quote, extra string
		want               string
	}{
		{name: "已识别栏名和姓名值", want: "pass"},
		{name: "另有职责的待核", extra: "安全响应职责也需核实。", want: "manual"},
		{name: "其他角色的引文", quote: "数据安全管理部门联系人", want: "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			head := heading
			if tc.quote != "" {
				head.Quote = tc.quote
			}
			checks := []Result{{RuleID: "responsible_person", Status: "manual",
				Message: "【已核对】表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。",
				findings: []reviewFinding{{Kind: "pending", Field: personnelContactField,
					Subject: "合成档案系统", Evidence: []Evidence{head, actual},
					Text: "表一08姓名为赵样，待与定级报告R05直接负责的主管人员姓名比对。" + tc.extra}}}}
			PublishVerifiedPersonnel(checks, []Document{files[0].doc, files[1].doc})
			got := checks[0]
			if got.Status != tc.want {
				t.Fatalf("姓名规则状态 %s，期望 %s", got.Status, tc.want)
			}
			if tc.want == "pass" && (!slices.Contains(got.Evidence, actual) ||
				!slices.ContainsFunc(got.Evidence, func(e Evidence) bool { return e.AttachmentID == "report" })) {
				t.Fatal("应保留双边实际姓名证据")
			}
		})
	}
}

// TestSummarySeparatesContactFromUnscopedExpertSignature 用途 重现姓名已确认但
// 模型把缺少未纳入的专家签字图写入同一结构化待核的情况。
// 参数 t 为测试上下文。
// 返回值 无。
func TestSummarySeparatesContactFromUnscopedExpertSignature(t *testing.T) {
	for _, tc := range []struct {
		name, text, subject string
		otherRef            bool
		expert              bool
		want                string
	}{
		{name: "缺少无适用范围的附件", want: "pass"},
		{name: "存在已暂停的专家意见附件", expert: true, want: "pass"},
		{name: "姓名并非一致", text: "双方姓名不一致，但专家签字原件图像未提供，签字需人工复核。", want: "manual"},
		{name: "另有职责未核", text: "双方姓名均为“赵样”，但专家签字原件图像未提供，职责也待核。", want: "manual"},
		{name: "另一个段落", otherRef: true, want: "manual"},
		{name: "实际另一对象名称", subject: "另一档案管理平台", want: "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := personnelReviewFiles()
			doc := files[1].doc
			line := doc.Lines[2]
			if tc.otherRef {
				line = doc.Lines[3]
			}
			ref := filingLineEvidence(doc, line, line.Text)
			note := tc.text
			if note == "" {
				note = "双方姓名均为“赵样”，但专家签字原件图像未提供，签字需人工复核。"
			}
			subject := tc.subject
			if subject == "" {
				subject = "合成档案系统"
			}
			finding := reviewFinding{Kind: "pending", Field: personnelContactField, Code: "R05",
				Subject: subject, Text: note, Evidence: []Evidence{ref}}
			files[1].checks[0].findings = append(files[1].checks[0].findings, finding)
			if tc.expert {
				files = append(files, reviewedDocument{doc: auditFixture(
					ExpertOpinion, "专家意见.docx", "专家意见书签字位置不可辨。")})
			}
			check := runPersonnelSummary(t, files, "manual", "专家签字原件图像未提供，签字需人工复核。"+
				"【已核对】表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。")
			if check.Status != tc.want {
				t.Fatalf("主管人员状态 %s，期望 %s。保留事项数 %d", check.Status, tc.want, len(check.findings))
			}
			if tc.want == "pass" && len(check.Evidence) < 2 {
				t.Fatal("姓名通过缺少双方原文字段")
			}
		})
	}
}

// TestSummaryKeepsMatchedNamesWhenFindingCitesDataOfficer 用途 防止表六负责人的
// 引文覆盖已依据备案表一 08 和报告 R05 核对的主管人员姓名。
// 参数 t 为双边原文和终审模型的回归测试上下文。
// 返回值 无。
func TestSummaryKeepsMatchedNamesWhenFindingCitesDataOfficer(t *testing.T) {
	for _, tc := range []struct {
		name, extra, subject string
		otherRef, legacy     bool
		want                 string
	}{
		{name: "错引已填表六05", want: "pass"},
		{name: "旧 Word 分段且无物理单元格", legacy: true, want: "pass"},
		{name: "另有职责待核", extra: "；主管人员应急职责未填写。", want: "manual"},
		{name: "未定位同一表六角色", otherRef: true, want: "manual"},
		{name: "明确是另一套原件的姓名", subject: "另一定级对象", want: "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := personnelReviewFiles()
			formDoc := &files[0].doc
			formDoc.Lines = append(formDoc.Lines, Line{Location: "第 40 段", Text: "表六（1/1）数据摸底调查表"},
				Line{Location: "第 41 段", Text: "05 数据安全负责人"},
				Line{Location: "第 42 段", Text: "钱样"})
			last := len(formDoc.Lines) - 1
			if !tc.legacy {
				formDoc.Lines[last-1].FormRow = &filingFormRow{Table: 6, Cells: []filingFormCell{
					{Text: "05 数据安全负责人", Line: last - 1, End: last - 1, Location: "第 41 段"},
					{Text: "钱样", Line: last, End: last, Location: "第 42 段"},
				}}
			}
			ref := filingLineEvidence(*formDoc, formDoc.Lines[last], "钱样")
			if tc.otherRef {
				ref.Location = "第 77 段"
			}
			subject := tc.subject
			if subject == "" {
				subject = "合成档案系统（备案对象）"
			}
			finding := reviewFinding{Kind: "pending", Field: personnelContactField, Subject: subject,
				Text:     "双方姓名均未提供，无法核对一致；表六05数据安全负责人钱样不能替代。" + tc.extra,
				Evidence: []Evidence{ref}}
			files[0].checks[0].findings = append(files[0].checks[0].findings, finding)
			check := runPersonnelSummary(t, files, "pass",
				"【已核对】表一 08 联系人与报告 R05 直接负责的主管人员姓名一致。")
			if check.Status != tc.want {
				t.Fatalf("主管人员状态 %s，期望 %s。保留事项数 %d", check.Status, tc.want, len(check.findings))
			}
			if tc.want == "pass" && (!slices.ContainsFunc(check.Evidence, func(e Evidence) bool { return e.AttachmentID == "form" && e.Location != ref.Location }) ||
				!slices.ContainsFunc(check.Evidence, func(e Evidence) bool { return e.AttachmentID == "report" })) {
				t.Fatal("已核对姓名缺少两侧可引用原文")
			}
		})
	}
}

// personnelReviewFiles 用途 构造已完成逐件审核、主管人员姓名一致的同对象主材料。
// 参数 无。
// 返回值 一份备案表和一份定级报告。
func personnelReviewFiles() []reviewedDocument {
	formDoc := auditFixture(form, "form.docx", "定级对象名称：合成档案系统", "本次备案的定级对象数量：1个",
		"网络安全责任部门联系人 姓名 赵样", "单位负责人姓名：钱样", "主管部门名称：合成单位",
		"单位负责人职务：部门领导", "对接部门名称：合成保障室", "日常联系电话：空白")
	reportDoc := auditFixture(report, "report.docx", "定级对象名称：合成档案系统", "（五）安全责任",
		"由赵样为直接负责的主管人员。", "安全工作应急巡检职责未明确。")
	formDoc.AttachmentID, reportDoc.AttachmentID = "form", "report"
	ref := filingLineEvidence(formDoc, formDoc.Lines[2], formDoc.Lines[2].Text)
	return []reviewedDocument{
		{doc: formDoc, checks: []Result{
			{RuleID: "responsible_person", Status: "manual", Evidence: []Evidence{ref},
				findings: []reviewFinding{{Kind: "pending", Field: "responsibility_contact_name",
					Text: "仅有备案表，无法与定级报告 R05 核对姓名。", Evidence: []Evidence{ref}}}},
		}},
		{doc: reportDoc, checks: []Result{{RuleID: "responsible_person", Status: "pass",
			Message: "报告已填写主管人员。"}}},
	}
}

// runPersonnelSummary 用途 通过回环模型服务执行真实终审入口。
// 参数 t、files、status、message 为测试上下文、原件和模型主管人员回包。
// 返回值 服务端落定的主管人员规则结论。
func runPersonnelSummary(t *testing.T, files []reviewedDocument, status, message string) Result {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire completionInput
		if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 {
			t.Error("无法读取终审请求")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input summaryInput
		payload, _ := wire.Messages[1].Content.(string)
		if json.Unmarshal([]byte(payload), &input) != nil {
			t.Error("无法读取终审规则和来源")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items := make([]aiItem, 0, len(input.Rules))
		for _, rule := range input.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "需核实原件。"}
			if rule.ID == "responsible_person" {
				item.Status, item.Message = status, message
				for _, source := range input.Sources {
					if strings.Contains(source.Text, "联系人 姓名") ||
						strings.Contains(source.Text, "为直接负责的主管人员") {
						item.Evidence = append(item.Evidence, aiCitation{SourceID: source.ID, Quote: source.Text})
					}
				}
			}
			items = append(items, item)
		}
		body, _ := json.Marshal(map[string][]aiItem{"items": items})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": string(body)},
		}}})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	results, err := model.summarizeReviews(t.Context(), files, Unit{}, nil)
	if err != nil {
		t.Fatalf("终审回归没有完成：%v", err)
	}
	index := slices.IndexFunc(results, func(result Result) bool { return result.RuleID == "responsible_person" })
	if index < 0 {
		t.Fatal("终审漏掉主管人员")
	}
	return results[index]
}
