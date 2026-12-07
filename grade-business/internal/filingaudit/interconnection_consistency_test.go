package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFilingInterconnectionConsistency 用途 核对表二与报告的互联冲突、相容和缺证边界。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingInterconnectionConsistency(t *testing.T) {
	for _, test := range []struct {
		name, selected, statement, status string
	}{
		{"绝对无互联和实际勾选冲突", "☑3与本单位其他系统连接（资产管理系统）", "本系统与其他系统无网络互联。", "issue_found"},
		{"正文简写无互联也是明确声明", "☑3与本单位其他系统连接", "本系统无网络互联。", "issue_found"},
		{"独立对象可以互联", "☑3与本单位其他系统连接（资产管理系统）", "本系统为独立定级对象。本系统通过专线与资产管理系统连接。", "checked"},
		{"无互联网仍可走专网", "☑3与本单位其他系统连接（资产管理系统）", "本系统不接入互联网。本系统通过专线与资产管理系统连接。", "checked"},
		{"外部单位无交互与同单位互联相容", "☑3与本单位其他系统连接（资产管理系统）", "本系统与外部单位无数据交互。本系统通过专线与资产管理系统连接。", "checked"},
		{"表中已选但报告只预留接口", "☑3与本单位其他系统连接", "本系统预留接口。", "insufficient_evidence"},
		{"勾选无法确认时提示核对", "□3与本单位其他系统连接（资产管理系统）", "本系统通过专线与资产管理系统连接。", "insufficient_evidence"},
		{"只有模板未勾选不算冲突", "□3与本单位其他系统连接（资产管理系统）", "本系统与其他系统无网络互联。", ""},
		{"明确无互联与当前专线冲突", "无", "本系统通过专线与资产管理系统连接。", "issue_found"},
		{"明确无互联与拟建设计划相容", "无", "本系统计划通过专线与资产管理系统连接。", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc := interconnectionTestForm(test.selected, "表二 07 填写格", 1)
			reportDoc := interconnectionTestReport("备案业务系统", test.statement)
			docs := []Document{formDoc, reportDoc}
			checks := Evaluate(docs, Unit{}, time.Time{})
			plan := PlanInterconnectionSubchecks(docs, nil)
			ApplyProvenFieldSubchecks(checks, plan)
			coverage := AuditCoverage(docs, BatchResult{}, checks, true)
			index := slices.IndexFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
				return check.Key == "filing_interconnection_consistency"
			})
			if test.status == "" && index < 0 {
				return
			}
			if index < 0 {
				t.Fatalf("缺少状态为 %q 的互联回执", test.status)
			}
			if coverage.Subchecks[index].Status != test.status {
				t.Fatalf("互联核验期望 %q，实际 %+v", test.status, coverage.Subchecks[index])
			}
			if test.status == "issue_found" {
				assertInterconnectionIssue(t, checks, coverage, test.selected, test.statement)
			}
		})
	}
}

// TestInterconnectionEvidenceUsesWordCell 用途 通过正式 Word 解析确认勾选的实际值格是冲突依据。
// 参数 t 为测试上下文。
// 返回值 无。
func TestInterconnectionEvidenceUsesWordCell(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"01 定级对象名称", "备案业务系统"},
		{"07 网络互联情况", "□1与其他行业系统连接 ☑3与本单位其他系统连接（资产管理系统）"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	formDoc := parseSyntheticFilingDocx(t, markup.String())
	reportDoc := interconnectionTestReport("备案业务系统", "本系统无网络互联。")
	docs := []Document{formDoc, reportDoc}
	coverage := &Coverage{Subchecks: PlanInterconnectionSubchecks(docs, nil)}
	AttachWordEvidenceAnchors(docs, nil, coverage, nil)
	if len(coverage.Subchecks) != 1 || !hasConfirmedInterconnection(coverage.Subchecks) {
		t.Fatalf("应从实际勾选值格记录一条互联冲突，实际 %+v", coverage.Subchecks)
	}
	if !slices.ContainsFunc(coverage.Subchecks[0].Evidence, func(ref Evidence) bool {
		return ref.AttachmentID == formDoc.AttachmentID && ref.WordAnchor.Column == 2 &&
			ref.Quote == "☑3与本单位其他系统连接（资产管理系统）"
	}) {
		t.Fatalf("缺少原始值格的坐标和实际勾选，实际 %+v", coverage.Subchecks[0].Evidence)
	}
}

// interconnectionTestForm 用途 构造包含真实段落来源的表二 07 原件。
// 参数 selected 为实际单元格内容，location 为实填格定位，page 为物理表号。
// 返回值 可通过备案表行定位读取的 Word 原件。
func interconnectionTestForm(selected, location string, page int) Document {
	const label = "07 网络互联情况"
	const name = "备案业务系统"
	row := &filingFormRow{Table: 2, Page: page, Cells: []filingFormCell{
		{Text: label, Line: 0, End: 1, Location: location + " 栏名"},
		{Text: selected, Line: 1, End: 2, Location: location},
	}}
	nameRow := &filingFormRow{Table: 2, Page: page, Cells: []filingFormCell{
		{Text: "01 定级对象名称", Line: 2, End: 3, Location: "表二 01 栏名"},
		{Text: name, Line: 3, End: 4, Location: "表二 01 填写格"},
	}}
	return Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", Lines: []Line{
		{Text: label, Location: row.Cells[0].Location, FormRow: row},
		{Text: selected, Location: location},
		{Text: nameRow.Cells[0].Text, Location: nameRow.Cells[0].Location, FormRow: nameRow},
		{Text: name, Location: nameRow.Cells[1].Location},
	}}
}

// interconnectionTestReport 用途 构造一份明确写明定级对象的合成 Word 报告。
// 参数 name、statement 为报告所写定级对象及待核声明。
// 返回值 具有对象归属与可追溯互联原文的报告。
func interconnectionTestReport(name, statement string) Document {
	return Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx",
		Lines: []Line{{Location: "第 1 段", Text: "定级对象名称：" + name}, {Location: "第 8 段", Text: statement}}}
}

// TestInterconnectionRequiresSameObject 用途 检查不同对象、未确认配对、批次中有未读表或重复表二。
// 参数 t 为测试上下文。
// 返回值 无。
func TestInterconnectionRequiresSameObject(t *testing.T) {
	formDoc := interconnectionTestForm("无", "表二 07 填写格", 1)
	const positive = "本系统通过专线与资产管理系统连接。"
	other := interconnectionTestReport("另一业务系统", positive)
	if plan := PlanInterconnectionSubchecks([]Document{formDoc, other}, nil); len(plan) != 1 ||
		plan[0].Status != "insufficient_evidence" {
		t.Fatalf("不同对象仅应提示核实归属，实际 %+v", plan)
	}
	current := interconnectionTestReport("备案业务系统", positive)
	earlier := current
	earlier.Lines = append(slices.Clone(earlier.Lines), Line{Text: "定级时间：2025年3月5日", Location: "旧定级时间"})
	currentForm := formDoc
	currentForm.Lines = append(slices.Clone(formDoc.Lines), Line{Text: "定级时间：2026年3月5日", Location: "本次定级时间"})
	if plan := PlanInterconnectionSubchecks([]Document{currentForm, earlier}, nil); len(plan) != 1 ||
		plan[0].Status != "insufficient_evidence" {
		t.Fatalf("两份原件实际定级日期不同应核对时点，实际 %+v", plan)
	}
	unreadable := Document{Kind: form, AttachmentID: "other-form", FileName: "另一备案表.docx", UnreadableReason: "无法读取"}
	if plan := PlanInterconnectionSubchecks([]Document{formDoc, current, unreadable}, nil); hasConfirmedInterconnection(plan) {
		t.Fatalf("多份未配对的表不能形成互联矛盾，实际 %+v", plan)
	}
	repeated := interconnectionTestForm("☑3与本单位其他系统连接", "另一表二 07 填写格", 2)
	formDoc.Lines = append(formDoc.Lines, repeated.Lines...)
	if plan := PlanInterconnectionSubchecks([]Document{formDoc, current}, nil); hasConfirmedInterconnection(plan) {
		t.Fatalf("同份原件中的不同物理表二不能拼接，实际 %+v", plan)
	}
}

// TestInterconnectionRequiresDirectTopologyObservation 用途 核对完整图像观察经检查点回读后才能参与冲突判断。
// 参数 t 为测试上下文。
// 返回值 无。
func TestInterconnectionRequiresDirectTopologyObservation(t *testing.T) {
	formDoc := interconnectionTestForm("无", "表二 07 填写格", 1)
	reportDoc := interconnectionTestReport("备案业务系统", "")
	image := Image{RuleID: "assets", Approved: true, Topology: true,
		Location: "第 8 段 · 拓扑原图", Data: []byte("合成的已批准裁切")}
	reportDoc.Images = []Image{image}
	docs := []Document{formDoc, reportDoc}
	const actual = "本系统通过专线与资产管理系统连接"
	for _, test := range []struct {
		name, value, status, caption string
		approved, expected           bool
	}{
		{"当前完整观察", actual, topologyObserved, "图 1 现状网络拓扑图", true, true},
		{"示例拓扑的后半句被引用", "此图仅为示例：" + actual, topologyObserved, "", true, false},
		{"原图说明为历史拓扑", actual, topologyObserved, "图 1 改造前网络拓扑图", true, false},
		{"读不全时没有反证", actual, topologyPartial, "", true, false},
		{"已被撤销审批的图", actual, topologyObserved, "", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			report := reportDoc
			report.Images = slices.Clone(reportDoc.Images)
			report.Images[0].Approved = test.approved
			report.Lines = append(slices.Clone(reportDoc.Lines), Line{Location: "第 9 段", Text: test.caption})
			docs := []Document{docs[0], report}
			ref := imageObservationSource(report, image, 0, visualObservation{Status: test.status, Value: test.value})
			citation := ref.Ref
			citation.Kind, citation.Quote = "image", actual
			checks := attachTopologyReview(report, []Result{{RuleID: "assets", Evidence: []Evidence{citation}}},
				[]preparedSource{*ref}, test.status)
			raw, err := json.Marshal(BatchResult{Checks: checks, TopologyObservations: directTopologyObservations(checks)})
			if err != nil {
				t.Fatal(err)
			}
			var batch BatchResult
			if err := json.Unmarshal(raw, &batch); err != nil {
				t.Fatal(err)
			}
			plan := PlanInterconnectionSubchecks(docs, batch.TopologyObservations)
			if hasConfirmedInterconnection(plan) != test.expected {
				t.Fatalf("直接观察产生的互联确认应为 %t，实际 %+v", test.expected, plan)
			}
		})
	}
}

// TestModelInterconnectionClaimRequiresRecalculation 用途 验证结构化与旧式模型输出都不能独立证明互联矛盾。
// 参数 t 为测试上下文。
// 返回值 无。
func TestModelInterconnectionClaimRequiresRecalculation(t *testing.T) {
	const quote = "本系统不接入互联网"
	const message = "R03-05 报告写未连接互联网，与备案表的专线接入不符"
	doc := interconnectionTestReport("备案业务系统", quote)
	source := aiSource(1, doc, "第 8 段")
	source.Prompt.Text = quote
	index := map[string]preparedSource{source.Prompt.ID: source}
	evidence := []aiCitation{{SourceID: source.Prompt.ID, Quote: quote}}
	for _, field := range []string{"", interconnectionConsistencyField, filingInterconnectionField} {
		item := aiItem{RuleID: "business_description", Status: "fail", Message: message, Evidence: evidence}
		if field != "" {
			item.Findings = []aiFinding{{Kind: "defect", Field: field, Code: "R03", Text: message, Evidence: evidence}}
		}
		result := verifiedAIItem(item, index)
		if result.Status != "manual" || slices.ContainsFunc(AuditIssues([]Result{result}, nil), func(issue Issue) bool {
			return issue.Status == "confirmed"
		}) {
			t.Fatalf("模型字段 %q 单独输出时应待核，实际 %+v", field, result)
		}
	}
}

// hasConfirmedInterconnection 用途 检查测试计划是否包含确定的正反互联证据。
// 参数 plan 为本地规则生成的子项。
// 返回值 发现已证实互联矛盾时为真。
func hasConfirmedInterconnection(plan []AuditSubcheck) bool {
	return slices.ContainsFunc(plan, func(item AuditSubcheck) bool {
		return item.Key == interconnectionConsistencyField && item.Status == "issue_found"
	})
}

// assertInterconnectionIssue 用途 确认问题入现有业务规则并保留两边原文。
// 参数 t 为测试上下文，checks 和 coverage 为审核结果，formQuote 和 reportQuote 为原文。
// 返回值 无。
func assertInterconnectionIssue(t *testing.T, checks []Result, coverage *Coverage, formQuote, reportQuote string) {
	t.Helper()
	for _, issue := range AuditIssues(checks, coverage) {
		if issue.RuleID != "business_description" || issue.Field != "filing_interconnection_consistency" {
			continue
		}
		if issue.Kind != "cross_defect" || len(issue.Evidence) != 2 {
			t.Fatalf("互联问题应包含双边依据，实际 %+v", issue)
		}
		for attachment, quote := range map[string]string{"form": formQuote, "report": reportQuote} {
			if !slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == attachment && ref.Location != "" && ref.Quote != "" &&
					strings.Contains(evidenceQuote(quote), ref.Quote)
			}) {
				t.Fatalf("缺少 %s 原件的逐字引文，实际 %+v", attachment, issue.Evidence)
			}
		}
		return
	}
	t.Fatal("现有业务描述规则未登记证实的互联冲突")
}

// TestInterconnectionPendingKeepsPairedReportDatabaseEvidence 用途 验证已定位的报告对端可用于待核。
// 参数 t 为同对象的两份材料分别使用不同对端名称的测试上下文。
// 返回值 无。只保留当前报告实写的连接原文，未知同一性继续待核。
func TestInterconnectionPendingKeepsPairedReportDatabaseEvidence(t *testing.T) {
	formDoc := interconnectionTestForm(
		"☑3与本单位其他系统连接（医院信息管理系统V4.0）", "表二 07 填写格", 1)
	reportDoc := interconnectionTestReport("备案业务系统", "（三）承载业务")
	reportDoc.Lines = append(reportDoc.Lines,
		Line{Location: "第 14 段", Text: "该定级为独立业务系统，通过行业云内网络与基层智慧医疗系统数据库互联，实时调取业务数据。"},
		Line{Location: "第 85 段", Text: "本系统通过卫生专网访问区级基层智慧医疗系统数据库。"},
		Line{Location: "第 86 段", Text: "本系统拟通过专线访问规划系统数据库。"},
	)
	coverage := AuditCoverage([]Document{formDoc, reportDoc}, BatchResult{}, nil, true)
	at := slices.IndexFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return check.Key == interconnectionConsistencyField
	})
	if at < 0 {
		t.Fatal("应保留互联对端核验回执")
	}
	got := coverage.Subchecks[at]
	if got.Status != "insufficient_evidence" || !strings.Contains(got.Message, "是否为同一对端") {
		t.Fatalf("对端无法对应时继续待核：%+v", got)
	}
	want := []Evidence{
		formDoc.evidenceAt("表二 07 填写格", "☑3与本单位其他系统连接（医院信息管理系统V4.0）"),
		reportDoc.evidenceAt("第 14 段", "通过行业云内网络与基层智慧医疗系统数据库互联"),
		reportDoc.evidenceAt("第 85 段", "本系统通过卫生专网访问区级基层智慧医疗系统数据库"),
	}
	if !slices.Equal(got.Evidence, want) {
		t.Fatalf("应保留备案表和报告的实际引文，计划中的数据库不参与：%+v", got.Evidence)
	}

	reportDoc.Lines = append(reportDoc.Lines, Line{Location: "第 87 段", Text: "本系统与基层智慧医疗系统互联。"})
	plan := PlanInterconnectionSubchecks([]Document{formDoc, reportDoc}, nil)
	if len(plan) != 1 || plan[0].Status != "insufficient_evidence" || !slices.Contains(plan[0].Evidence, want[1]) {
		t.Fatalf("报告另有明确互联陈述时，不应跳过表中具名对端的待核：%+v", plan)
	}

	reportDoc.Lines = append(reportDoc.Lines, Line{
		Location: "第 88 段", Text: "本系统与医院信息管理系统互联。"})
	withMatch := interconnectionTestForm(
		"☑3与本单位其他系统连接（医院信息管理系统）", "表二 07 填写格", 1)
	plan = PlanInterconnectionSubchecks([]Document{withMatch, reportDoc}, nil)
	if len(plan) != 1 || plan[0].Status != "checked" {
		t.Fatalf("报告已经明确记载表中同一对端时可结清：%+v", plan)
	}
}
