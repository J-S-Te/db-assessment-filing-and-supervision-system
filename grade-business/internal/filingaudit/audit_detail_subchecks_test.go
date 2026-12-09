package filingaudit

import (
	"strings"
	"testing"
)

// TestFilingDetailServiceOnlyChecksPresence 用途 验证两栏均只要求实填内容或勾选。
// 参数 t 为含可定位 Word 值格的合成测试上下文。
// 返回值 无。
func TestFilingDetailServiceOnlyChecksPresence(t *testing.T) {
	for _, test := range []struct{ name, selected, status string }{
		{"选项无附加数量", "☑21跨省（___个省） □31跨地市（___个地市）", "checked"},
		{"多个选项", "☑21跨省（___个省） ☑31跨地市（___个地市）", "checked"},
		{"只填写说明", "市内及周边地区", "checked"},
		{"选项全未勾选", "□21跨省（___个省） □31跨地市（___个地市）", "issue_found"},
		{"原格空白", "", "issue_found"},
		{"不可读标记", "�21跨省（___个省）", "insufficient_evidence"},
	} {
		t.Run(test.name, func(t *testing.T) {
			check := filingDetailSubcheckFixture(t, "地理服务范围", test.selected, filingServiceScopeField)
			if check.Status != test.status {
				t.Fatalf("服务范围状态 %s，应为 %s：%+v", check.Status, test.status, check)
			}
		})
	}
}

// TestFilingDetailServiceBoxesKeepOwnEvidence 用途 验证同一行两个框分别核对、分别引用。
// 参数 t 为含同一行四个物理单元格的合成 Word 测试上下文。
// 返回值 无。
func TestFilingDetailServiceBoxesKeepOwnEvidence(t *testing.T) {
	doc := filingDetailTestDocument(t, [][]string{{"地理服务范围", "□21跨省（___个省）", "服务对象", "单位员工及外部人员"}})
	coverage := &Coverage{Subchecks: planFilingDetailSubchecks([]Document{doc})}
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	var found int
	for _, check := range coverage.Subchecks {
		switch check.Key {
		case filingServiceScopeField:
			found++
			if check.Status != "issue_found" || len(check.Evidence) != 1 || check.Evidence[0].WordAnchor.Column != 2 {
				t.Errorf("未填地理范围不得被同一行服务对象补齐：%+v", check)
			}
		case filingServiceAudienceField:
			found++
			if check.Status != "checked" || len(check.Evidence) != 1 || check.Evidence[0].WordAnchor.Column != 4 ||
				check.Evidence[0].Quote != "单位员工及外部人员" {
				t.Errorf("服务对象说明应从自己的实填框取证：%+v", check)
			}
		}
	}
	if found != 2 {
		t.Fatalf("同一行应登记两个独立填写框，实际 %d 个", found)
	}
}

// TestFilingDetailServiceReadsExplanationAfterOptions 用途 验证原格保留未选模板时仍可引用实际说明段。
// 参数 t 为同一 Word 值格包含两个段落的测试上下文。
// 返回值 无。
func TestFilingDetailServiceReadsExplanationAfterOptions(t *testing.T) {
	doc := parseSyntheticFilingDocx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
		<w:body><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl><w:tr>
		<w:tc><w:p><w:r><w:t>服务对象</w:t></w:r></w:p></w:tc>
		<w:tc><w:p><w:r><w:t>□1单位内部人员 □2社会公众人员</w:t></w:r></w:p>
		<w:p><w:r><w:t>社区居民和本单位员工</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`)
	for _, check := range planFilingDetailSubchecks([]Document{doc}) {
		if check.Key != filingServiceAudienceField {
			continue
		}
		if check.Status != "checked" || len(check.Evidence) != 1 || check.Evidence[0].Quote != "社区居民和本单位员工" {
			t.Fatalf("保留模板选项不影响原格的说明填写：%+v", check)
		}
		return
	}
	t.Fatal("未登记服务对象")
}

// TestFilingDetailServiceLegacyTextUsesBoundedField 用途 在无物理单元格时只使用表二 05 自身实填原文。
// 参数 t 为旧版材料、相邻字段和同名章节干扰的测试上下文。
// 返回值 无。
func TestFilingDetailServiceLegacyTextUsesBoundedField(t *testing.T) {
	doc := auditFixture(form, "旧备案表.pdf", "表二 定级对象情况", "05 服 务 范 围",
		"06 网络平台：互联网", "服 务 对 象：社区居民", "表三 定级情况", "地理服务范围：省内")
	var found int
	for _, check := range planFilingDetailSubchecks([]Document{doc}) {
		switch check.Key {
		case filingServiceScopeField:
			found++
			if check.Status != "insufficient_evidence" {
				t.Errorf("相邻网络平台或同名字段不得补齐未定位的服务范围：%+v", check)
			}
		case filingServiceAudienceField:
			found++
			if check.Status != "checked" || len(check.Evidence) != 1 ||
				check.Evidence[0].Location != doc.Lines[3].Location || check.Evidence[0].Quote != "社区居民" {
				t.Errorf("服务对象应使用自己的实填原文：%+v", check)
			}
		}
	}
	if found != 2 {
		t.Fatalf("旧版材料缺少两条独立填写回执，实际 %d 条", found)
	}
}

// TestFilingDetailInterconnectionRequiresSelectedName 用途 核验所选互联对象自己的实填名称。
// 参数 t 为含可定位 Word 值格的合成测试上下文。
// 返回值 无。
func TestFilingDetailInterconnectionRequiresSelectedName(t *testing.T) {
	for _, test := range []struct{ name, selected, status string }{
		{"未选项名称不能补齐已选项", "□1与其他行业系统连接（甲） ☑3与本单位其他系统连接（___）",
			"insufficient_evidence"},
		{"标注名称", "☑3与本单位其他系统连接（合成系统）", "checked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			check := filingDetailSubcheckFixture(t, "07 网络互联情况", test.selected, filingInterconnectionField)
			if check.Status != test.status {
				t.Fatalf("互联字段状态 %s，应为 %s：%+v", check.Status, test.status, check)
			}
		})
	}
}

// TestFilingDetailDataFlowRequiresInternalParties 用途 核对表六 10 只用明确内部主体，表六 11 另判。
// 参数 t 为带物理表格、流转内容及交互选项的测试上下文。
// 返回值 无。
func TestFilingDetailDataFlowRequiresInternalParties(t *testing.T) {
	for _, scenario := range []struct {
		source, destination, want string
		evidence                  int
	}{
		{"本单位信息中心", "本单位内部服务部", "checked", 2},
		{"无", "无", "checked", 2},
		{"本单位系统生成", "无", "checked", 2},
		{"无", "本单位内部服务部", "checked", 2},
		{"省档案管理平台", "共享交换中心", "insufficient_evidence", 2},
		{"外部单位：合成来源机构", "本单位内部服务部", "insufficient_evidence", 2},
		{"外部单位：合成来源机构", "合成接收机构（本单位以外）", "insufficient_evidence", 2},
	} {
		t.Run(scenario.source, func(t *testing.T) {
			var markup strings.Builder
			markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
			markup.WriteString(`<w:body><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
			writeObjectFieldRows(&markup, [][]string{
				{"10单位间数据流转情况", "数据来源单位1____" + scenario.source + "__"},
				{"", "数据流出单位1____" + scenario.destination + "___"},
				{"11与其他数据处理者的交互情况", "☑4无交互"},
			})
			markup.WriteString(`</w:tbl></w:body></w:document>`)
			doc := parseSyntheticFilingDocx(t, markup.String())
			assertSeparateFilingDataFlow(t, doc, scenario.want, scenario.evidence)
		})
	}
}

// assertSeparateFilingDataFlow 用途 验证第 10、11 项的独立状态和可引用原文。
// 参数 t、doc、want、evidence 为测试上下文、样本原件及第 10 项预期状态与引文数。
// 返回值 无。
func assertSeparateFilingDataFlow(t *testing.T, doc Document, want string, evidence int) {
	t.Helper()
	var found int
	for _, check := range planFilingDetailSubchecks([]Document{doc}) {
		switch check.Key {
		case filingInternalFlowField:
			found++
			if check.Status != want || len(check.Evidence) != evidence {
				t.Errorf("第 10 项保留实填原文，仅确认明确归属的内部流转：%+v", check)
			}
			if want == "insufficient_evidence" && !strings.Contains(check.Message, "归属") {
				t.Errorf("第 10 项已找到填报时须说明待核的是归属：%+v", check)
			}
		case filingExternalInteractionField:
			found++
			if check.Status != "checked" || len(check.Evidence) != 1 || check.Evidence[0].Quote != "☑4无交互" {
				t.Errorf("第 11 项需要用自己实际勾选的交互类别：%+v", check)
			}
		}
	}
	if found != 2 {
		t.Fatalf("表六 10 与 11 分别需要回执，实际 %d 条", found)
	}
}

// filingDetailSubcheckFixture 用途 通过实际 Word 读取入口取得一个字段的核验回执。
// 参数 t 为测试上下文，label、content 是实际两格，field 是字段标识。
// 返回值 含原始值格锚点及定位引文的回执。
func filingDetailSubcheckFixture(t *testing.T, label, content, field string) AuditSubcheck {
	t.Helper()
	doc := filingDetailTestDocument(t, [][]string{{label, content}})
	coverage := &Coverage{Subchecks: planFilingDetailSubchecks([]Document{doc})}
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	for _, check := range coverage.Subchecks {
		if check.Key != field {
			continue
		}
		if check.ScopeKey == "" || check.Status == "checked" && len(check.Evidence) == 0 {
			t.Fatalf("字段回执缺少独立范围或核对原文：%+v", check)
		}
		if len(check.Evidence) != 0 && content != "" &&
			(check.Evidence[0].WordAnchor.Column != 2 || !strings.Contains(content, check.Evidence[0].Quote)) {
			t.Fatalf("字段回执应保留实际选项格的原文和锚点：%+v", check)
		}
		return check
	}
	t.Fatalf("未登记字段 %s", field)
	return AuditSubcheck{}
}

// filingDetailDocument 用途 构建使用生产 Word 解析器的表二测试原件。
// 参数 t 为测试上下文，rows 为每行的实际物理单元格文字。
// 返回值 已解析且带物理表布局的备案材料。
func filingDetailTestDocument(t *testing.T, rows [][]string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, rows)
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	return parseSyntheticFilingDocx(t, markup.String())
}

// TestFilingDetailDataFlowAcceptsExplicitNoInternalFlow 用途 验证写明无内部流转与第 11 项无交互各自成立。
// 参数 t 为包含独立实际填报的合成备案表测试上下文。
// 返回值 无。
func TestFilingDetailDataFlowAcceptsExplicitNoInternalFlow(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
	<w:body><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"10单位间数据流转情况", "不涉及内部流转"},
		{"11与其他数据处理者的交互情况", "☑4无交互"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	assertSeparateFilingDataFlow(t, doc, "checked", 1)
}
