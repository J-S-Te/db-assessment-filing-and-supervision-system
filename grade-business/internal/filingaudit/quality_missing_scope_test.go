package filingaudit

import "testing"

// TestQualityPublicationChecksWholeReport 用途 验证局部窗口缺项建议只在同一报告证据完备时收掉。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationChecksWholeReport(t *testing.T) {
	reportDoc := Document{AttachmentID: "report", FileName: "报告.docx", ScopeID: "object-1", Kind: report,
		Lines: []Line{
			{Location: "第 4 段", Text: "业务信息安全保护等级为第二级。"},
			{Location: "第 9 段", Text: "R13 系统服务安全保护等级的确定"},
			{Location: "第 10 段", Text: "系统服务安全保护等级为第二级。"},
			{Location: "第 11 段", Text: "R14 定级结论"},
			{Location: "第 12 段", Text: "最终安全保护等级为第二级。"},
			{Location: "第 13 段", Text: "R04 承载数据情况"},
			{Location: "第 14 段", Text: "系统承载登记数据，全部为一般数据。"},
			{Location: "第 15 段", Text: "R03 承载业务情况"},
			{Location: "第 16 段", Text: "系统提供在线预约和进度查询功能。"},
		}}
	service := AuditSubcheck{Key: "service_report_grade", Status: "checked",
		Evidence: []Evidence{reportDoc.evidenceAt("第 10 段", "系统服务安全保护等级为第二级")}}
	final := AuditSubcheck{Key: "report_actual_final_grade", Status: "checked",
		Evidence: []Evidence{reportDoc.evidenceAt("第 12 段", "最终安全保护等级为第二级")}}
	advice := QualityFinding{Category: "classification", Type: "missing", Severity: "advisory",
		Message:  "仅见业务信息等级，未见系统服务等级及最终等级确定",
		Evidence: []Evidence{reportDoc.evidenceAt("第 4 段", "业务信息安全保护等级为第二级")}}
	testCases := []struct {
		name     string
		change   func(*Document, []AuditSubcheck, *QualityFinding)
		wantKeep bool
	}{
		{name: "全篇有两项实填且均已通过"},
		{name: "两项中只有一项通过", wantKeep: true, change: func(_ *Document, checks []AuditSubcheck, _ *QualityFinding) {
			checks[0].Status = "insufficient_evidence"
		}},
		{name: "另一对象回执不能佐证", wantKeep: true, change: func(_ *Document, checks []AuditSubcheck, _ *QualityFinding) {
			checks[0].Evidence[0].ScopeID = "object-2"
		}},
		{name: "报告缺该章正文", wantKeep: true, change: func(doc *Document, _ []AuditSubcheck, _ *QualityFinding) {
			doc.Lines[2].Text = "系统服务安全保护等级待填写。"
		}},
		{name: "回执正文不在对应章节", wantKeep: true, change: func(doc *Document, _ []AuditSubcheck, _ *QualityFinding) {
			doc.Lines[1].Text = "R10 系统服务描述"
		}},
		{name: "部分通过", wantKeep: true, change: func(_ *Document, checks []AuditSubcheck, _ *QualityFinding) {
			checks[0].partial = true
		}},
		{name: "保留等级依据不足", wantKeep: true, change: func(_ *Document, _ []AuditSubcheck, finding *QualityFinding) {
			finding.Message = "系统服务等级缺少侵害程度依据"
		}},
		{name: "保留实质缺陷", wantKeep: true, change: func(_ *Document, _ []AuditSubcheck, finding *QualityFinding) {
			finding.Severity = "defect"
		}},
		{name: "保留具体段落缺项", wantKeep: true, change: func(_ *Document, _ []AuditSubcheck, finding *QualityFinding) {
			finding.Message = "定级结论表中缺少系统服务等级"
		}},
		{name: "保留段落内明确矛盾", wantKeep: true, change: func(_ *Document, _ []AuditSubcheck, finding *QualityFinding) {
			finding.Message = "等级前后不一致，未见系统服务等级"
		}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			doc, finding := reportDoc, advice
			doc.Lines = append([]Line(nil), doc.Lines...)
			checks := []AuditSubcheck{service, final}
			checks[0].Evidence = append([]Evidence(nil), service.Evidence...)
			if tc.change != nil {
				tc.change(&doc, checks, &finding)
			}
			original := &QualityReview{Status: "complete", Findings: []QualityFinding{finding}}
			coverage := &Coverage{Subchecks: checks, Quality: original}
			result := BuildAuditConclusions(coverage, nil, doc)
			if got := len(result) != 0; got != tc.wantKeep {
				t.Fatalf("质量建议保留=%t，期望=%t，实际结论=%+v", got, tc.wantKeep, result)
			}
			if got := len(coverage.Quality.Findings) != 0; got != tc.wantKeep || len(original.Findings) != 1 {
				t.Fatalf("质量台账与发布结果不一致或覆盖了原回包：%+v", coverage.Quality)
			}
		})
	}
}

// TestQualityPublicationChecksBusinessAndData 用途 验证缺少数据和业务功能时分别使用独立通过回执。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationChecksBusinessAndData(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report, Lines: []Line{
		{Location: "第 1 段", Text: "R03 承载业务情况"},
		{Location: "第 2 段", Text: "系统提供登记与查询。"},
		{Location: "第 3 段", Text: "R04 承载数据情况"},
		{Location: "第 4 段", Text: "承载登记数据，为一般数据。"},
	}}
	first := doc.evidenceAt("第 2 段", "系统提供登记与查询")
	second := doc.evidenceAt("第 4 段", "登记数据，为一般数据")
	coverage := &Coverage{
		Subchecks: []AuditSubcheck{
			{Key: "report_business_functions", Status: "checked", Evidence: []Evidence{first}},
			{Key: "report_data_classification", Status: "checked", Evidence: []Evidence{second}},
		},
		Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{
			{Category: "business_description", Severity: "advisory", Type: "missing",
				Message: "未说明业务功能及数据分类分级", Evidence: []Evidence{first}},
			{Category: "business_description", Severity: "advisory", Type: "missing",
				Message: "未说明数据存储地点", Evidence: []Evidence{second}},
		}},
	}
	if result := BuildAuditConclusions(coverage, nil, doc); len(result) != 1 ||
		result[0].Reason != "未说明数据存储地点" || coverage.Quality.Dropped != 1 {
		t.Fatalf("只应保留无对应通过回执的存储地点意见：%+v，%+v", result, coverage.Quality)
	}
}

// TestQualityPublicationChecksMatrixClaim 用途 验证模型误判的矩阵固定值被原件反查拦截。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationChecksMatrixClaim(t *testing.T) {
	for _, test := range []struct {
		name, actual string
		wantKeep     bool
	}{
		{"正确固定文字", "第四级", false},
		{"真实固定文字缺陷", "第三级", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report, Lines: []Line{
				{Location: "第 61 段", Text: protectionSubjects[2],
					Matrix: &matrixCell{Table: 1, X: 0, Y: 3, physicalTable: 1}},
				{Location: "第 62 段", Text: test.actual,
					Matrix: &matrixCell{Table: 1, X: 1, Y: 3, ActualText: test.actual, physicalTable: 1}},
			}}
			coverage := &Coverage{Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{
				{Category: "classification", Severity: "defect", Type: "inconsistent",
					Message:  "表一国家安全行一般损害列写第四级，按矩阵应为第三级",
					Evidence: []Evidence{doc.evidenceAt("第 61 段", protectionSubjects[2])}},
			}}}
			if result := BuildAuditConclusions(coverage, nil, doc); (len(result) != 0) != test.wantKeep {
				t.Fatalf("质量矩阵结论保留=%t，要求=%t：%+v", len(result) != 0, test.wantKeep, result)
			}
		})
	}
}
