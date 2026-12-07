package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestStorageComparisonUsesSameDataAndRole 用途 覆盖普通跨材料、补审及错归迁移共用的存储口径。
// 参数 t 为使用合成表六和 R04 的测试上下文。
// 返回值 无。
func TestStorageComparisonUsesSameDataAndRole(t *testing.T) {
	const claim = "表六 12 与报告 R04 的主库存储位置不一致"
	for _, test := range []struct {
		name, form, report, object, want string
	}{
		{"同口径存储冲突", "办件记录主库：甲机房", "办件记录主库：乙机房", "合成办件系统", "fail"},
		{"主库对备份", "办件记录主库：甲机房", "办件记录备份：乙机房", "合成办件系统", "manual"},
		{"数据范围仅共享子串", "主库：已归档办件记录位于甲机房", "主库：在办办件记录位于乙机房", "合成办件系统", "manual"},
		{"不同对象", "办件记录主库：甲机房", "办件记录主库：乙机房", "合成调度系统", "manual"},
		{"相同值被误报", "办件记录主库：甲机房", "办件记录主库：甲机房", "合成办件系统", "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := auditFixture(form, "合成备案表.docx", "系统名称：合成办件系统", test.form)
			r := auditFixture(report, "合成报告.docx", "系统名称："+test.object, test.report)
			f.Lines, r.Lines = wordLines([]string{f.Lines[0].Text, test.form}),
				wordLines([]string{r.Lines[0].Text, test.report})
			sources, refs := evidenceFixture([]Document{f, r}, []int{1, 1}, nil)
			byID := assetDataComparisonIndex(sources)
			item := aiItem{RuleID: carriedDataRuleID, Status: "conflict", Message: claim, Evidence: refs}
			direct, err := checkedComparison(item, byID)
			if err != nil || direct.Status != test.want || len(direct.Evidence) != 2 {
				t.Errorf("普通比较应为 %s 并保留双方引文，实际 %+v，%v", test.want, direct, err)
			}
			wire, _ := json.Marshal(map[string][]aiItem{"items": {}, "comparisons": {item}})
			field, _ := matchAssetDataField(carriedDataRuleID, dataStorageField)
			repaired, err := validateAssetDataRepair(wire, carriedDataRuleID, field, sources)
			if err != nil || repaired.Status != test.want || len(repaired.Evidence) != 2 {
				t.Errorf("定向补审应为 %s 并保留双方引文，实际 %+v，%v", test.want, repaired, err)
			}
			finding, routed := verifyRoutedAuditFact("assets", aiFinding{
				Kind: "cross_defect", Field: dataStorageField, Code: "R04", Subject: "办件记录",
				Text: claim, Evidence: refs,
			}, byID)
			if !routed || (finding.Kind == "cross_defect") != (test.want == "fail") ||
				finding.ForRule != carriedDataRuleID || len(finding.Evidence) != 2 {
				t.Errorf("错归迁移应保留相同的口径和证据，实际 %+v", finding)
			}
			for i := range sources {
				sources[i].Prompt.RuleID = "assets"
			}
			finding, _ = verifyRoutedAuditFact("assets", aiFinding{
				Kind: "cross_defect", Field: dataStorageField, Code: "R04", Text: claim, Evidence: refs,
			}, assetDataComparisonIndex(sources))
			if finding.Kind != "pending" || finding.ForRule != carriedDataRuleID || len(finding.Evidence) != 2 {
				t.Errorf("仅获原规则范围验证的双边引文应保留为承载数据待核，实际 %+v", finding)
			}
		})
	}
}

// TestDataCallFlowRequiresMatchingReportEvidence 用途 验证 R03 和 R04 只对同报告同口径的引文下结论。
// 参数 t 为带不同原文与附件归属的合成报告测试。
// 返回值 无。
func TestDataCallFlowRequiresMatchingReportEvidence(t *testing.T) {
	const claim = "R03-06 数据调用与 R04 数据流转矛盾"
	const call = "数据名称：办件记录；调用系统：档案平台；调用方式：推送"
	for _, test := range []struct {
		name, flow, attachment, section, want string
	}{
		{"只有 R03", "", "", "", "manual"},
		{"同报告同数据和系统", "数据名称：办件记录；提供系统：档案平台；流转方式：接口拉取", "", reportCarriedData, "fail"},
		{"同系统不同数据", "数据名称：办件日志；提供系统：档案平台；流转方式：接口拉取", "", reportCarriedData, "manual"},
		{"不同系统", "数据名称：办件记录；提供系统：政务中心；流转方式：接口拉取", "", reportCarriedData, "manual"},
		{"不同报告", "数据名称：办件记录；提供系统：档案平台；流转方式：接口拉取", "report-other", reportCarriedData, "manual"},
		{"R04 存储行", "数据名称：办件记录；档案平台负责主库存储", "", reportCarriedData, "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			first := auditFixture(report, "合成报告.docx", call, test.flow)
			first.Lines = wordLines([]string{call, test.flow})
			second := first
			if test.attachment != "" {
				second.AttachmentID = test.attachment
			}
			docs, lines, sections := []Document{first}, []int{0}, []string{reportDataCall}
			if test.flow != "" {
				docs, lines, sections = append(docs, second), append(lines, 1), append(sections, test.section)
			}
			sources, refs := evidenceFixture(docs, lines, sections)
			byID := assetDataComparisonIndex(sources)
			raw := aiFinding{Kind: "defect", Field: dataCallFlowField, Code: "R03", Text: claim, Evidence: refs}
			for _, findings := range [][]aiFinding{{raw}, nil} {
				got := verifiedAIItem(aiItem{RuleID: carriedDataRuleID, Status: "fail", Message: claim,
					Evidence: refs, Findings: findings}, byID)
				if got.Status != test.want || len(got.Evidence) != len(refs) {
					t.Errorf("应为 %s 并保留可定位证据，实际 %+v", test.want, got)
				}
				for _, issue := range AuditIssues([]Result{got}, nil) {
					if issue.Status == "confirmed" && test.want != "fail" {
						t.Errorf("证据缺失时不得发布为已确认：%+v", issue)
					}
				}
			}
		})
	}
}

// TestCertificateScopeConsumesScopedAdoptionConflict 用途 验证终审消费同对象资产采用冲突。
// 参数 t 为合成表四双否和两种报告归属的测试。
// 返回值 无。
func TestCertificateScopeConsumesScopedAdoptionConflict(t *testing.T) {
	for _, test := range []struct {
		name, form, report, want string
		formRef, unrelated       bool
	}{
		{"相反采用值", "未采用", "本对象明确采用云计算部署。", "manual", true, false},
		{"原件同为否", "未采用", "本对象未采用云计算。", "not_applicable", true, false},
		{"报告只涉及平台", "未采用", "本对象管理云计算平台的联络资料。", "not_applicable", true, false},
		{"只说计划采用", "未采用", "本对象计划采用云计算部署。", "not_applicable", true, false},
		{"只引用表四无关内容", "未采用", "本对象明确采用云计算部署。", "not_applicable", false, false},
		{"与另一备案表冲突", "未采用", "本对象明确采用云计算部署。", "not_applicable", true, true},
		{"原先缺附件结论", "采用", "本对象未采用云计算。", "manual", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			formLines := []string{"系统名称：合成办件系统", "云计算场景：" + test.form, "大数据场景：否"}
			reportLines := []string{"系统名称：合成办件系统", "R02-08 " + test.report}
			f := auditFixture(form, "合成备案表.docx", formLines...)
			r := auditFixture(report, "合成报告.docx", reportLines...)
			f.Lines, r.Lines = wordLines(formLines), wordLines(reportLines)
			formLine := 0
			if test.formRef {
				formLine = 1
			}
			sources, _ := evidenceFixture([]Document{f, r}, []int{formLine, 1}, nil)
			pair := []Evidence{sources[0].Ref, sources[1].Ref}
			pair[0].Quote, pair[1].Quote = sources[0].Prompt.Text, sources[1].Prompt.Text
			if test.unrelated {
				pair[0].AttachmentID = "另一个备案表"
			}
			const conflict = "同一定级对象的表四与报告 R02-08 云计算采用状态冲突"
			proof := Result{RuleID: "filing_certificate", Status: "manual", Message: "请核对证明适用性",
				Evidence: []Evidence{sources[0].Ref}}
			if test.form == "采用" {
				proof.Status, proof.Message = "fail", "云平台备案证明未提供。"
				proof.findings = []reviewFinding{{Field: "cloud_certificate_presence", Kind: "defect",
					Text: proof.Message, Evidence: proof.Evidence}}
			}
			assessment := []Result{
				{RuleID: "assets", Status: "fail", Message: conflict, Evidence: pair,
					findings: []reviewFinding{{Field: cloudAdoptionField, Kind: "cross_defect", Text: conflict, Evidence: pair}}},
				proof,
			}
			finalizeFilingResults(assessment, sources)
			got := assessment[1]
			if got.Status != test.want || test.want == "manual" &&
				(!strings.Contains(got.Message, "云") || !strings.Contains(got.Message, "适用") || len(got.Evidence) < 2) {
				t.Errorf("备案证明应为 %s 并保留所属证据，实际 %+v", test.want, got)
			}
		})
	}
}

// TestStorageUsesDataNameInOwnTableSix 用途 验证存储值只继承所在物理表六的实填数据名。
// 参数 t 为实物 Word 表格与合成报告的测试上下文。
// 返回值 无。
func TestStorageUsesDataNameInOwnTableSix(t *testing.T) {
	const chunk = "主库：甲机房"
	doc := branchWordFixture(t, "表六（1/1）数据摸底调查表",
		[][]string{{"01 数据名称", "办件记录"}, {"12 数据存储", chunk}})
	word := 0
	for i := range doc.Lines {
		if doc.Lines[i].Text == chunk {
			word = i
			break
		}
	}
	doc.Lines = append(doc.Lines, Line{Location: "原件对象名称", Text: "系统名称：合成办件系统"})
	const reportStorage = "办件记录主库：乙机房"
	result := auditFixture(report, "合成报告.docx", "系统名称：合成办件系统", reportStorage)
	result.Lines = wordLines([]string{result.Lines[0].Text, reportStorage})
	sources, refs := evidenceFixture([]Document{doc, result}, []int{word, 1}, nil)
	item := aiItem{RuleID: carriedDataRuleID, Status: "conflict",
		Message: "表六 12 与 R04 存储位置不一致。", Evidence: refs}
	got, err := checkedComparison(item, assetDataComparisonIndex(sources))
	if err != nil || got.Status != "fail" || len(got.Evidence) != 2 {
		t.Fatalf("应关联本表 01 数据名称与实填主库：%+v，%v", got, err)
	}
}

// evidenceFixture 用途 生成绑定原文和行号的模型证据与引文。
// 参数 docs、lines、sections 为测试材料、实际段落序号和可选章节标记。
// 返回值 实际送审来源和与其对应的逐字引文。
func evidenceFixture(docs []Document, lines []int, sections []string) ([]preparedSource, []aiCitation) {
	var sources []preparedSource
	var citations []aiCitation
	for i, doc := range docs {
		line := doc.Lines[lines[i]]
		source := aiSource(i+1, doc, line.Location)
		source.Prompt.Text = line.Text
		if i < len(sections) {
			source.Prompt.DataSection = sections[i]
		}
		sources = append(sources, source)
		citations = append(citations, aiCitation{SourceID: source.Prompt.ID, Quote: line.Text})
	}
	return sources, citations
}
