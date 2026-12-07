package filingaudit

import (
	"strings"
	"testing"
)

// TestLocateEvidenceOriginalScope 用途 验证引文只在允许的原件位置匹配，并复用脱敏和版式归一化。
// 参数 t 为单元测试上下文。
// 返回值 无；引文误定位、视觉证据参与匹配或结论改变时失败。
func TestLocateEvidenceOriginalScope(t *testing.T) {
	longText := strings.Repeat("长文原件", 65) + "原文收尾"
	doc := Document{AttachmentID: "pdf", FileName: "归档.pdf", ScopeID: "report",
		Lines: pdfLines([]string{
			"ＶＰＮ　连接在“管理区”\n跨页引文开头",
			"跨页引文结尾\n联系电话：13800138000",
			"第二个相邻页的文字\n月增长量1.5TB\n编号12-34\n缓存容量1MB",
			longText,
		})}
	other := doc
	other.ScopeID = "form"
	other.Lines = pdfLines([]string{"仅在备案表分件出现"})
	cells := Document{AttachmentID: "word", FileName: "表格.docx", Lines: []Line{
		{Location: "第 1 段", Text: "同一单元格首段", Structure: &wordLocation{Table: 1, Row: 2, Column: 1}},
		{Location: "第 2 段", Text: "同一单元格次段", Structure: &wordLocation{Table: 1, Row: 2, Column: 1}},
		{Location: "第 3 段", Text: "另一单元格", Structure: &wordLocation{Table: 1, Row: 2, Column: 2}},
		{Location: "第 4 段", Text: "下一行单元格", Structure: &wordLocation{Table: 1, Row: 3, Column: 1}},
		{Location: "第 5 段", Text: "定级时间：2026 年 7 月 2 日", Structure: &wordLocation{Table: 1, Row: 4, Column: 1}},
		{Location: "第 6 段", Text: "本次备案的定级对象数量", Structure: &wordLocation{Table: 2, Row: 1, Column: 1}},
		{Location: "第 7 段", Text: "2个", Structure: &wordLocation{Table: 2, Row: 1, Column: 2}},
		{Location: "第 8 段", Text: "第二级定级对象数", Structure: &wordLocation{Table: 2, Row: 1, Column: 3}},
		{Location: "第 9 段", Text: "2个", Structure: &wordLocation{Table: 2, Row: 1, Column: 4}},
		{Location: "第 10 段", Text: "网络互联情况 ☑2与本行业其他单位系统连接", Structure: &wordLocation{Table: 3, Row: 1, Column: 1}},
	}}
	form := Document{AttachmentID: "formdoc", FileName: "备案表.doc", ScopeID: "form", Lines: []Line{
		{Location: "第 258 段", Text: "网络互联情况"},
		{Location: "第 259 段", Text: "☑2与本行业其他单位系统连接"},
		{Location: "第 90 段", Text: "行政区划代码"},
		{Location: "第 91 段", Text: "0576"},
		{Location: "第 179 段", Text: "本次备案的定级对象数量"},
		{Location: "第 180 段", Text: "1个"},
		{Location: "第 181 段", Text: "第二级定级对象数"},
		{Location: "第 182 段", Text: "1个"},
	}}
	for _, sample := range []struct {
		name, want string
		ref        Evidence
	}{
		{"归一化", "verified", doc.evidenceAt("第 1 页", "VPN连接在『管理区』")},
		{"跨页接续", "verified", doc.evidenceAt("第 1 页", "跨页引文开头跨页引文结尾")},
		{"邻页单边", "verified", doc.evidenceAt("第 1 页", "跨页引文结尾")},
		{"隔页排除", "unverifiable", doc.evidenceAt("第 1 页", "第二个相邻页的文字")},
		{"小数点保留", "unverifiable", doc.evidenceAt("第 3 页", "月增长量15TB")},
		{"连字符保留", "unverifiable", doc.evidenceAt("第 3 页", "编号1234")},
		{"标识大小写保留", "unverifiable", doc.evidenceAt("第 3 页", "缓存容量1mb")},
		{"脱敏仍命中", "verified", doc.evidenceAt("第 2 页", "联系电话：138****8000")},
		{"长引文截断前缀", "verified", doc.evidenceAt("第 4 页", evidenceQuote(longText))},
		{"其他归档成员", "unverifiable", doc.evidenceAt("第 1 页", "仅在备案表分件出现")},
		{"不存在的来源页", "unverifiable", doc.evidenceAt("第 5 页", "原文收尾")},
		{"跨段同格", "verified", cells.evidenceAt("第 1 段", "同一单元格首段同一单元格次段")},
		{"同行跨格可定位", "verified", cells.evidenceAt("第 2 段", "同一单元格次段另一单元格")},
		{"表格行跨列字段", "verified", cells.evidenceAt("第 6 段", "本次备案的定级对象数量 2个 第二级定级对象数 2个")},
		{"跨行排除", "unverifiable", cells.evidenceAt("第 3 段", "另一单元格下一行单元格")},
		{"省略标点可定位", "verified", cells.evidenceAt("第 5 段", "定级时间 2026 年 7 月 2 日")},
		{"勾选符号等价", "verified", cells.evidenceAt("第 10 段", "网络互联情况 √2与本行业其他单位系统连接")},
		{"勾选状态不混用", "unverifiable", cells.evidenceAt("第 10 段", "网络互联情况 □2与本行业其他单位系统连接")},
		{"旧版Word跨段字段", "verified", form.evidenceAt("第 258 段", "网络互联情况 ☑2与本行业其他单位系统连接")},
		{"旧版Word编号字段", "verified", form.evidenceAt("第 90 段", "行政区划代码 0576")},
		{"旧版Word四段字段", "verified", form.evidenceAt("第 179 段", "本次备案的定级对象数量 1个 第二级定级对象数 1个")},
		{"跨段不相邻排除", "unverifiable", form.evidenceAt("第 258 段", "网络互联情况 0576")},
		{"小数点仍保留", "unverifiable", cells.evidenceAt("第 5 段", "定级时间 2026 年 7 月 2 日 1.5")},
		{"空引文", "not_checked", doc.evidenceAt("第 1 页", "")},
		{"纯图像定位", "not_checked", Evidence{AttachmentID: "pdf", FileName: "归档.pdf", ScopeID: "report",
			Location: "第 1 页", Kind: "image_location", Quote: "管理区"}},
		{"视觉观察", "not_checked", Evidence{AttachmentID: "pdf", FileName: "归档.pdf", ScopeID: "report",
			Location: "第 1 页", Kind: "image", Quote: "管理区"}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			input := []Result{{RuleID: "assets", Status: "fail", Message: "保留原结论",
				Evidence: []Evidence{sample.ref}}}
			got := LocateEvidence([]Document{doc, other, cells, form}, input)[0]
			if got.Evidence[0].VerificationStatus != sample.want || got.Status != "fail" || got.Message != input[0].Message {
				t.Fatalf("标注应为 %s，且保留原结论：%+v", sample.want, got)
			}
		})
	}
}

// TestEvidenceLocationConfigIsOptIn 用途 验证配置可以显式开启引文回查，且仅改变发布标注。
// 参数 t 为单元测试上下文。
// 返回值 无；默认开启、无法解析开关或配置改变规则档案时失败。
func TestEvidenceLocationConfigIsOptIn(t *testing.T) {
	decoded, err := readDeepSeekConfig(strings.NewReader("{\"locate_evidence\":true}"))
	if err != nil {
		t.Fatal(err)
	}
	defaultClient := &DeepSeek{config: defaultDeepSeekConfig()}
	enabledClient := &DeepSeek{config: decoded.DeepSeekConfig}
	if defaultClient.EvidenceLocationEnabled() || !enabledClient.EvidenceLocationEnabled() {
		t.Fatal("引文定位只应在显式配置时启用")
	}
	if defaultClient.Profile() != enabledClient.Profile() {
		t.Fatal("发布标注开关不应使旧批次和模型检查点过期")
	}
}

// TestPublishEvidenceLocationsKeepsNestedDecisions 用途 验证嵌套原件引文、覆盖和独立复核项的终态输出。
// 参数 t 为单元测试上下文，报告与结论为合成数据。
// 返回值 无；投影缺少标注、既有结论变化或重复追加复核项时失败。
func TestPublishEvidenceLocationsKeepsNestedDecisions(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx",
		Lines: []Line{{Location: "第 1 段", Text: "核心交换机位于管理区"}}}
	good := doc.evidenceAt("第 1 段", "核心交换机位于管理区")
	missing := doc.evidenceAt("第 1 段", "无法在对应处找到的引文")
	checks := []Result{{RuleID: "assets", Status: "fail", Evidence: []Evidence{good},
		TopologyComparisons: []TopologyComparison{{Status: "different", Evidence: []Evidence{missing}}}}}
	issue := IdentifyIssue(Issue{RuleID: "assets", Kind: "defect", Status: "confirmed", Evidence: []Evidence{good}})
	coverage := &Coverage{Status: "complete", Subchecks: []AuditSubcheck{
		{RuleID: "assets", Status: "checked", Evidence: []Evidence{good}},
	}}
	issues, counts := PublishEvidenceLocations([]Document{doc}, checks, coverage, []Issue{issue})
	if checks[0].Status != "fail" || coverage.Status != "complete" || issues[0].Status != "confirmed" ||
		coverage.Subchecks[0].Status != "checked" || checks[0].TopologyComparisons[0].Status != "different" {
		t.Fatalf("定位状态不得影响规则、问题、对照和覆盖判定：%+v / %+v / %+v", checks, coverage, issues)
	}
	if len(issues) != 2 || issues[1].Status != "pending" || issues[1].ID == issue.ID ||
		issues[1].Evidence[0].VerificationStatus != evidenceUnverifiable {
		t.Fatalf("应保留原确认问题并单列引文复核：%+v", issues)
	}
	if checks[0].TopologyComparisons[0].Evidence[0].VerificationStatus != evidenceUnverifiable ||
		issues[0].Evidence[0].VerificationStatus != evidenceVerified ||
		coverage.Subchecks[0].Evidence[0].VerificationStatus != evidenceVerified ||
		counts != (EvidenceLocationCounts{Verified: 1, Unverifiable: 1}) {
		t.Fatalf("引文的嵌套标注和去重计数错误：%+v", counts)
	}
	repeated, _ := PublishEvidenceLocations([]Document{doc}, checks, coverage, issues)
	if len(repeated) != 2 || repeated[1].ID != issues[1].ID {
		t.Fatalf("重复发布不应增加同一复核项：%+v", repeated)
	}
}

// TestUnlocatedCitationOpinionsRequireSameReference 用途 验证同一位置的新引文不会继承旧引文的人工决定。
// 参数 t 为单元测试上下文，使用同一表格位置的不同合成引文。
// 返回值 无；不同引文沿用原人工意见或同一问题无法按精确标识续用则失败。
func TestUnlocatedCitationOpinionsRequireSameReference(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "备案表.docx",
		Lines: []Line{{Location: "第 1 段", Text: "当前实际原文"}}}
	pending := func(quote string) Issue {
		checks := []Result{{RuleID: "classification_date", Status: "pass",
			Evidence: []Evidence{doc.evidenceAt("第 1 段", quote)}}}
		issues, _ := PublishEvidenceLocations([]Document{doc}, checks, nil, nil)
		return issues[0]
	}
	oldIssue := pending("上一轮未找到的引文")
	newIssue := pending("新一轮未找到的引文")
	decided := map[string]bool{oldIssue.ID: true}
	if matches := MatchIssueDecisions([]Issue{oldIssue}, []Issue{newIssue}, decided); len(matches) != 0 {
		t.Fatalf("新的引文复核应单独处理：%v", matches)
	}
	if matches := MatchIssueDecisions([]Issue{oldIssue}, []Issue{oldIssue}, decided); matches[oldIssue.ID] != oldIssue.ID {
		t.Fatalf("相同引文复核仍应保留原决定：%v", matches)
	}
}

// TestVisualRecheckRetainsLocatedEvidence 用途 验证继承有定位状态的图文对照时不重复添加相同引文。
// 参数 t 为单元测试上下文，补审图像和正文均由合成数据模拟。
// 返回值 无；补审引入重复引文、重复对照或抹掉继承状态时失败。
func TestVisualRecheckRetainsLocatedEvidence(t *testing.T) {
	const written = "正文记载核心交换机 3 台。"
	doc, target := recheckTestDocument(written)
	doc.Lines = append(doc.Lines, Line{Location: "第 11 段", Text: "网络拓扑图"})
	image := doc.Images[0]
	observed := imageObservationSource(doc, image, 0,
		visualObservation{Status: topologyObserved, Value: "核心交换机 2 台"}).Ref
	refs := []Evidence{observed, doc.evidenceAt("第 8 段", written)}
	finding := reviewFinding{Kind: "defect", Field: topologyAssetCountField, Subject: "核心交换机",
		Text: "核心交换机的图文数量不一致", Evidence: refs}
	recheck := VisualRecheckResult{Observation: observed, Compared: true, Assets: &Result{findings: []reviewFinding{finding}}}
	prior := Result{RuleID: "assets", Status: "fail", findings: []reviewFinding{finding}}
	publishTopologyComparisons(&prior)
	checks := LocateEvidence([]Document{doc}, []Result{prior})
	AttachWordEvidenceAnchors([]Document{doc}, checks, nil, nil)
	var coverage Coverage
	coverage.add(doc, image.Location, approvedImageCoverageReason, "assets", visualRegionID(image))
	_, applied := ApplyVisualRecheck(checks, &coverage, nil, target, recheck)
	check := checks[0]
	if !applied || len(check.Evidence) != 2 || len(check.TopologyComparisons) != 1 ||
		check.Evidence[0].VerificationStatus != evidenceNotChecked ||
		check.Evidence[1].VerificationStatus != evidenceVerified || check.Evidence[1].WordAnchor.Paragraph != 8 ||
		check.TopologyComparisons[0].Evidence[1].VerificationStatus != evidenceVerified {
		t.Fatalf("单图补审应保留原定位标注且不重复展示：%+v", check)
	}
}
