package filingaudit

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestTraceFinishUnlocatedCoverage 用途 核对单对象的确证缺陷和可定位待核能接管无坐标占位。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceFinishUnlocatedCoverage(t *testing.T) {
	formDoc := mobileFixtureForm(t, "☑是 □否", mobileFixtureCell("移动应用软件名称", "")+
		mobileFixtureCell("合成办件", ""))
	reportDoc := batchCrossFixtureReport("report", "合成甲系统", "260001", "", "", "", "")
	docs := []Document{formDoc, reportDoc}
	person := Issue{ID: "person", RuleID: "responsible_person", CheckKey: personnelContactField,
		Source: "local_rules", Kind: "cross_defect", Status: "confirmed", Message: "双方主管姓名不一致",
		Evidence: []Evidence{formDoc.evidenceAt("第 4 段", "张平"), formDoc.evidenceAt("第 5 段", "李宁"),
			formDoc.evidenceAt("第 6 段", "王敏"), reportDoc.evidenceAt("第 10 段", "赵红")}}
	dateRef := formDoc.evidenceAt("第 9 段", "")
	date := CoverageGap{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date",
		SubcheckKey: "report_classification_date", Reason: "已定位原件候选位置，但模型未返回可核验的字段对应关系，请核对：第 9 段",
		AttachmentID: dateRef.AttachmentID, FileName: dateRef.FileName, Location: dateRef.Location}
	unlocated := CoverageGap{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date",
		SubcheckKey: "report_classification_date", Reason: "模型未返回可核验的字段对应关系，需人工核对原件字段。"}
	personGap := CoverageGap{Kind: GapKindFieldUnverified, SubcheckRuleID: "responsible_person",
		SubcheckKey: reportSupervisorCheckpoint, Reason: "模型明确给出缺陷，但引文未能在原件范围内精确定位，需人工核对。"}
	coverage := &Coverage{Status: "partial", Gaps: []CoverageGap{unlocated, personGap, date}}
	issues := []Issue{person,
		{ID: "no-location", Kind: "coverage", Status: "pending", Source: "coverage",
			RuleID: unlocated.SubcheckRuleID, CheckKey: unlocated.SubcheckKey, Message: unlocated.Reason},
	}
	items := BuildAuditConclusions(coverage, issues, docs...)
	if len(items) != 2 || !reflect.DeepEqual(coverage.Gaps, []CoverageGap{date}) ||
		!slices.ContainsFunc(items, func(item AuditConclusion) bool {
			return item.CheckKey == personnelContactField && item.Conclusion == "defect" && len(item.Evidence) == 4
		}) || !slices.ContainsFunc(items, func(item AuditConclusion) bool {
		return item.CheckKey == date.SubcheckKey && item.Conclusion == "pending" &&
			len(item.Evidence) == 1 && item.Evidence[0].Location == date.Location
	}) {
		t.Fatalf("应保留姓名缺陷和可定位日期待核：items=%+v gaps=%+v", items, coverage.Gaps)
	}
}

// TestTraceFinishKeepsOtherObjectOrUnmatchedCheckpoint 用途 防止一个对象的结论吞掉其他对象的待核。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceFinishKeepsOtherObjectOrUnmatchedCheckpoint(t *testing.T) {
	first := batchCrossFixtureReport("a", "合成甲系统", "260001", "", "", "", "")
	second := batchCrossFixtureReport("b", "合成乙系统", "260002", "", "", "", "")
	const technicalGap = "模型未返回可核验的字段对应关系，需人工核对原件字段。"
	const check = "report_classification_date"
	gaps := []CoverageGap{
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date", SubcheckKey: check,
			AttachmentID: first.AttachmentID, FileName: first.FileName, Reason: technicalGap},
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date", SubcheckKey: check,
			AttachmentID: second.AttachmentID, FileName: second.FileName, Reason: technicalGap},
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date", SubcheckKey: check, Reason: technicalGap},
		{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date", SubcheckKey: "report_commission_date",
			AttachmentID: first.AttachmentID, FileName: first.FileName, Reason: technicalGap},
	}
	coverage := &Coverage{Gaps: slices.Clone(gaps), Subchecks: []AuditSubcheck{{
		RuleID: "classification_date", Key: check, Status: "checked",
		Evidence: []Evidence{first.evidenceAt("第 10 段", "定级日期为2026年5月15日")},
	}}}
	var want []CoverageGap
	for _, old := range gaps[1:] {
		want = append(want, old)
	}
	BuildAuditConclusions(coverage, nil, first, second)
	if !slices.Equal(coverage.Gaps, want) {
		t.Fatalf("应只核销有通过结论的对象和字段：%+v", coverage.Gaps)
	}
}

// TestTraceFinishPrefixedMobileValueCell 用途 核对表四带填写前缀的同行值格和跨报告的名称。
// 参数 t 为使用正常 Word 解析入口的测试环境。
// 返回值 无。
func TestTraceFinishPrefixedMobileValueCell(t *testing.T) {
	for _, test := range []struct{ rowValue, reportText, status string }{
		{"小程序名称：合成便民服务", "小程序名称：合成便民服务。", "checked"},
		{"移动应用软件名称：合成便民服务", "小程序名称：合成另一服务。", "issue_found"},
		{"APP名称：合成便民服务", "移动应用软件名称：合成便民服务。", "checked"},
		{"小程序名称：合成线上服务", "该定级对象采用了移动互联技术，小程序名称为“合成线上服务”，无线通道为公共无线网，移动终端为通用终端。", "checked"},
	} {
		t.Run(test.rowValue, func(t *testing.T) {
			filing := mobileFixtureForm(t, "☑是 □否", mobileFixtureCell("移动应用软件名称、小程序名称等", "")+
				mobileFixtureCell(test.rowValue, "3"))
			reportDoc := batchCrossFixtureReport("report-mobile", "合成甲系统", "260001",
				"R02-08 采用新技术和新应用", "", "", "")
			reportDoc.Lines = slices.Insert(reportDoc.Lines, 6,
				Line{Location: "第 20 段", Text: test.reportText})
			docs := []Document{filing, reportDoc}
			plan := PlanAuditSubchecks(docs, Unit{})
			field := branchTestCheck(t, plan, "mobile_application")
			if field.Status != "checked" || field.target.WordAnchor.Column != 2 || field.target.Quote != test.rowValue {
				t.Fatalf("本地回执应直接定位带前缀的右侧值格：%+v", field)
			}
			cross := batchCrossFixtureCheck(t, plan, mobileApplicationPairKey, "合成甲系统")
			if cross.Status != test.status || len(cross.Evidence) != 2 ||
				cross.Evidence[0].WordAnchor.Column != 2 || cross.Evidence[1].WordAnchor.Paragraph != 20 {
				t.Fatalf("跨表名称及双边坐标不正确：%+v", cross)
			}
			if test.status == "issue_found" {
				_, issues := InitialPreparedAuditReview(docs, plan)
				if !slices.ContainsFunc(issues, func(issue Issue) bool {
					return issue.CheckKey == mobileApplicationPairKey && issue.Status == "confirmed" && len(issue.Evidence) == 2
				}) {
					t.Fatalf("应发布双边名称冲突：%+v", issues)
				}
			}
		})
	}
}

// TestTraceFinishDeepSeekFlashVision 用途 验证显式选择官方 Flash 可以创建同端点多模态请求。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceFinishDeepSeekFlashVision(t *testing.T) {
	config, err := readDeepSeekConfig(strings.NewReader(`{"model":"deepseek-flash","include_images":true,"vision_model":"deepseek-flash"}`))
	if err != nil {
		t.Fatal(err)
	}
	d := newDeepSeek(config.DeepSeekConfig, "fixture-key").WithDefaultSemanticBundles()
	if !d.TargetVisionEnabled() || !d.FilingVisionEnabled() || d.VisionDiagnostic() != "" {
		t.Fatalf("配置了支持图像的 DeepSeek Flash 仍被拦截：%s", d.VisionDiagnostic())
	}
	wire, err := d.targetVisionWire(targetVisionJob{image: Image{Data: []byte("fixture"), MIME: "image/png"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"model":"deepseek-flash"`, `"type":"image_url"`, "data:image/png;base64,"} {
		if !strings.Contains(string(wire), expected) {
			t.Fatalf("缺少多模态请求字段 %s", expected)
		}
	}
	d.config.IncludeImages = false
	if d.TargetVisionEnabled() || d.VisionDiagnostic() != "视觉核验未开启（include_images=false）" {
		t.Fatalf("图像开关关闭时应有相应跳过提示：%s", d.VisionDiagnostic())
	}
}
