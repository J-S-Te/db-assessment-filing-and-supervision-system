package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTerminalCreditMergesOnlyCurrentDirectoryDifference 用途 验证对账使用同值格和同一对来源值。
// 参数 t 为同一备案表及含其他名录值、佐证范围和独立事实的测试上下文。
// 返回值 无。
func TestTerminalCreditMergesOnlyCurrentDirectoryDifference(t *testing.T) {
	const actual = "913000000000000001"
	const directory = "913000000000000002"
	const another = "913000000000000003"
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成测试单位"},
		{"02", "统一社会信用代码", actual},
	}, "合成系统")
	plan := planIdentitySubchecks([]Document{doc}, Unit{Name: "合成测试单位", Code: directory})
	credit := identityReceipt(t, plan, unitCreditField, "issue_found")
	name := identityReceipt(t, plan, filingUnitNameSpec.key, "checked")
	proof := credit.Evidence[0]
	contextRef := name.Evidence[0]
	rewrite := "表一 02 统一社会信用代码填“" + actual + "”，与名录中合成测试单位的代码“" + directory +
		"”不一致，需核实哪一方为法人真实代码。"
	mixed := "签章位置待核，" + rewrite
	other := proof
	other.ScopeID = "另一个资质材料范围"
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail",
		Message: rewrite + "\n" + mixed, Evidence: []Evidence{proof, contextRef},
		findings: []reviewFinding{
			{Kind: "defect", Source: "deepseek", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{other}},
			{Kind: "defect", Source: "deepseek", Field: unitCreditField,
				Text: strings.ReplaceAll(rewrite, directory, another), Evidence: []Evidence{proof}},
			{Kind: "defect", Source: "deepseek", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{proof}},
			{Kind: "defect", Source: "human", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{proof}},
			{Kind: "defect", Source: "local_rules", Field: unitCreditField, Text: credit.Message, Evidence: []Evidence{proof}},
			{Kind: "pending", Source: "deepseek", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{proof}},
		}}}
	coverage := &Coverage{Status: "complete", Subchecks: plan}
	for range 2 {
		ReconcileTerminalAuditSummary(checks, coverage, []Document{doc})
	}
	got := checks[0]
	if !strings.Contains(got.Message, mixed) || len(protectionMessageLines(got.Message)) != 2 || len(got.findings) != 4 ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool {
			return f.Source == "local_rules" && f.Field == unitCreditField && strings.Contains(f.Text, directory)
		}) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return strings.Contains(f.Text, another) }) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return f.Source == "human" }) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return slices.Contains(f.Evidence, other) }) {
		t.Fatalf("只应归并同一目录差异，独立事实、范围和人工意见应保留: %+v", got)
	}
}

// TestTerminalR14RespectsIndependentEvidenceAndCoverage 用途 验证最终等级字段结清后仍保留其他执行和业务缺口。
// 参数 t 为同对象与引用丢失或范围错误的测试上下文。
// 返回值 无。
func TestTerminalR14RespectsIndependentEvidenceAndCoverage(t *testing.T) {
	const absence = "报告 R14 最终等级值未从当前引文检出，无法判断与表一 14 的第二级=1 相符。"
	const missingR12 = "R12 系统服务等级论证依据仍待核。"
	f, r := filingCurrentCountLevelFixtures("测试业务系统", "第二级", "1个", "0个")
	docs := []Document{f, r}
	plan := PlanAuditSubchecks(docs, Unit{})
	for _, scenario := range []struct {
		name      string
		change    func(*AuditSubcheck)
		wantClean bool
	}{
		{"有效双侧回执", func(*AuditSubcheck) {}, true},
		{"其他报告范围", func(r *AuditSubcheck) { r.Evidence[2].ScopeID = "不同报告范围" }, false},
		{"有冲突的第二个等级", func(r *AuditSubcheck) { r.Evidence[2].Quote = "第三级" }, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			receipts := slices.Clone(plan)
			for i := range receipts {
				if receipts[i].Key == filingCurrentReportLevelField {
					receipts[i].Evidence = slices.Clone(receipts[i].Evidence)
					scenario.change(&receipts[i])
				}
			}
			coverage := &Coverage{Status: "partial", Subchecks: receipts,
				Gaps: []CoverageGap{{Location: "跨材料比对", Reason: "定级对象编号仍有独立技术缺项"}}}
			checks := []Result{{RuleID: "object_number", Status: "manual",
				Message: absence + "\n" + missingR12, Evidence: []Evidence{
					f.evidenceAt(f.Lines[1].Location, f.Lines[1].Text),
				}}}
			ReconcileTerminalAuditSummary(checks, coverage, docs)
			check := checks[0]
			if strings.Contains(check.Message, "未从当前引文检出") == scenario.wantClean ||
				!strings.Contains(check.Message, missingR12) || check.Status != "manual" ||
				len(coverage.Gaps) != 1 || coverage.Status != "partial" {
				t.Fatalf("不应覆盖其他范围或尚未完成的核验: %+v", check)
			}
		})
	}
}

// TestTerminalCreditHeadingUsesOnlySamePhysicalField 用途 验证题签归并依赖同实填格及同一份物理表。
// 参数 t 为合成备案表、题签引用和 Word 行列边界测试上下文。
// 返回值 无。
func TestTerminalCreditHeadingUsesOnlySamePhysicalField(t *testing.T) {
	const actual = "913000000000000001"
	const directory = "913000000000000002"
	for _, scenario := range []struct {
		name    string
		edit    func(*Evidence)
		subject string
		want    bool
	}{
		{"同一题签并引用实填", func(*Evidence) {}, "", true},
		{"错误物理行", func(ref *Evidence) { ref.WordAnchor.Row++ }, "", false},
		{"错误实填摘录", func(ref *Evidence) { ref.Quote += "0" }, "", false},
		{"错误栏目位置", func(ref *Evidence) { ref.Location = "第 70 段" }, "", false},
		{"另一材料范围", func(ref *Evidence) { ref.ScopeID = "另一份备案表" }, "", false},
		{"另一主体", func(*Evidence) {}, "另一法人", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc := identityWordFixture(t, [][]string{
				{"01", "单位名称", "合成测试单位"},
				{"02", "统一社会信用代码", actual},
			}, "合成系统")
			plan := planIdentitySubchecks([]Document{doc}, Unit{Name: "合成测试单位", Code: directory})
			credit := identityReceipt(t, plan, unitCreditField, "issue_found")
			proof := credit.Evidence[0]
			heading := terminalCreditHeading(doc, proof)
			if heading.Location == "" || heading.Location == proof.Location {
				t.Fatalf("题签必须是同一实体行中的另一位置：%+v", heading)
			}
			ref := heading
			ref.Quote += " " + actual
			scenario.edit(&ref)
			checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail", findings: []reviewFinding{{
				Kind: "defect", Field: unitCreditField, Source: "deepseek", Subject: scenario.subject, Evidence: []Evidence{ref},
				Text: "表一02填写为" + actual + "，系统名录单位代码为" + directory + "，二者不一致。",
			}}}}
			for range 2 {
				ReconcileTerminalAuditSummary(checks, &Coverage{Subchecks: plan}, []Document{doc})
			}
			got := checks[0].findings
			if (len(got) == 1) != scenario.want || !slices.ContainsFunc(got, func(item reviewFinding) bool {
				return item.Source == "local_rules" && slices.Contains(item.Evidence, proof)
			}) {
				t.Fatalf("独立引文应保留，同一差异仅挂实填：%+v", got)
			}
		})
	}
}

// TestPublishedUnitSelectionAbsorbsOnlyCheckedLegalProofAliases 用途 验证勾选回执别名可归回登记或行业主卡。
// 参数 t 为所填勾选、同法人、不同法人及混写独立义务的测试上下文。
// 返回值 无。
func TestPublishedUnitSelectionAbsorbsOnlyCheckedLegalProofAliases(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	docs := []Document{doc}
	name := Unit{Name: "某银行"}
	receipts := append(planIdentitySubchecks(docs, name), planUnitSelectionSubchecks(docs)...)
	const typeNote = "表一12勾选“☑2政府机关”，缺少某银行法人登记性质依据，无法确认该选项是否正确。"
	const industryNote = "表一13勾选“☑45卫生”，缺少某银行行业归属依据，无法确认该选项是否正确。"
	model := []reviewFinding{
		{Kind: "pending", Field: unitTypeSelection.key, Text: typeNote,
			Evidence: []Evidence{doc.evidenceAt("第 4 段", "☑2政府机关")}},
		{Kind: "pending", Field: unitIndustrySelection.key, Text: industryNote,
			Evidence: []Evidence{doc.evidenceAt("第 7 段", "☑45卫生")}},
		{Kind: "pending", Field: unitIndustrySelection.key, Text: strings.ReplaceAll(industryNote, "某银行", "另一法人"),
			Evidence: []Evidence{doc.evidenceAt("第 7 段", "☑45卫生")}},
		{Kind: "pending", Field: unitTypeSelection.key, Text: typeNote + "法人登记材料未附章。",
			Evidence: []Evidence{doc.evidenceAt("第 4 段", "☑2政府机关")}},
		{Kind: "pending", Field: unitIndustrySelection.key, Subject: "另一个单位", Text: industryNote,
			Evidence: []Evidence{doc.evidenceAt("第 7 段", "☑45卫生")}},
	}
	withChecks := []Result{{RuleID: UnitInformationRuleID, Status: "manual", findings: slices.Clone(model)}}
	withoutChecks := []Result{{RuleID: UnitInformationRuleID, Status: "manual", findings: slices.Clone(model)}}
	ReconcileTerminalAuditSummary(withChecks, &Coverage{Subchecks: receipts}, docs)
	ReconcileTerminalAuditSummary(withoutChecks, &Coverage{Subchecks: planIdentitySubchecks(docs, name)}, docs)
	if len(withChecks[0].findings) != 5 ||
		!slices.ContainsFunc(withChecks[0].findings, func(finding reviewFinding) bool {
			return strings.Contains(finding.Text, "另一法人")
		}) || !slices.ContainsFunc(withChecks[0].findings, func(finding reviewFinding) bool {
		return strings.Contains(finding.Text, "未附章")
	}) || !slices.ContainsFunc(withChecks[0].findings, func(finding reviewFinding) bool {
		return finding.Subject == "另一个单位"
	}) || len(withoutChecks[0].findings) != 7 {
		t.Fatalf("只有已核本法人类别的单一缺证可以合并：%+v / %+v", withChecks, withoutChecks)
	}
}

// TestTerminalCreditAcceptsOnlyCurrentObjectSubject 用途 验证唯一双侧已核对象可作为信用代码意见的范围标签。
// 参数 t 为原件、已核对象回执及范围错位的测试上下文。
// 返回值 无。
func TestTerminalCreditAcceptsOnlyCurrentObjectSubject(t *testing.T) {
	const actual = "913000000000000001"
	const directory = "913000000000000002"
	const object = "合成系统"
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成测试单位"},
		{"02", "统一社会信用代码", actual},
	}, object)
	reportDoc, _, _ := reportConclusionNameFixture(t, object)
	docs := []Document{doc, reportDoc}
	plan := planIdentitySubchecks(docs, Unit{Name: "合成测试单位", Code: directory})
	credit := identityReceipt(t, plan, unitCreditField, "issue_found")
	pair := identityReceipt(t, plan, reportConclusionNameField, "checked")
	heading := terminalCreditHeading(doc, credit.Evidence[0])
	heading.Quote += " " + actual
	message := "表一02统一社会信用代码“" + actual + "”与系统名录单位代码“" + directory + "”不一致。"
	for _, scenario := range []struct {
		name, subject string
		change        func([]Document, AuditSubcheck) ([]Document, []AuditSubcheck)
		merge         bool
	}{
		{"双侧已核同一对象", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			return d, []AuditSubcheck{p}
		}, true},
		{"异法人", "另一法人", func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			return d, []AuditSubcheck{p}
		}, false},
		{"缺报告证据", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			p.Evidence = p.Evidence[:1]
			return d, []AuditSubcheck{p}
		}, false},
		{"同一侧引文重复", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			p.Evidence = []Evidence{p.Evidence[0], p.Evidence[0]}
			return d, []AuditSubcheck{p}
		}, false},
		{"另一报告位置", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			p.Evidence = slices.Clone(p.Evidence)
			p.Evidence[1].Location = "另一段"
			return d, []AuditSubcheck{p}
		}, false},
		{"多份报告", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			extra := d[1]
			extra.AttachmentID = "another-report"
			return append(slices.Clone(d), extra), []AuditSubcheck{p}
		}, false},
		{"另一材料范围", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			p.ScopeKey = "another-scope"
			return d, []AuditSubcheck{p}
		}, false},
		{"另一对名录代码", object, func(d []Document, p AuditSubcheck) ([]Document, []AuditSubcheck) {
			return d, []AuditSubcheck{p}
		}, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			currentDocs, pairReceipts := scenario.change(docs, pair)
			receipts := slices.DeleteFunc(slices.Clone(plan), func(receipt AuditSubcheck) bool {
				return receipt.Key == reportConclusionNameField
			})
			receipts = append(receipts, pairReceipts...)
			text := message
			if scenario.name == "另一对名录代码" {
				text = strings.ReplaceAll(text, directory, "913000000000000003")
			}
			checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail", findings: []reviewFinding{{
				Kind: "pending", Field: unitCreditField, Source: "deepseek",
				Subject: scenario.subject, Evidence: []Evidence{heading}, Text: text,
			}}}}
			coverage := &Coverage{Subchecks: receipts}
			for range 2 {
				ReconcileTerminalAuditSummary(checks, coverage, currentDocs)
			}
			count := len(checks[0].findings)
			if (count == 1) != scenario.merge || !slices.ContainsFunc(checks[0].findings, func(f reviewFinding) bool {
				return f.Source == "local_rules" && slices.Contains(f.Evidence, credit.Evidence[0])
			}) {
				t.Fatalf("仅同对象且同原件实体行的重复信用差异应合并，实际 %d 张", count)
			}
		})
	}
}

// TestTerminalCreditFoldsBoundRemediationOnly 用途 验证同一表一02的差异与补正建议只发布一张。
// 参数 t 为已核系统与法人、候选代码和独立名录问题的测试上下文。
// 返回值 无。
func TestTerminalCreditFoldsBoundRemediationOnly(t *testing.T) {
	const actual = "913000000000000001"
	const directory = "913000000000000002"
	const object = "合成系统"
	const action = "如名录有误，提交名录更正依据。"
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成测试单位"},
		{"02", "统一社会信用代码", actual},
	}, object)
	reportDoc, _, _ := reportConclusionNameFixture(t, object)
	docs := []Document{doc, reportDoc}
	receipts := planIdentitySubchecks(docs, Unit{Name: "合成测试单位", Code: directory})
	credit := identityReceipt(t, receipts, unitCreditField, "issue_found")
	head := terminalCreditHeading(doc, credit.Evidence[0])
	head.Quote += " " + actual
	for _, scenario := range []struct {
		name, subject, tail, standalone string
		alter                           func(*reviewFinding)
		merge, keepAction               bool
	}{
		{"当案证据及更正说明", object, "，缺少一致来源或更正说明。", "", nil, true, false},
		{"同法人登记依据", "合成测试单位", "，尚缺有效登记佐证或修改说明。", "", nil, true, false},
		{"附有独立签章问题", object, "，缺少一致来源。登记证明未盖章。", "", nil, false, true},
		{"另一法人", "另一法人", "，缺少一致来源。", "", nil, false, true},
		{"另一物理行", object, "，缺少一致来源。", "", func(f *reviewFinding) {
			f.Evidence[0].WordAnchor.Row++
		}, false, true},
		{"另一个题签不能随本行吸收", object, "，缺少一致来源。", "", func(f *reviewFinding) {
			extra := head
			extra.Location, extra.Quote = "第 99 段", "02 统一社会信用代码"
			extra.WordAnchor.Row++
			f.Evidence = append(f.Evidence, extra)
		}, false, true},
		{"补正建议涉及其他字段", object, "，缺少一致来源。", "名录与表一单位名称不同，需提交登记依据。", nil, true, true},
		{"同句含独立名录状态", object, "，缺少一致来源或名录已注销。", "", nil, false, true},
		{"其他代码对", object, "，缺少一致来源。", "", func(f *reviewFinding) {
			f.Text = strings.ReplaceAll(f.Text, directory, "913000000000000003")
		}, false, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			item := reviewFinding{Source: "deepseek", Kind: "defect", Field: unitCreditField,
				Subject: scenario.subject, Evidence: []Evidence{head}, Text: "备案表表一02统一社会信用代码实填" + actual +
					"，与系统名录" + directory + "不一致" + scenario.tail}
			if scenario.alter != nil {
				scenario.alter(&item)
			}
			message := item.Text + "\n" + action + "\n" + scenario.standalone
			checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail", Message: message,
				Evidence: credit.Evidence, findings: []reviewFinding{item}}}
			for range 2 {
				ReconcileTerminalAuditSummary(checks, &Coverage{Subchecks: receipts}, docs)
			}
			got := checks[0]
			if (len(got.findings) == 1) != scenario.merge ||
				strings.Contains(got.Message, action) != scenario.keepAction ||
				!strings.Contains(got.Message, scenario.standalone) ||
				(!scenario.merge && !strings.Contains(got.Message, item.Text)) {
				t.Fatalf("同一物理字段的佐证与补正才归入主卡，独立事项保留: %+v", got)
			}
		})
	}
}
