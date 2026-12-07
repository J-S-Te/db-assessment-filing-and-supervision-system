package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingDataInventoryExplicitScope 用途 验证完整名录、具名下限和不能用于推定张数的说明。
// 参数 t 为只包含合成定级报告文字的测试上下文。
// 返回值 无。
func TestFilingDataInventoryExplicitScope(t *testing.T) {
	scenarios := []struct {
		name     string
		lines    []string
		names    []string
		complete bool
	}{
		{"明确完整名单", []string{"R04 （四）承载数据",
			"本次定级范围内数据分类最小单元共 2 类，分别为办件记录、操作日志。"},
			[]string{"办件记录", "操作日志"}, true},
		{"无单独总数的全量名单", []string{"（四）承载数据",
			"数据分类最小单元清单（全量）：办件记录、操作日志。"},
			[]string{"办件记录", "操作日志"}, true},
		{"现行中文数目", []string{"R04 承载数据",
			"本系统的数据分类最小单元共两类，分别是办件记录、操作日志。"},
			[]string{"办件记录", "操作日志"}, true},
		{"普通具名分级", []string{"R04 承载数据", "办件记录属于一般数据。", "R06 业务信息描述",
			"操作日志划为一般数据。"}, []string{"办件记录", "操作日志"}, false},
		{"名单数目不一致", []string{"R04 承载数据",
			"本次定级范围内数据分类最小单元共 3 类，分别为办件记录、操作日志。"},
			[]string{"办件记录", "操作日志"}, false},
		{"声明总数冲突", []string{"R04 承载数据", "数据分类最小单元完整清单：办件记录、操作日志。",
			"本次定级范围内共3类数据。"}, []string{"办件记录", "操作日志"}, false},
		{"一般字段叙事", []string{"R04 承载数据", "主要数据类型：办件记录、操作日志。",
			"涉及个人信息：是", "表六（2/1）数据摸底调查表"}, nil, false},
		{"示例段落", []string{"R04 承载数据", "示例：", "数据分类最小单元完整清单：示例记录。",
			"如有必要可填写其他类型。"}, nil, false},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			doc := filingInventoryReportFixture(t, scenario.lines, nil)
			got := reportFilingDataInventory(doc)
			var names []string
			for _, entry := range got.entries {
				names = append(names, entry.text)
				if entry.source.Location == "" || !strings.Contains(entry.source.Quote, entry.text) {
					t.Errorf("数据分类单元缺少真实原文锚点：%+v", entry)
				}
			}
			if !slices.Equal(names, scenario.names) || got.complete != scenario.complete {
				t.Errorf("分类单元或完整性不符：%v，%t，证据 %+v", names, got.complete, got.evidence)
			}
		})
	}
}

// TestFilingDataInventoryStructuredScope 用途 由同节独立总数和可定位的数据名称列复算完整性。
// 参数 t 为通过正式 Word 解析的合成报告测试上下文。
// 返回值 无。
func TestFilingDataInventoryStructuredScope(t *testing.T) {
	rows := [][]string{{"序号", "数据名称", "数据级别"}, {"1", "办件记录", "一般数据"}, {"2", "操作日志", "一般数据"}}
	for _, scenario := range []struct {
		name         string
		headings     []string
		wantCount    int
		wantComplete bool
	}{
		{"有当前范围总数", []string{"R04 承载数据", "本次定级范围内共2类数据。", "1、数据分类分级清单"}, 2, true},
		{"表题明确为全量", []string{"R04 承载数据", "1、数据分类最小单元清单（完整）"}, 2, true},
		{"仅表题含张数", []string{"R04 承载数据", "数据分类分级清单（2/1）"}, 2, false},
		{"未声明总数", []string{"R06 业务信息描述"}, 2, false},
		{"不同章节总数", []string{"R04 承载数据", "本次定级范围内共2类数据。", "R06 业务信息描述"}, 2, false},
		{"示例表", []string{"R04 承载数据", "数据分类分级示例"}, 0, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			got := reportFilingDataInventory(filingInventoryReportFixture(t, scenario.headings, rows))
			if len(got.entries) != scenario.wantCount || got.complete != scenario.wantComplete {
				t.Fatalf("分类单元或完整性不符：%+v", got)
			}
			if got.complete && !slices.ContainsFunc(got.evidence, func(ref Evidence) bool {
				return ref.Location != "" && (strings.Contains(ref.Quote, "本次定级范围内共2类数据") ||
					strings.Contains(ref.Quote, "数据分类最小单元清单（完整）"))
			}) {
				t.Errorf("完整结论缺少独立范围引文：%+v", got.evidence)
			}
		})
	}
}

// TestFilingDataInventoryRejectsIncompletePhysicalRows 用途 确认重复、空白、多段和叙事不能补足结构清单。
// 参数 t 为真实解析合成 Word 文档的测试上下文。
// 返回值 无。
func TestFilingDataInventoryRejectsIncompletePhysicalRows(t *testing.T) {
	for _, scenario := range []struct {
		name string
		rows [][]string
	}{
		{"重复名称行", [][]string{{"1", "办件记录", "一般数据"}, {"2", "办件记录", "一般数据"}}},
		{"空白名称行", [][]string{{"1", "办件记录", "一般数据"}, {"2", "", "一般数据"}}},
		{"同格多名称", [][]string{{"1", "办件记录、操作日志", "一般数据"}, {"2", "统计数据", "一般数据"}}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			rows := append([][]string{{"序号", "数据名称", "数据级别"}}, scenario.rows...)
			doc := filingInventoryReportFixture(t, []string{"R04 承载数据", "本次定级范围内共2类数据。",
				"操作日志属于一般数据。"}, rows)
			if got := reportFilingDataInventory(doc); got.complete {
				t.Fatalf("物理清单缺陷不能用叙事补成全量：%+v", got)
			}
		})
	}
}

// TestFilingTableSixIdentifiesSingleFilledDataName 用途 验证表六 01 的唯一实填单元及可信锚点。
// 参数 t 为通过正式 Word 解析的合成备案表测试上下文。
// 返回值 无。
func TestFilingTableSixIdentifiesSingleFilledDataName(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		rows  [][]string
		value string
	}{
		{"独立值格", [][]string{{"01数据名称", "办件记录", "02拟定数据级别", "一般"}}, "办件记录"},
		{"同格实填", [][]string{{"０１ 数据名称：操作日志"}}, "操作日志"},
		{"同格无冒号", [][]string{{"01数据名称 操作日志"}}, "操作日志"},
		{"合并格续段", [][]string{{"01数据名称\n操作日志"}}, "操作日志"},
		{"相邻字段", [][]string{{"01数据名称", "02拟定数据级别", "一般"}}, ""},
		{"多名不能自行拆分", [][]string{{"01数据名称", "办件记录、操作日志"}}, ""},
		{"并列名称不能算一类", [][]string{{"01数据名称", "办件记录与操作日志"}}, ""},
		{"个人信息明确是实填名称", [][]string{{"01数据名称", "个人信息"}}, "个人信息"},
		{"重复且冲突", [][]string{{"01数据名称", "办件记录"}, {"01数据名称", "操作日志"}}, ""},
		{"留空", [][]string{{"01数据名称", "____"}}, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", scenario.rows)
			tables := filingSubcheckTables(doc, 6)
			if len(tables) != 1 {
				t.Fatalf("合成原件未读取到表六：%+v", doc.Lines)
			}
			got, ok := filingTableSixData(doc, tables[0])
			if ok != (scenario.value != "") || got.text != scenario.value {
				t.Fatalf("表六 01 实填不符：%+v %t", got, ok)
			}
			if ok && (got.source.Location == "" || !strings.Contains(got.source.Quote, got.text)) {
				t.Errorf("表六 01 缺少实际填报原文：%+v", got.source)
			}
		})
	}
}

// TestFilingTableSixMergedWordCells 用途 验证跨列标签与纵向续格的实填证据边界。
// 参数 t 为真实解析含横向和纵向合并合成单元格的测试上下文。
// 返回值 无。
func TestFilingTableSixMergedWordCells(t *testing.T) {
	for _, scenario := range []struct {
		name, rows, want string
	}{
		{"横跨两列标签不跳过实格",
			`<w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>01数据名称</w:t></w:r></w:p></w:tc>
			<w:tc><w:p><w:r><w:t>操作日志</w:t></w:r></w:p></w:tc></w:tr>`, "操作日志"},
		{"纵向合并续格不能借名",
			`<w:tr><w:tc><w:p><w:r><w:t>其他栏</w:t></w:r></w:p></w:tc>
			<w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>其他值</w:t></w:r></w:p></w:tc></w:tr>
			<w:tr><w:tc><w:p><w:r><w:t>01数据名称</w:t></w:r></w:p></w:tc>
			<w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc></w:tr>`, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc := parseSyntheticFilingDocx(t,
				`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
				<w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`+scenario.rows+
					`</w:tbl></w:body></w:document>`)
			tables := filingSubcheckTables(doc, 6)
			if len(tables) != 1 {
				t.Fatalf("未读取表六：%+v", doc.Lines)
			}
			got, valid := filingTableSixData(doc, tables[0])
			if got.text != scenario.want || valid != (scenario.want != "") {
				t.Fatalf("读取合并格名称不符：%+v %t", got, valid)
			}
		})
	}
}

// filingInventoryReportFixture 用途 通过正式 Word 入口读取合成报告的段落和可选表格。
// 参数 t 为测试上下文，headings 为实际段落，rows 为可选的独立物理数据表行。
// 返回值 已解析的合成定级报告。
func filingInventoryReportFixture(t *testing.T, headings []string, rows [][]string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, heading := range headings {
		markup.WriteString("<w:p><w:r><w:t>" + heading + "</w:t></w:r></w:p>")
	}
	if len(rows) != 0 {
		markup.WriteString("<w:tbl>")
		writeObjectFieldRows(&markup, rows)
		markup.WriteString("</w:tbl>")
	}
	markup.WriteString("</w:body></w:document>")
	doc := parseSyntheticFilingDocx(t, markup.String())
	doc.Kind = report
	return doc
}
