package wordtext

import (
	"slices"
	"strings"
	"testing"
)

// TestAuditWordTracksVisibleContent 用途 验证修订和内容控件以当前可见正文为准。
// 参数 t 为合成 Word 正文的测试上下文。
// 返回值 无。
func TestAuditWordTracksVisibleContent(t *testing.T) {
	part := `<w:document xmlns:w="` + wordNamespace + `" xmlns:w14="` + word2010Namespace + `"><w:body>
<w:p><w:del><w:r><w:delText>旧等级</w:delText><w:t>旧第二级</w:t><w:tab/></w:r></w:del>
<w:ins><w:r><w:t>第三级</w:t></w:r></w:ins><w:r><w:delText>独立删除文字</w:delText></w:r></w:p>
<w:del><w:p><w:r><w:t>删除的独立段</w:t></w:r></w:p></w:del>
<w:p><w:sdt><w:sdtPr><w:dropDownList><w:listItem w:displayText="旧选项"/></w:dropDownList></w:sdtPr>
<w:sdtContent><w:r><w:t>当前选项</w:t></w:r></w:sdtContent></w:sdt>
<w:r><w:t> □IaaS </w:t></w:r><w:sdt><w:sdtPr><w14:checkbox><w14:checked/></w14:checkbox></w:sdtPr>
<w:sdtContent><w:r><w:t>缓存旧状态</w:t></w:r></w:sdtContent></w:sdt>
<w:r><w:t>PaaS □SaaS</w:t></w:r></w:p>
</w:body></w:document>`
	paragraphs, err := readParagraphs([]byte(part), nil, nil)
	want := []string{"第三级", "当前选项 □IaaS ☑PaaS □SaaS"}
	if err != nil || !slices.Equal(paragraphs, want) {
		t.Fatalf("读取正文 %q，期望 %q，错误 %v", paragraphs, want, err)
	}
}

// TestAuditWordKeepsNestedValuesAndMarksRepeatedHeaders 用途 验证续表数据和物理格位。
// 参数 t 为带合并与嵌套表格的测试上下文。
// 返回值 无。
func TestAuditWordKeepsNestedValuesAndMarksRepeatedHeaders(t *testing.T) {
	part := `<w:document xmlns:w="` + wordNamespace + `"><w:body><w:tbl>
<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:r><w:t>数据名称</w:t></w:r></w:p></w:tc>
<w:tc><w:p><w:r><w:t>数据规模</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>业务台账</w:t></w:r></w:p></w:tc>
<w:tc><w:p><w:r><w:t>规模</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>一万条</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p/></w:tc></w:tr>
<w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc><w:tc><w:p><w:r><w:t>待办数据</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>数据名称</w:t></w:r></w:p></w:tc>
<w:tc><w:p><w:r><w:t>数据规模</w:t></w:r></w:p></w:tc></w:tr>
</w:tbl></w:body></w:document>`
	var reader tableReader
	paragraphs, err := readParagraphs([]byte(part), &reader, nil)
	if err != nil || len(reader.tables) != 1 || len(reader.tables[0].Rows) != 4 ||
		!strings.Contains(reader.tables[0].Rows[1][1].Text, "一万条") || len(paragraphs) != 10 {
		t.Fatalf("原表和嵌套值未完整保留：%+v，%v", reader.tables, err)
	}
	prefix, marked, err := anchorParagraphs([]byte(part))
	if err != nil || !strings.Contains(string(marked), prefix+"cell_2_1_1") ||
		!strings.Contains(string(marked), prefix+"cell_1_3_2") {
		t.Fatalf("缺少嵌套格或纵向合并后右邻格的原始书签：%v", err)
	}
}

// TestAuditWordPreviewExposesWrappedTableCells 用途 验证插入段和表内块控件在定位副本中可见。
// 参数 t 为包含结构包装和局部命名空间的合成原件。
// 返回值 无。
func TestAuditWordPreviewExposesWrappedTableCells(t *testing.T) {
	part := `<w:document xmlns:w="` + wordNamespace + `"><w:body>
<w:ins><w:p><w:r><w:t>新增有效段落</w:t></w:r></w:p></w:ins>
<w:tbl><w:sdt xmlns:a="` + wordNamespace + `"><w:sdtPr/><w:sdtContent>
<a:tr><a:tc><a:sdt><a:sdtPr/><a:sdtContent><a:p><a:r><a:t>实填值</a:t></a:r></a:p>
</a:sdtContent></a:sdt></a:tc></a:tr></w:sdtContent></w:sdt></w:tbl>
</w:body></w:document>`
	prefix, marked, err := anchorParagraphs([]byte(part))
	if err != nil || strings.Contains(string(marked), "<w:ins") ||
		strings.Contains(string(marked), ":sdtContent") || !strings.Contains(string(marked), prefix+"cell_1_1_1") ||
		!strings.Contains(string(marked), "<a:tr xmlns:a=") {
		t.Fatalf("定位版式保留了渲染器无法展开的包装或丢失格位书签：%s，%v", marked, err)
	}
	got, err := readParagraphs(marked, nil, nil)
	if err != nil || !slices.Equal(got, []string{"新增有效段落", "实填值"}) {
		t.Fatalf("预览副本与审核正文不一致：%q，%v", got, err)
	}
}
