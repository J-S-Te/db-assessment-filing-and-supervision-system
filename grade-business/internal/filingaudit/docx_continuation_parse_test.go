package filingaudit

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// buildContinuationDOCX 用途 生成含两张等级矩阵表（第二张标注续表）和建议等级干扰段的真实 DOCX。
// 参数 无。
// 返回值 DOCX 字节及读取大小。
func buildContinuationDOCX(t *testing.T) []byte {
	t.Helper()
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>定级对象名称：乙业务系统</w:t></w:r></w:p>
<w:p><w:r><w:t>建议等级：第四级</w:t></w:r></w:p>
<w:p><w:r><w:t>业务信息安全保护等级矩阵表</w:t></w:r></w:p>
<w:tbl>
<w:tr><w:tc><w:p><w:r><w:t>业务信息安全保护等级矩阵表</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>侵害程度</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>对象</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>一般损害</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>严重损害</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>特别严重损害</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>公民</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第一级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第二级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>法人</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第二级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第四级</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>国家</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第四级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第五级</w:t></w:r></w:p></w:tc></w:tr>
</w:tbl>
<w:p><w:r><w:t>系统服务安全保护等级矩阵表（续表）</w:t></w:r></w:p>
<w:tbl>
<w:tr><w:tc><w:p><w:r><w:t>系统服务安全保护等级矩阵表</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>侵害程度</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>对象</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>一般损害</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>严重损害</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>特别严重损害</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>公民</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第一级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第二级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>法人</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第二级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第四级</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>国家</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第四级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第五级</w:t></w:r></w:p></w:tc></w:tr>
</w:tbl>
<w:p><w:r><w:t>最终安全保护等级：第三级</w:t></w:r></w:p>
</w:body></w:document>`
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	parts := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   doc,
	}
	for name, content := range parts {
		writer, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// TestDOCXContinuationTablesKeepBothMatrices 用途 验证真实 DOCX 中跨页续表的两张矩阵都被解析并保留建议等级干扰段。
// 参数 t 为合成 DOCX 测试上下文。
// 返回值 无。
func TestDOCXContinuationTablesKeepBothMatrices(t *testing.T) {
	data := buildContinuationDOCX(t)
	lines, err := Parse(t.Context(), "乙定级报告.docx", bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("真实 DOCX 解析失败：%v", err)
	}
	physical := map[int]bool{}
	texts := map[int][]string{}
	suggested, matrixCells := false, 0
	for _, line := range lines {
		if line.Matrix != nil {
			matrixCells++
			physical[line.Matrix.physicalTable] = true
			texts[line.Matrix.physicalTable] = append(texts[line.Matrix.physicalTable], line.Matrix.ActualText)
		}
		if strings.Contains(line.Text, "建议等级") {
			suggested = true
			if line.Matrix != nil {
				t.Fatalf("建议等级干扰段不得进入矩阵：%+v", line)
			}
		}
	}
	if matrixCells == 0 || len(physical) != 2 {
		t.Fatalf("两张续表矩阵都应解析，实际单元格=%d 表=%v", matrixCells, physical)
	}
	for table := 1; table <= 2; table++ {
		joined := strings.Join(texts[table], ",")
		if len(texts[table]) < 4 || !strings.Contains(joined, "第四级") || !strings.Contains(joined, "第五级") {
			t.Fatalf("续表 %d 的矩阵内容不完整：%v", table, texts[table])
		}
	}
	if !suggested {
		t.Fatal("建议等级干扰段应在正文中保留")
	}
	for _, line := range lines {
		if strings.Contains(line.Text, "最终安全保护等级") && line.Matrix != nil {
			t.Fatalf("最终等级正文不得被误标为矩阵：%+v", line)
		}
	}
}
