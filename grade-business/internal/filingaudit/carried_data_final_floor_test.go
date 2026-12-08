package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCarriedDataFinalProtectionFloor 用途 以 R04 或表六的独立原件事实检验最终等级下限。
// 参数 t 为带物理原文锚点的合成材料测试上下文。
// 返回值 无。
func TestCarriedDataFinalProtectionFloor(t *testing.T) {
	for _, tc := range []struct {
		name, reportGrade, formGrade, final, floor string
	}{
		{"R04重要及以上", "档案数据（含相关个人信息）为重要及以上数据", "", "第二级", "第三级"},
		{"R04核心", "档案数据归为核心数据", "", "第三级", "第四级"},
		{"表六重要以上", "", "□1 一般数据 √2 重要及以上数据", "第二级", "第三级"},
		{"表六核心", "", "核心数据", "第三级", "第四级"},
		{"已达下限", "档案数据属于重要数据", "", "第三级", ""},
		{"否定", "档案数据不属于核心数据", "", "第二级", ""},
		{"非现行陈述", "历史上档案数据属于核心数据", "", "第二级", ""},
		{"举例", "例如档案数据属于核心数据", "", "第二级", ""},
		{"表六未选高档", "", "√1 一般数据 □2 重要及以上数据", "第二级", ""},
		{"表六冲突选择", "", "√1 一般数据 √2 重要及以上数据", "第二级", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var docs []Document
			if tc.reportGrade != "" {
				docs = append(docs, carriedGradeReportFixture(tc.reportGrade, tc.final))
			}
			if tc.formGrade != "" {
				docs = append(docs, carriedGradeFormFixture(t, "档案系统", "档案数据", tc.formGrade, tc.final))
			}
			result := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "protection_level")
			defect := slices.IndexFunc(result.findings, func(item reviewFinding) bool {
				return item.Kind == "defect" && strings.Contains(item.Text, "最终安全保护等级") &&
					strings.Contains(item.Text, "下限")
			})
			if (defect >= 0) != (tc.floor != "") {
				t.Fatalf("下限期望为%q，实际 %+v", tc.floor, result)
			}
			if defect >= 0 {
				item := result.findings[defect]
				if result.Status != "fail" || !strings.Contains(item.Text, tc.floor) ||
					!strings.Contains(item.Text, tc.final) || len(item.Evidence) != 2 ||
					slices.ContainsFunc(item.Evidence, func(ref Evidence) bool { return ref.WordAnchor.Paragraph == 0 }) {
					t.Fatalf("下限缺陷缺少实填等级及坐标：%+v", item)
				}
			}
		})
	}
}

// TestCarriedDataClassificationCrossDefect 用途 确认同级口径的双边冲突及相反方向并排除不成立的对比。
// 参数 t 为同对象或异对象的合成备案表与报告测试上下文。
// 返回值 无。
func TestCarriedDataClassificationCrossDefect(t *testing.T) {
	for _, tc := range []struct {
		name, object, data, formGrade, reportGrade string
		conflict                                   bool
	}{
		{"表六低", "档案系统", "档案数据", "√1 一般数据 □2 重要及以上数据", "其中档案数据（含相关个人信息）为重要及以上数据", true},
		{"报告低", "档案系统", "档案数据", "□1 一般数据 √2 重要及以上数据", "档案数据属于一般数据", true},
		{"核心是重要及以上", "档案系统", "档案数据", "□1 一般数据 √2 重要及以上数据", "档案数据属于核心数据", false},
		{"对象不同", "别的系统", "档案数据", "一般数据", "档案数据属于核心数据", false},
		{"数据不同", "档案系统", "流程日志", "一般数据", "档案数据属于核心数据", false},
		{"同名子集不同", "档案系统", "档案数据（对外公开部分）", "一般数据", "档案数据（未公开部分）属于核心数据", false},
		{"报告否定", "档案系统", "档案数据", "一般数据", "档案数据不属于核心数据", false},
		{"同档案有双等级", "档案系统", "档案数据", "一般数据", "档案数据属一般数据，档案数据属于核心数据", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filing := carriedGradeFormFixture(t, tc.object, tc.data, tc.formGrade, "第四级")
			doc := carriedGradeReportFixture(tc.reportGrade, "第四级")
			result := filingRuleResult(t, Evaluate([]Document{filing, doc}, Unit{}, time.Time{}), carriedDataRuleID)
			match := slices.IndexFunc(result.findings, func(item reviewFinding) bool {
				return item.Kind == "cross_defect" && item.Field == "report_data_classification"
			})
			if (match >= 0) != tc.conflict {
				t.Fatalf("跨材料数据级别冲突期望=%t，实际 %+v", tc.conflict, result)
			}
			if match >= 0 {
				item := result.findings[match]
				if !result.CrossMaterial || result.Status != "fail" || len(item.Evidence) != 2 ||
					item.Evidence[0].AttachmentID != filing.AttachmentID || item.Evidence[0].WordAnchor.Column == 0 ||
					item.Evidence[1].AttachmentID != doc.AttachmentID || item.Evidence[1].WordAnchor.Paragraph != 3 {
					t.Fatalf("缺少双侧实填坐标：%+v", item)
				}
			}
		})
	}
}

// carriedGradeReportFixture 用途 建立包含 R04 数据分级和 R14 实填等级的合成报告。
// 参数 dataGrade、final 分别为 R04 承载数据原句和实填最终等级。
// 返回值 有段落编号的报告原件。
func carriedGradeReportFixture(dataGrade, final string) Document {
	return Document{Kind: report, AttachmentID: "grade-report", FileName: "合成定级报告.docx",
		Lines: wordLines([]string{"定级对象名称：档案系统", "（四）承载数据情况", dataGrade,
			"（十四）定级结论", "最终安全保护等级：" + final})}
}

// carriedGradeFormFixture 用途 建立包含表六名称及拟定等级实格的合成备案表。
// 参数 t 为测试上下文，object、data、dataGrade、final 分别为对象名称、数据名称、拟定级别和最终等级。
// 返回值 有表六物理格坐标及表三实际等级的备案原件。
func carriedGradeFormFixture(t *testing.T, object, data, dataGrade, final string) Document {
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	xml.WriteString(`<w:p><w:r><w:t>表二（1/1）定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{{"01定级对象名称", object}})
	xml.WriteString(`</w:tbl><w:p><w:r><w:t>表三（1/1）定级对象定级情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{{"03定级对象安全保护等级", "√" + final}})
	xml.WriteString(`</w:tbl><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{{"01数据名称", data, "02拟定数据级别", dataGrade}})
	xml.WriteString(`</w:tbl></w:body></w:document>`)
	return parseSyntheticFilingDocx(t, xml.String())
}

// TestTerminalCarriedDataUsesOriginalGrades 用途 检验结果发布时用原件事实覆盖模型的错误承载数据判断。
// 参数 t 为合成双边材料和终态回执的测试上下文。
// 返回值 无。
func TestTerminalCarriedDataUsesOriginalGrades(t *testing.T) {
	filing := carriedGradeFormFixture(t, "档案系统", "档案数据", "√1 一般数据 □2 重要及以上数据", "第二级")
	checked := []Result{{RuleID: "protection_level", Status: "pass"}, {RuleID: carriedDataRuleID, Status: "pass"}}
	doc := carriedGradeReportFixture("档案数据属于重要数据", "第二级")
	ReconcileTerminalAuditSummary(checked, nil, []Document{filing, doc})
	if checked[0].Status != "fail" || len(checked[0].findings) != 1 ||
		checked[1].Status != "fail" || len(checked[1].findings) != 1 || !checked[1].CrossMaterial {
		t.Fatalf("发布须保留程序证实的缺陷：%+v", checked)
	}
	falseMessage := "表六和定级报告 R04 的拟定数据级别不一致"
	checked = []Result{{RuleID: carriedDataRuleID, Status: "fail", Message: falseMessage,
		CrossMaterial: true, findings: []reviewFinding{{Kind: "cross_defect", Field: "report_data_classification",
			Text: falseMessage}}}}
	doc = carriedGradeReportFixture("档案数据属于一般数据", "第二级")
	ReconcileTerminalAuditSummary(checked, nil, []Document{filing, doc})
	if checked[0].Status == "fail" || checked[0].CrossMaterial || strings.Contains(checked[0].Message, falseMessage) ||
		slices.ContainsFunc(checked[0].findings, func(item reviewFinding) bool { return item.Kind == "cross_defect" }) {
		t.Fatalf("模型自由文本不能覆盖已证实一致的两处分类：%+v", checked[0])
	}
}
