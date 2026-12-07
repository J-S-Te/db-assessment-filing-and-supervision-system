package filingaudit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const savedUnitAction = "补充单位类型法人登记依据"
const savedUnitAction2 = "按法人登记性质确认单位类型改选或补充说明"
const savedIndustryAction = "核对行业类别是否仅勾选一项。"
const savedIndustryAction2 = "按实际所属行业核对行业类别勾选。"
const savedIndustryRecap = "表一13行业类别可见“☑45卫生”，其余分段未见勾选标记，待核对是否仅此一项。"
const savedUnitRecap = "表一12单位类型仅勾选“☑2政府机关”，其是否正确缺少法人登记依据，待核实"

// unitSelectionTestDoc 用途 构造带物理表坐标和跨段选项的合成备案表。
// 参数 industryMark 为银行前的原件符号。
// 返回值 可参与逐项检查和终态对账的 Word 解析结构。
func unitSelectionTestDoc(industryMark string) Document {
	doc := Document{AttachmentID: "form-a", FileName: "synthetic.docx", Kind: form}
	rows := []struct {
		label string
		parts []string
	}{
		{"单位名称", []string{"某银行"}},
		{"单位类型", []string{"□1党委机关 ☑2政府机关 □3事业单位 □4企业 □9其他"}},
		{"行业类别", []string{"□11电信 " + industryMark + "22银行", "☑45卫生", "", "□99其他"}},
	}
	for i, row := range rows {
		start := len(doc.Lines)
		for j, raw := range append([]string{row.label}, row.parts...) {
			col := 2
			if j == 0 {
				col = 1
			}
			doc.Lines = append(doc.Lines, Line{Location: fmt.Sprintf("第 %d 段", len(doc.Lines)+1),
				Text: raw, Structure: &wordLocation{Table: 1, Row: i + 1, Column: col}})
		}
		doc.Lines[start].FormRow = &filingFormRow{Table: 1, Cells: []filingFormCell{
			{Text: row.label, Line: start, End: start + 1, Location: doc.Lines[start].Location},
			{Text: strings.Join(row.parts, " "), Line: start + 1, End: len(doc.Lines),
				Location: doc.Lines[start+1].Location},
		}}
	}
	return doc
}

// TestUnitSelectionTerminalConsolidation 用途 验证两项量化回执和两张带实填的证据不足卡。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestUnitSelectionTerminalConsolidation(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	check := Result{RuleID: UnitInformationRuleID, Status: "fail",
		Message: strings.Join([]string{
			savedUnitRecap, savedIndustryRecap, savedUnitAction, savedUnitAction2,
			savedIndustryAction, savedIndustryAction2,
		}, "\n"),
		findings: []reviewFinding{
			{Kind: "pending", Field: "unit_type", Text: savedUnitRecap,
				Evidence: []Evidence{doc.evidenceAt("第 4 段", "☑2政府机关"), doc.evidenceAt("第 2 段", "某银行")}},
			{Kind: "pending", Field: "industry_category", Text: savedIndustryRecap,
				Evidence: []Evidence{doc.evidenceAt("第 7 段", "☑45卫生")}},
			{Kind: "defect", Field: "filing_unit_credit_code", Text: "统一社会信用代码与名录不一致"},
		}}
	plan := planUnitSelectionSubchecks([]Document{doc})
	if len(plan) != 2 || plan[0].Status != "checked" || plan[1].Status != "checked" {
		t.Fatalf("实填回执 = %+v", plan)
	}
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, nil)
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, nil)
	issues := issuesForCheck(check)
	if len(issues) != 3 {
		t.Fatalf("问题 = %+v", issues)
	}
	for _, tt := range []struct{ field, evidence, reason string }{
		{"unit_type", "第 4 段", "登记"}, {"industry_category", "第 7 段", "行业"},
	} {
		i := slices.IndexFunc(issues, func(issue Issue) bool { return issue.Field == tt.field })
		if i < 0 || issues[i].Status != "pending" || len(issues[i].Evidence) != 1 ||
			issues[i].Evidence[0].Location != tt.evidence || !strings.Contains(issues[i].Message, tt.reason) {
			t.Fatalf("%s = %+v", tt.field, issues)
		}
	}
}

// TestUnitSelectionIncompleteAndIndependentConflict 用途 避免缺行、跨表和独立缺陷被误结清。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestUnitSelectionIncompleteAndIndependentConflict(t *testing.T) {
	for _, name := range []string{"丢段", "错列", "无法辨认选项", "图片可能承载选项", "其他项之后仍有选项", "另一物理表", "另一原件"} {
		t.Run(name, func(t *testing.T) {
			doc := unitSelectionTestDoc("□")
			docs := []Document{doc}
			switch name {
			case "丢段":
				docs[0].Lines = slices.Delete(docs[0].Lines, 5, 6)
			case "错列":
				docs[0].Lines[5].Structure.Column = 4
			case "图片可能承载选项":
				docs[0].Lines[6].WordImages = []string{"word/media/checkbox.png"}
			case "其他项之后仍有选项":
				docs[0].Lines[7].Text, docs[0].Lines[8].Text = "□99其他", "☑50农林牧渔"
				docs[0].Lines[4].FormRow.Cells[1].Text = "□11电信 □22银行 ☑45卫生 □99其他 ☑50农林牧渔"
			case "无法辨认选项":
				docs[0].Lines[5].Text = strings.Replace(docs[0].Lines[5].Text, "□22", "▣22", 1)
				cell := &docs[0].Lines[4].FormRow.Cells[1]
				cell.Text = strings.Replace(cell.Text, "□22", "▣22", 1)
			case "另一物理表":
				docs[0].Lines = append(docs[0].Lines, Line{FormRow: &filingFormRow{
					Table: 1, Page: 1, Cells: []filingFormCell{{Text: "单位名称"}},
				}})
			case "另一原件":
				other := unitSelectionTestDoc("□")
				other.AttachmentID = "form-b"
				docs = append(docs, other)
			}
			check := Result{RuleID: UnitInformationRuleID, Status: "manual", Message: savedIndustryRecap}
			reconcileUnitSelectionTerminalSummary(&check, docs, nil)
			if check.Message != savedIndustryRecap {
				t.Fatalf("不能结清的事项被改写: %q", check.Message)
			}
			if name != "另一原件" && name != "另一物理表" {
				plan := planUnitSelectionSubchecks(docs)
				if len(plan) != 2 || plan[1].Status != "insufficient_evidence" {
					t.Fatalf("缺少完整选项仍产生确定性结果: %+v", plan)
				}
			}
		})
	}

	doc := unitSelectionTestDoc("□")
	independent := "表一13行业类别实填与登记资料明确记载的银行业不一致。"
	otherName := "表一12单位类型仅见“☑2政府机关”，与单位名称“另一法人”的法人登记性质缺少对应依据，待核实。"
	conflict := reviewFinding{Field: "industry_category", Kind: "cross_defect", Text: independent,
		Evidence: []Evidence{doc.evidenceAt("第 7 段", "☑45卫生"),
			{AttachmentID: "official-registry", Location: "第 1 页", Quote: "行业分类：银行业"}}}
	check := Result{RuleID: UnitInformationRuleID, Status: "fail",
		Message:  savedIndustryRecap + "\n" + independent + "\n" + otherName,
		findings: []reviewFinding{conflict}}
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, nil)
	if strings.Contains(check.Message, savedIndustryRecap) || !strings.Contains(check.Message, independent) ||
		!strings.Contains(check.Message, otherName) || len(check.findings) != 1 ||
		check.findings[0].Text != independent || len(check.findings[0].Evidence) != 2 {
		t.Fatalf("独立冲突、证明或另一法人待核被改动: %+v", check)
	}
}

// TestUnitSelectionIndustryMultipleInSameTable 用途 按同张表判定多选，禁止合并两张表的选项。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestUnitSelectionIndustryMultipleInSameTable(t *testing.T) {
	doc := unitSelectionTestDoc("☑")
	multiple := industrySelectionSubchecks(doc)
	if len(multiple) != 1 || multiple[0].Status != "issue_found" || len(multiple[0].Evidence) != 2 {
		t.Fatalf("行业多选回执 = %+v", multiple)
	}
	multi := multiple[0]
	for _, item := range planUnitSelectionSubchecks([]Document{doc}) {
		if item.Key == multi.Key || item.Status == "issue_found" || strings.Contains(item.Title, "行业类别") {
			t.Fatalf("事实与多选缺陷重复发布: %+v", item)
		}
	}
	doc = unitSelectionTestDoc("□")
	other := unitSelectionTestDoc("☑")
	other.Lines[6].Text = "□45卫生"
	cells := other.Lines[4].FormRow.Cells
	cells[1].Text = strings.ReplaceAll(cells[1].Text, "☑45卫生", "□45卫生")
	offset := len(doc.Lines)
	for i, line := range other.Lines {
		line.Location = fmt.Sprintf("第 %d 段", offset+i+1)
		line.Structure.Table = 2
		if row := line.FormRow; row != nil {
			row.Page = 1
			for j := range row.Cells {
				cell := &row.Cells[j]
				cell.Line, cell.End = cell.Line+offset, cell.End+offset
				cell.Location = fmt.Sprintf("第 %d 段", cell.Line+1)
			}
		}
		doc.Lines = append(doc.Lines, line)
	}
	if items := industrySelectionSubchecks(doc); len(items) != 0 {
		t.Fatalf("把不同物理表合成了多选: %+v", items)
	}
	plan := planUnitSelectionSubchecks([]Document{doc})
	if len(plan) != 4 || plan[1].ScopeKey == plan[3].ScopeKey {
		t.Fatalf("各物理表应独立登记: %+v", plan)
	}
	for _, start := range []int{0, offset} {
		doc.Lines[start+5].Text = "□11电信 ☑22银行"
		doc.Lines[start+6].Text = "☑45卫生"
		doc.Lines[start+4].FormRow.Cells[1].Text = "□11电信 ☑22银行 ☑45卫生 □99其他"
	}
	multiple = industrySelectionSubchecks(doc)
	if len(multiple) != 2 || multiple[0].ScopeKey == multiple[1].ScopeKey {
		t.Fatalf("两张实有多选的物理表应分别报告: %+v", multiple)
	}
}

const jointUnitProofV41 = "表一12单位类型勾选“☑2政府机关”、表一13行业类别勾选“☑45卫生”，而单位名称为“某银行”，三者缺少同一备案法人的登记性质与行业依据，需按营业执照等登记信息核对。"
const jointUnitActionV41 = "按登记性质和行业重新确认表一12、13的勾选。"

// TestUnitSelectionJointProof 用途 验证模型把两处登记依据不足合写时的发布结果。
// 参数 t 为带物理备案表及真实模型句式的合成回归上下文。
// 返回值 无。
func TestUnitSelectionJointProof(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	joint := jointUnitProofV41
	mixed := "核实登记信息后修正表一02代码，并据实确认表一12、13选项。"
	wrongName := strings.Replace(joint, "某银行", "另一法人", 1)
	wrongValue := strings.Replace(joint, "☑45卫生", "☑22银行", 1)
	independent := strings.TrimSuffix(joint, "。") + "，法人登记已证明企业，与实际勾选不一致。"
	check := Result{RuleID: UnitInformationRuleID, Status: "fail",
		Message: strings.Join([]string{"2、" + joint,
			"2、【待核实】" + strings.Replace(joint, "核对。", "核对勾选。", 1),
			jointUnitActionV41, mixed, wrongName, wrongValue, independent,
			"【待核实】请核对本项实际字段与原件依据。"}, "\n"),
		findings: []reviewFinding{{Field: "filing_unit_credit_code", Kind: "defect", Text: "信用代码与名录不一致"}}}
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, nil)
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, nil)
	for _, text := range []string{joint, jointUnitActionV41} {
		if strings.Contains(check.Message, text) {
			t.Fatalf("共同缺证复述仍单列: %s", check.Message)
		}
	}
	for _, text := range []string{mixed, wrongName, wrongValue, independent, "请核对本项实际字段与原件依据"} {
		if !strings.Contains(check.Message, text) {
			t.Fatalf("独立事项被删: %s", text)
		}
	}
	for _, field := range []string{"unit_type", "industry_category"} {
		n := 0
		for _, issue := range issuesForCheck(check) {
			if issue.Field == field && issue.Status == "pending" && len(issue.Evidence) == 1 {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("字段未独立发布一张待核卡: %s %+v", field, check.findings)
		}
	}
}

// TestJointUnitProofDoesNotBecomeConfirmedWithoutOriginal 用途 防止同义合句缺证被误升为确认。
// 参数 t 为只有已发布的事项、缺少物理行时的测试上下文。
// 返回值 无。涉及真正登记冲突的复合句仍保留。
func TestJointUnitProofDoesNotBecomeConfirmedWithoutOriginal(t *testing.T) {
	issue := Issue{RuleID: UnitInformationRuleID, Source: "summary", Status: "confirmed", Message: jointUnitProofV41}
	if !unitSelectionNeedsProof(issue) {
		t.Fatal("明确缺登记依据的合句不能作已确认缺陷")
	}
	issue.Message = strings.TrimSuffix(issue.Message, "。") + "，登记资料已证实选项与法人类型冲突。"
	if unitSelectionNeedsProof(issue) {
		t.Fatal("应保留句中独立的已证实冲突")
	}
}

const jointUnitProofV42 = "表一12单位类型勾选“☑2政府机关”、表一13行业类别勾选“☑45卫生”，与单位名称“某银行”的法人登记性质需核对。"

// TestUnitSelectionPublishesWithoutModelSummary 用途 验证同表实际勾选直接产生可定位的业务待核。
// 参数 t 为缺模型摘要的合成原件和已绑定单位上下文。
// 返回值 无。
func TestUnitSelectionPublishesWithoutModelSummary(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	check := Result{RuleID: UnitInformationRuleID, Status: "pass"}
	receipts := planIdentitySubchecks([]Document{doc}, Unit{Name: "某银行"})
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, receipts)
	if check.Status != "manual" || len(check.findings) != 2 {
		t.Fatalf("有原件勾选和已核法人时应明确待核，实际 %+v", check)
	}
}

// TestUnitSelectionJointProofSemanticVariant 用途 验证合句措辞改变时仍按两处实填判断。
// 参数 t 为同法人两处实际选项及相比对的自由摘要。
// 返回值 无。
func TestUnitSelectionJointProofSemanticVariant(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	check := Result{RuleID: UnitInformationRuleID, Status: "fail", Message: jointUnitProofV42}
	reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, nil)
	if strings.Contains(check.Message, jointUnitProofV42) || len(check.findings) != 2 {
		t.Fatalf("合句未归到两个字段: %+v", check)
	}
}

// TestUnitSelectionNeedsCurrentBoundNameForIndependentPublication 用途 验证缺少或错配本批法人核对时不主动新增待办。
// 参数 t 为带完整物理实填和不同法人回执的测试上下文。
// 返回值 无。
func TestUnitSelectionNeedsCurrentBoundNameForIndependentPublication(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	valid := planIdentitySubchecks([]Document{doc}, Unit{Name: "某银行"})
	for _, name := range []string{"缺少回执", "另一法人", "其他原件", "非唯一回执", "同表回执冲突"} {
		t.Run(name, func(t *testing.T) {
			var receipts []AuditSubcheck
			switch name {
			case "同表回执冲突", "另一法人":
				receipts = []AuditSubcheck{{RuleID: UnitInformationRuleID, Key: filingUnitNameSpec.key,
					Status: "checked", Evidence: []Evidence{doc.evidenceAt("第 2 段", "某银行子公司")}}}
				if name == "同表回执冲突" {
					receipts = append(receipts, valid...)
				}
			case "其他原件":
				other := unitSelectionTestDoc("□")
				other.AttachmentID = "other-form"
				receipts = planIdentitySubchecks([]Document{other}, Unit{Name: "某银行"})
			case "非唯一回执":
				receipts = append(slices.Clone(valid), valid...)
			}
			check := Result{RuleID: UnitInformationRuleID, Status: "pass"}
			reconcileUnitSelectionTerminalSummary(&check, []Document{doc}, receipts)
			if len(check.findings) != 0 || check.Status != "pass" {
				t.Fatalf("当前法人未核仍主动产生业务结论: %+v", check)
			}
		})
	}
}

// TestUnitSelectionKeepsIndependentRegistrationDecision 用途 保留真实登记冲突和已作出的行业结论。
// 参数 t 为同法人独立原件和仅有相似名称的反例。
// 返回值 无。
func TestUnitSelectionKeepsIndependentRegistrationDecision(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	bound := planIdentitySubchecks([]Document{doc}, Unit{Name: "某银行"})
	for _, scenario := range []struct {
		company string
		want    int
	}{{"某银行", 2}, {"某银行子公司", 4}} {
		t.Run(scenario.company, func(t *testing.T) {
			registration := Document{AttachmentID: "registry", FileName: "登记信息.docx", Kind: "other",
				Lines: []Line{
					{Location: "第 1 段", Text: "法人登记证书，法人名称：" + scenario.company + "，登记性质：企业"},
					{Location: "第 2 段", Text: "行业归属证明，单位名称：" + scenario.company + "，所属行业：卫生"},
				}}
			check := Result{RuleID: UnitInformationRuleID, Status: "fail", findings: []reviewFinding{
				{Kind: "cross_defect", Field: "unit_type", Text: "登记性质与实填不一致",
					Evidence: []Evidence{doc.evidenceAt("第 4 段", "☑2政府机关"),
						registration.evidenceAt("第 1 段", registration.Lines[0].Text)}},
				{Kind: "checked", Field: "industry_category", Text: "所属行业一致",
					Evidence: []Evidence{doc.evidenceAt("第 7 段", "☑45卫生"),
						registration.evidenceAt("第 2 段", registration.Lines[1].Text)}},
			}}
			reconcileUnitSelectionTerminalSummary(&check, []Document{doc, registration}, bound)
			if len(check.findings) != scenario.want || check.findings[0].Kind != "cross_defect" ||
				check.findings[1].Kind != "checked" {
				t.Fatalf("独立结论应保留，同一法人已核时不再另发待核: %+v", check.findings)
			}
		})
	}
}

// TestUnitSelectionRetiresCurrentProofRecapOnly 用途 用当前绑定和两张主卡归并省略字段名的缺证复述。
// 参数 t 为同法人原件及包含真实冲突、不同法人和独立字段的测试上下文。
// 返回值 无。
func TestUnitSelectionRetiresCurrentProofRecapOnly(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	docs := []Document{doc}
	receipts := planIdentitySubchecks(docs, Unit{Name: "某银行"})
	joint := "表一12勾选“☑2政府机关”、表一13勾选“☑45卫生”，与某银行法人登记性质及行业是否相符缺少登记依据，待核实。"
	same := "单位名称“某银行”与封面备案单位、名录单位名称一致。"
	independent := strings.TrimSuffix(joint, "。") + "，营业执照明确登记为企业。"
	other := strings.Replace(joint, "与某银行", "与某银行子公司", 1)
	nameConflict := "单位名称“某银行”与名录单位名称一致，但封面仍填另一法人。"
	otherCover := "单位名称“另一法人”与封面备案单位、名录单位名称一致。"
	check := Result{RuleID: UnitInformationRuleID, Status: "fail",
		Message: strings.Join([]string{joint, same, independent, other, nameConflict, otherCover}, "\n")}
	reconcileUnitSelectionTerminalSummary(&check, docs, receipts)
	reconcileUnitSelectionTerminalSummary(&check, docs, receipts)
	for _, line := range protectionMessageLines(check.Message) {
		if line == joint || line == same {
			t.Fatalf("原始重复或正向案语又产生一张问题卡: %s", line)
		}
	}
	for _, tail := range []string{independent, other, nameConflict, otherCover} {
		if !strings.Contains(check.Message, tail) {
			t.Fatalf("另一个主体、冲突或独立义务被删: %s", tail)
		}
	}
	if !strings.Contains(check.Message, "【已核对】") || len(check.findings) != 2 {
		t.Fatalf("需要两张主卡，已证实名录同名进入已核说明: %+v", check)
	}
}
