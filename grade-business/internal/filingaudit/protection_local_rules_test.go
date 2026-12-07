package filingaudit

import (
	"archive/zip"
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLocalFilingProtectionRequiresHighestSelectedGrade 用途 核对物理表三实勾等级并独立复算取高。
// 参数 t 为包含空框、实勾及重复物理表三的合成测试上下文。
// 返回值 无。
func TestLocalFilingProtectionRequiresHighestSelectedGrade(t *testing.T) {
	for _, test := range []struct {
		name, final     string
		split, conflict bool
	}{
		{"最终勾低", "☑第二级 □第三级 □第四级 □第五级", false, true},
		{"最终选高", "□第二级 ☑第三级 □第四级 □第五级", false, false},
		{"不同表不得合并", "☑第二级 □第三级 □第四级 □第五级", true, false},
		{"仅空框不得推断最终等级", "□第二级 □第三级 □第四级 □第五级", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := auditFixture(form, "合成备案表.docx", "确定业务信息安全保护等级", "□第一级 ☑第二级 □第三级",
				"确定系统服务安全保护等级", "□第一级 □第二级 ☑第三级",
				"定级对象安全保护等级", test.final)
			for i := 0; i < len(doc.Lines); i += 2 {
				page := 1
				if test.split && i == 2 {
					page = 2
				}
				doc.Lines[i].FormRow = &filingFormRow{Table: 3, Page: page, Cells: []filingFormCell{
					{Line: i, Text: doc.Lines[i].Text}, {Line: i + 1, Text: doc.Lines[i+1].Text},
				}}
			}
			result := filingRuleResult(t, Evaluate([]Document{doc}, Unit{}, time.Time{}), "protection_level")
			if failed := result.Status == "fail"; failed != test.conflict {
				t.Fatalf("物理表三取高判定错误，期望冲突=%t，实际 %+v", test.conflict, result)
			}
			if test.conflict {
				for _, text := range []string{"☑第二级", "☑第三级", "定级对象安全保护等级"} {
					if !strings.Contains(result.Message, "第三级") ||
						!slices.ContainsFunc(result.Evidence, func(e Evidence) bool {
							return e.Location != "" && strings.Contains(e.Quote, text)
						}) {
						t.Fatalf("应保留取高三项真实出处，缺少 %q：%+v", text, result)
					}
				}
			}
		})
	}
}

// TestLocalReportMatrixChecksAllFixedText 用途 核对无着色时两张表的固定文字也能单独报告差异。
// 参数 t 为包含未选错字格、错轴名及表头的合成测试上下文。
// 返回值 无。
func TestLocalReportMatrixChecksAllFixedText(t *testing.T) {
	doc := auditFixture(report, "合成定级报告.docx", "换掉的表头", "严重受损", "2", "改过的列标题")
	for i, cell := range []matrixCell{
		{Table: 1, X: 1, Y: -1, ActualText: "换掉的表头"},
		{Table: 1, X: 2, Y: 0, ActualText: "严重受损"},
		{Table: 1, X: 2, Y: 1, ActualText: "2"},
		{Table: 2, X: 1, Y: 0, ActualText: "改过的列标题"},
	} {
		doc.Lines[i].Matrix = &cell
	}
	var got evaluation
	checkReportProtection(&got, doc)
	for i, expected := range []string{"对相应客体的侵害程度", "严重损害", "第二级", "一般损害"} {
		actual := doc.Lines[i].Text
		if !slices.ContainsFunc(got.Failed, func(message string) bool {
			return strings.Contains(message, actual) && strings.Contains(message, expected)
		}) {
			t.Errorf("应明确指出 %q 和模板 %q 的差异，实际 %+v", actual, expected, got.Failed)
		}
	}
}

// TestLocalReportMatrixListsWrongMarkedCells 用途 将单一已证实客体和程度下多标的坐标按可见底纹取证。
// 参数 t 为含正文及两处着色交叉格的合成测试上下文。
// 返回值 无。
func TestLocalReportMatrixListsWrongMarkedCells(t *testing.T) {
	doc := auditFixture(report, "合成定级报告.docx",
		"系统服务受到破坏时所侵害的客体", "公民、法人和其他组织的合法权益",
		"系统服务受到破坏时的侵害程度", "会对公民、法人和其他组织的合法权益造成严重损害",
		"系统服务安全保护等级为第二级", "第二级", "第一级")
	doc.Lines[5].Matrix = &matrixCell{Table: 2, X: 2, Y: 1, ActualText: "第二级", DirectFill: "A6A6A6"}
	doc.Lines[6].Matrix = &matrixCell{Table: 2, X: 1, Y: 1, ActualText: "第一级", DirectFill: "00FF00"}
	var got evaluation
	checkReportProtection(&got, doc)
	if !slices.ContainsFunc(got.Failed, func(message string) bool {
		return strings.Contains(message, "表二") && strings.Contains(message, "X=1，Y=1") &&
			strings.Contains(message, "00FF00")
	}) {
		t.Fatalf("应以明确的错选坐标和颜色定位多标，实际 %+v", got)
	}
}

// TestLocalMatrixPreservesChangedMergedHeader 用途 保留可定位表名及形状明确的错字列头。
// 参数 t 为通过真实 DOCX 解析入口读取合成表格的测试上下文。
// 返回值 无。
func TestLocalMatrixPreservesChangedMergedHeader(t *testing.T) {
	var document bytes.Buffer
	archive := zip.NewWriter(&document)
	entry, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(entry, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>表二 系统服务安全保护等级矩阵表</w:t></w:r></w:p><w:tbl>`)
	for _, row := range [][]string{
		{"系统服务安全被破坏时所侵害的客体", "对相应客体的侵害程度"},
		{"一般损害", "严重受损", "特别严重损害"},
		{"公民、法人和其他组织的合法权益", "第一级", "第二级", "第二级"},
		{"社会秩序、公共利益", "第二级", "第三级", "第四级"},
		{"国家安全或地区安全、国计民生", "第四级", "第五级", "第五级"},
	} {
		fmt.Fprint(entry, "<w:tr>")
		for _, value := range row {
			fmt.Fprintf(entry, "<w:tc><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:tc>", value)
		}
		fmt.Fprint(entry, "</w:tr>")
	}
	fmt.Fprint(entry, "</w:tbl></w:body></w:document>")
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "合成定级报告.docx", bytes.NewReader(document.Bytes()),
		int64(document.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(lines, func(line Line) bool {
		cell := line.Matrix
		return cell != nil && cell.Table == 2 && cell.X == 2 && cell.Y == 0 && cell.ActualText == "严重受损"
	}) {
		t.Fatal("合并表头中改写的严重损害列应保留真实坐标和文字")
	}
}

// TestLocalBusinessDataFloorUsesNamedData 用途 只以同报告 R04/R06 共同实填数据级别确认下限。
// 参数 t 为多份纯合成的报告数据分类和正文等级测试上下文。
// 返回值 无。
func TestLocalBusinessDataFloorUsesNamedData(t *testing.T) {
	for _, test := range []struct {
		name, first, second, grade string
		conflict                   bool
	}{
		{"核心下限不足", "应急指挥记录属于核心数据", "应急指挥记录属于核心数据", "第三级", true},
		{"重要下限不足", "应急指挥记录属于重要数据", "应急指挥记录属于重要数据", "第二级", true},
		{"个人信息不等于重要数据", "应急指挥记录属于一般数据", "应急指挥记录属于一般数据", "第二级", false},
		{"两处数据不同口径", "应急指挥记录属于核心数据", "市民建议属于一般数据", "第二级", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := auditFixture(report, "合成定级报告.docx", "（四）承载数据", test.first,
				"（五）安全责任", "1、业务信息描述", test.second, "业务信息安全保护等级为"+test.grade)
			var got evaluation
			checkReportProtection(&got, doc)
			if conflict := slices.ContainsFunc(got.Failed, func(message string) bool {
				return strings.Contains(message, "R09") && strings.Contains(message, "下限")
			}); conflict != test.conflict {
				t.Fatalf("期望明确低于本数据下限=%t，实际 %+v", test.conflict, got)
			}
		})
	}
}

// TestLocalProtectionDoesNotCompareUnnamedObjects 用途 防止两份未建立同一对象关系的材料因等级不同被错误判为跨件冲突。
// 参数 t 为一对有确切等级但没有共用对象身份的合成材料测试上下文。
// 返回值 无。
func TestLocalProtectionDoesNotCompareUnnamedObjects(t *testing.T) {
	docs := []Document{
		auditFixture(form, "合成备案表.docx", "定级对象安全保护等级：第三级"),
		auditFixture(report, "合成定级报告.docx", "最终安全保护等级：第二级"),
	}
	result := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "protection_level")
	if result.Status == "fail" || !strings.Contains(result.Message, "同一定级对象") {
		t.Fatalf("没有实填对象关系时只能待核，实际 %+v", result)
	}
}

// TestLocalBusinessFloorKeepsMatrixIntersection 用途 允许报告以数据下限提级并保留唯一已证实客体的原矩阵坐标。
// 参数 t 为包含完整程度与客体陈述、两个数据小节和实际选格的合成测试上下文。
// 返回值 无。
func TestLocalBusinessFloorKeepsMatrixIntersection(t *testing.T) {
	doc := auditFixture(report, "合成定级报告.docx", "（四）承载数据", "应急指挥记录属于核心数据",
		"1、业务信息描述", "应急指挥记录属于核心数据",
		"业务信息受到破坏时的侵害程度", "会对公民、法人和其他组织的合法权益造成严重损害",
		"业务信息安全保护等级为第四级", "公民、法人和其他组织的合法权益", "严重损害", "第二级")
	for i, coord := range [][2]int{{0, 1}, {2, 0}, {2, 1}} {
		doc.Lines[7+i].Matrix = &matrixCell{Table: 1, X: coord[0], Y: coord[1],
			ActualText: doc.Lines[7+i].Text, DirectFill: "A6A6A6"}
	}
	var got evaluation
	checkReportProtection(&got, doc)
	if len(got.Failed) != 0 || !slices.ContainsFunc(got.Notes, func(note string) bool {
		return strings.Contains(note, "第二级") && strings.Contains(note, "下限调整后为第四级")
	}) {
		t.Fatalf("同一客体的矩阵交叉值与明确下限提级应分别保留，实际 %+v", got)
	}
}
