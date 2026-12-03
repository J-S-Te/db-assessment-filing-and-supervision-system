package filingaudit

import (
	"strings"
	"testing"
)

// TestFilingDetailScopeRequiresSelectedQuantity 用途 核验服务范围勾选及其条件必填数量。
// 参数 t 为含可定位 Word 值格的合成测试上下文。
// 返回值 无。
func TestFilingDetailScopeRequiresSelectedQuantity(t *testing.T) {
	for _, test := range []struct{ name, selected, status string }{
		{"跨省数量空白", "☑21跨省（___个省） □31跨地市（3 个地市）", "insufficient_evidence"},
		{"跨省数量实填", "☑21跨省（共 ３ 个省） □31跨地市（___个地市）", "checked"},
		{"跨地市数量空白", "☑31跨地市（___个地市）", "insufficient_evidence"},
		{"跨地市数量实填", "☑31跨地（市）（3 个地市）", "checked"},
		{"本地范围不要求跨区数量", "☑30地（市、区）内", "checked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			check := filingDetailSubcheckFixture(t, "地理服务范围", test.selected, filingServiceScopeField)
			if check.Status != test.status {
				t.Fatalf("服务范围状态 %s，应为 %s：%+v", check.Status, test.status, check)
			}
		})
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

// filingDetailSubcheckFixture 用途 通过实际 Word 读取入口取得一个字段的核验回执。
// 参数 t 为测试上下文，label、content 是实际两格，field 是字段标识。
// 返回值 含原始值格锚点及定位引文的回执。
func filingDetailSubcheckFixture(t *testing.T, label, content, field string) AuditSubcheck {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{label, content}})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	coverage := &Coverage{Subchecks: planFilingDetailSubchecks([]Document{doc})}
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	for _, check := range coverage.Subchecks {
		if check.Key != field {
			continue
		}
		if len(check.Evidence) != 1 || check.ScopeKey == "" ||
			check.Evidence[0].WordAnchor.Column != 2 || !strings.Contains(content, check.Evidence[0].Quote) {
			t.Fatalf("字段回执应保留实际选项格的原文和锚点：%+v", check)
		}
		return check
	}
	t.Fatalf("未登记字段 %s", field)
	return AuditSubcheck{}
}
