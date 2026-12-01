package wordtext

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"os"
	"strings"
	"testing"
)

// TestLegacyWordKeepsFontEncodedCheckboxes 用途 验证按正文位置还原直接字体格式的方框。
// 参数 t 为模拟另存旧版 Word 的文本及字符属性测试上下文。
// 返回值 无。
func TestLegacyWordKeepsFontEncodedCheckboxes(t *testing.T) {
	document := make([]byte, 1024)
	for i, code := range []uint16{0x0030, 0xf052, 0xf052} {
		binary.LittleEndian.PutUint16(document[80+i*2:], code)
	}
	page := document[512:]
	for i, offset := range []uint32{80, 84, 86} {
		binary.LittleEndian.PutUint32(page[i*4:], offset)
	}
	page[511], page[12] = 2, 200
	copy(page[400:], []byte{8, 0x4f, 0x4a, 0, 0, 0x51, 0x4a, 0, 0})
	formats := []byte{80, 0, 0, 0, 86, 0, 0, 0, 1, 0, 0, 0}
	fonts := make([]byte, 68)
	fonts[0], fonts[4] = 1, 63
	for i, char := range "Wingdings 2" {
		binary.LittleEndian.PutUint16(fonts[44+i*2:], uint16(char))
	}
	pieces := make([]byte, 16)
	pieces[4], pieces[10] = 3, 80
	runs := legacyCharacterRuns(document, formats, fonts, false)
	got, err := decodePieces(document, pieces, 3, runs, nil)
	if err != nil || string(got) != "□☑\uf052" {
		t.Fatalf("只应还原有对应字体的方框，得到 %q，错误 %v", got, err)
	}
}

// TestLegacyFilingFormKeepsCheckboxes 用途 核对 2025 版备案表保留隶属关系的五个原始方框。
// 参数 t 为真实制式 Word 模板的测试上下文。
// 返回值 无。
func TestLegacyFilingFormKeepsCheckboxes(t *testing.T) {
	template := os.Getenv("FILING_WORD_TEST_DOC")
	if template == "" {
		t.Skip("未提供用于联验的旧版 Word 备案表")
	}
	data, err := os.ReadFile(template)
	if err != nil {
		t.Fatal(err)
	}
	paragraphs, err := DOC(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for i, paragraph := range paragraphs {
		if paragraph != "隶属关系" || i+2 >= len(paragraphs) {
			continue
		}
		options := strings.Join(paragraphs[i+1:i+3], " ")
		for _, want := range []string{"□1中央", "□2省", "□3地", "□4县", "□9其他"} {
			if !strings.Contains(options, want) {
				t.Errorf("隶属关系选项缺少 %q，得到 %q", want, options)
			}
		}
		return
	}
	t.Fatal("Word 原件缺少可定位的隶属关系行")
}

// TestDOCXKeepsCheckboxesInText 用途 验证旧式符号按原顺序关联选项，忽略修订删除的字形。
// 参数 t 为独立 Word 正文片段的测试上下文。
// 返回值 无。
func TestDOCXKeepsCheckboxesInText(t *testing.T) {
	const content = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>隶属关系 </w:t></w:r>
<w:r><w:sym w:font="Wingdings 2" w:char="F0A3"/><w:t>1中央 </w:t></w:r>
<w:del><w:r><w:sym w:font="Wingdings 2" w:char="F052"/></w:r></w:del>
<w:r><w:sym w:font="Wingdings 2" w:char="F052"/><w:t>4县（区、市、旗） </w:t></w:r>
<w:r><w:sym w:font="Symbol" w:char="F052"/><w:t>9其他</w:t></w:r>
</w:p></w:body></w:document>`
	structure := make(map[int]ParagraphStructure)
	result, err := readParagraphs([]byte(content), nil, func(token xml.Token, state *paragraphReader, _, _ int) {
		if node, ok := token.(xml.StartElement); ok && state.paragraph != 0 {
			recordParagraphStructure(structure, node, state)
		}
	})
	const want = "隶属关系 □1中央 ☑4县（区、市、旗） 9其他"
	if err != nil || len(result) != 1 || result[0] != want || len(structure[0].Symbols) != 3 {
		t.Fatalf("符号应随原选项保留且不误识别其他字体，得到 %+v，错误 %v", result, err)
	}
}
