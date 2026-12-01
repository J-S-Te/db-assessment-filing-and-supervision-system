package wordtext

import "testing"

// TestDOCXCheckboxControlsKeepSavedState 用途 核对 Word 控件和正文选项的相对顺序。
// 参数 t 为带真实 Word 控件结构及缓存字符的合成正文。
// 返回值 无。
func TestDOCXCheckboxControlsKeepSavedState(t *testing.T) {
	const document = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>
<w:p><w:r><w:t>适用范围</w:t></w:r>
<w:sdt><w:sdtPr><w14:checkbox><w14:checked w14:val="1"/></w14:checkbox></w:sdtPr>
<w:sdtContent><w:r><w:t>☑</w:t></w:r></w:sdtContent></w:sdt>
<w:r><w:t>省内</w:t></w:r>
<w:sdt><w:sdtPr><w14:checkbox/></w:sdtPr><w:sdtContent><w:r><w:t>☒</w:t></w:r></w:sdtContent></w:sdt>
<w:r><w:t>跨省</w:t></w:r>
<w:sdt><w:sdtPr><w14:checkbox><w14:checked/></w14:checkbox></w:sdtPr><w:sdtContent/></w:sdt>
<w:r><w:t>其他</w:t></w:r></w:p>
<w:p><w:sdt><w:sdtPr/><w:sdtContent><w:r><w:t>一般控件内容</w:t></w:r></w:sdtContent></w:sdt></w:p>
</w:body></w:document>`
	paragraphs, err := readParagraphs([]byte(document), nil, nil)
	if err != nil || len(paragraphs) != 2 || paragraphs[0] != "适用范围☑省内□跨省☑其他" ||
		paragraphs[1] != "一般控件内容" {
		t.Fatalf("复选框状态或正文次序错误：%+v %v", paragraphs, err)
	}
}

// TestDOCXCheckboxFormFieldUsesCurrentValue 用途 验证旧表单字段优先读当前值。
// 参数 t 为带有效及非复选框字段的合成正文。
// 返回值 无。
func TestDOCXCheckboxFormFieldUsesCurrentValue(t *testing.T) {
	const document = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p>
<w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:checkBox>
<w:default w:val="true"/><w:checked w:val="false"/></w:checkBox></w:ffData></w:fldChar></w:r>
<w:r><w:instrText> FORMCHECKBOX </w:instrText></w:r>
<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>☑</w:t></w:r>
<w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t>未选</w:t></w:r>
<w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:checkBox>
<w:default w:val="true"/></w:checkBox></w:ffData></w:fldChar></w:r>
<w:r><w:instrText> FORMCHECKBOX </w:instrText></w:r>
<w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t>已选</w:t></w:r>
<w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:checkBox>
<w:checked w:val="true"/></w:checkBox></w:ffData></w:fldChar></w:r>
<w:r><w:instrText> FORMTEXT </w:instrText></w:r>
<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>原文字段</w:t></w:r>
<w:r><w:fldChar w:fldCharType="end"/></w:r>
</w:p></w:body></w:document>`
	paragraphs, err := readParagraphs([]byte(document), nil, nil)
	if err != nil || len(paragraphs) != 1 || paragraphs[0] != "□未选☑已选原文字段" {
		t.Fatalf("未按保存状态读取旧版表单字段：%+v %v", paragraphs, err)
	}
}
