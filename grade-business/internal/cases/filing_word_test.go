package cases

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFilingLayoutRequiresReviewScope 用途 验证版式预览没有审阅身份时直接拒绝。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingLayoutRequiresReviewScope(t *testing.T) {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/attachments/sample/text?layout=word", nil)
	endpoint{service: &Service{}}.filingMaterialText(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("版式预览应先检查审阅身份，实际状态 %d", response.Code)
	}
}

// TestFilingLayoutReturnsOriginalDOCX 用途 验证版式接口返回未经转换的 DOCX 原件字节。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingLayoutReturnsOriginalDOCX(t *testing.T) {
	content := buildFilingPackage(t, filingPackageFixtureMember{"word/document.xml",
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>合成原文</w:t></w:r></w:p></w:body></w:document>`})
	item := Attachment{FileName: "备案表.docx", Size: int64(len(content))}
	response := httptest.NewRecorder()
	writeFilingLayout(t.Context(), response, bytes.NewReader(content), item, false, "", false)
	if response.Code != http.StatusOK || !bytes.Equal(content, response.Body.Bytes()) ||
		response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("版式预览应原样返回有界 DOCX，实际状态 %d", response.Code)
	}
}

// TestFilingLayoutPreviewsLegacyWord 用途 验证独立 DOC 与 ZIP 内 DOC 使用同一版式能力。
// 参数 t 为测试上下文，FILING_WORD_TEST_DOC 指定可用于联验的真实 Word 97–2003 文档。
// 返回值 无。
func TestFilingLayoutPreviewsLegacyWord(t *testing.T) {
	fixture := os.Getenv("FILING_WORD_TEST_DOC")
	if fixture == "" {
		t.Skip("未提供旧版 Word 原件")
	}
	if _, err := exec.LookPath("soffice"); err != nil {
		t.Skip("未安装 LibreOffice Writer")
	}
	original, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	member := "表格/备案表.doc"
	packed := buildFilingPackage(t, filingPackageFixtureMember{member, string(original)})
	for _, sample := range []struct {
		name, member string
		data         []byte
	}{
		{"原件.DOC", "", original},
		{"归档.zip", member, packed},
	} {
		t.Run(sample.name, func(t *testing.T) {
			item := Attachment{FileName: sample.name, Size: int64(len(sample.data))}
			response := httptest.NewRecorder()
			writeFilingLayout(t.Context(), response, bytes.NewReader(sample.data), item, sample.member != "", sample.member, true)
			if response.Code != http.StatusOK {
				t.Fatalf("旧版 Word 原文版式未返回，状态 %d", response.Code)
			}
			_, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
			if err != nil || response.Header().Get("X-Filing-Word-Anchor-Prefix") == "" ||
				response.Header().Get("X-Filing-Word-Legacy") != "1" {
				t.Fatalf("应返回以 DOC 原文为定位依据的 DOCX，%v", err)
			}
		})
	}
}

// TestFilingLayoutRejectsInvalidLegacyWord 用途 验证无效 DOC 在启动转换前被拒绝。
// 参数 t 为测试上下文，测试不依赖安装的转换程序。
// 返回值 无。
func TestFilingLayoutRejectsInvalidLegacyWord(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	content := bytes.Repeat([]byte("invalid"), 100)
	item := Attachment{FileName: "无效.doc", Size: int64(len(content))}
	response := httptest.NewRecorder()
	writeFilingLayout(t.Context(), response, bytes.NewReader(content), item, false, "", true)
	if response.Code != http.StatusUnprocessableEntity ||
		response.Header().Get("X-Filing-Word-Legacy") != "" {
		t.Fatalf("无效附件应在调用转换程序前被拒绝，实际状态 %d", response.Code)
	}
}

// TestFilingLayoutAnchorsPreserveParagraphOrder 用途 验证临时副本保留跨表的真实段序。
// 参数 t 为两处相同文字和一个空段的合成 Word 测试上下文。
// 返回值 无。
func TestFilingLayoutAnchorsPreserveParagraphOrder(t *testing.T) {
	content := buildFilingPackage(t, filingPackageFixtureMember{"word/document.xml",
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p/><w:p><w:r><w:t>同名选项</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>同名选项</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
</w:body></w:document>`})
	item := Attachment{FileName: "备案表.docx", Size: int64(len(content))}
	response := httptest.NewRecorder()
	writeFilingLayout(t.Context(), response, bytes.NewReader(content), item, false, "", true)
	prefix := response.Header().Get("X-Filing-Word-Anchor-Prefix")
	archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
	if response.Code != http.StatusOK || err != nil || prefix == "" {
		t.Fatalf("未生成定位副本：HTTP %d，%v", response.Code, err)
	}
	part, err := archive.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer part.Close()
	body, err := io.ReadAll(part)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, prefix+`1"`) || strings.Count(text, prefix+`2"`) != 1 ||
		strings.Count(text, prefix+`3"`) != 1 || strings.Count(text, "同名选项") != 2 {
		t.Fatalf("定位副本段落位置错误：%s", text)
	}
}

// TestFilingWordPreviewKeepsCitationPositions 核对分节和空段落不会改变依据段号。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingWordPreviewKeepsCitationPositions(t *testing.T) {
	var file bytes.Buffer
	writer := zip.NewWriter(&file)
	part, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p/><w:p><w:r><w:t>一、单位基本情况</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>系统名称：平台</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p/><w:p><w:r><w:t>系统名称：平台</w:t></w:r></w:p></w:body></w:document>`))
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	preview, err := parseFilingWord(t.Context(), bytes.NewReader(file.Bytes()), int64(file.Len()), "备案表.docx", filingPackageForm)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(preview.Sections)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"titleParagraph":2`, `"paragraphNumbers":[3,5]`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("缺少原件段号 %s，得到 %s", want, got)
		}
	}
}

// TestFilingWordPreviewSelectsExactMember 验证 ZIP 内同名附件只能按完整路径选择。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingWordPreviewSelectsExactMember(t *testing.T) {
	const wrapper = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:body><w:p><w:r><w:t>内容</w:t></w:r></w:p></w:body></w:document>`
	word := func(content string) string {
		return string(buildFilingPackage(t, filingPackageFixtureMember{
			"word/document.xml", strings.Replace(wrapper, "内容", content, 1),
		}))
	}
	archive := buildFilingPackage(t,
		filingPackageFixtureMember{"甲/意见.docx", word("甲案出处")},
		filingPackageFixtureMember{"乙/意见.docx", word("乙案出处")},
	)
	item := Attachment{FileName: "备案材料.zip", Size: int64(len(archive))}
	preview, err := filingTextDocuments(t.Context(), bytes.NewReader(archive), item, true, "乙/意见.docx")
	if err != nil || len(preview) != 1 || preview[0].Member != "乙/意见.docx" {
		t.Fatalf("未选中归档成员: %+v, %v", preview, err)
	}
	if got := preview[0].Sections[0].Paragraphs[0]; got != "乙案出处" {
		t.Fatalf("选中了同名的错误附件: %q", got)
	}
	_, err = filingTextDocuments(t.Context(), bytes.NewReader(archive), item, true, "意见.docx")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("仅提供文件名时应返回不存在: %v", err)
	}
	layout, err := filingLayoutInput(bytes.NewReader(archive), item, true, "乙/意见.docx")
	if err != nil || layout.name != "乙/意见.docx" {
		t.Fatalf("版式预览应选择完整路径的成员，实际 %q: %v", layout.name, err)
	}
	_, err = filingLayoutInput(bytes.NewReader(archive), item, true, "意见.docx")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("版式预览不应按文件名模糊匹配: %v", err)
	}
}

// TestLegacyWordAcceptedOnlyForFilingMaterials 验证旧版 Word 仅能用于备案的两类材料。
// 参数 t 为测试上下文。
// 返回值 无。
func TestLegacyWordAcceptedOnlyForFilingMaterials(t *testing.T) {
	templatePath := os.Getenv("FILING_WORD_TEST_DOC")
	if templatePath == "" {
		t.Skip("未提供用于联验的旧版 Word 备案表")
	}
	data, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	h := endpoint{kind: filing, service: &Service{attachmentDir: t.TempDir()}}
	material := attachmentRow{Attachment: Attachment{Kind: "filing_form", FileName: filepath.Base(templatePath)}}
	if _, err := h.stageCaseMaterial(material, bytes.NewReader(data), false); err != nil {
		t.Fatalf("2025 版备案表上传失败: %v", err)
	}
	h.kind = report
	material.Kind = "report_file"
	if _, err := h.stageCaseMaterial(material, bytes.NewReader(data), false); err == nil {
		t.Fatal("测评报告入口不应开放给旧版 Word")
	}
}

// TestFilingWordPreviewReads2025Templates 验证两份原始 Word 模板内的章节和表格标签。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingWordPreviewReads2025Templates(t *testing.T) {
	templatePath := os.Getenv("FILING_WORD_TEST_DOC")
	if templatePath == "" {
		t.Skip("未提供用于联验的 2025 版 Word 模板目录")
	}
	files := []struct {
		path, category string
		words          []string
	}{
		{templatePath, filingPackageForm, []string{"单位基本情况", "单位统一社会信用代码", "定级对象安全保护等级"}},
		{filepath.Join(filepath.Dir(templatePath), "附件1 网络安全等级保护定级报告模版（2025版）.docx"),
			filingPackageReport, []string{"定级对象描述", "业务信息安全保护等级", "定级对象名称"}},
	}
	for _, fixture := range files {
		data, err := os.ReadFile(fixture.path)
		if err != nil {
			t.Fatal(err)
		}
		result, err := parseFilingWord(t.Context(), bytes.NewReader(data), int64(len(data)), filepath.Base(fixture.path), fixture.category)
		if err != nil || result.Truncated {
			t.Fatalf("%s preview: %v", fixture.category, err)
		}
		var text strings.Builder
		for _, section := range result.Sections {
			text.WriteString(section.Title)
			for _, paragraph := range section.Paragraphs {
				text.WriteString(paragraph)
			}
		}
		for _, word := range fixture.words {
			if !strings.Contains(text.String(), word) {
				t.Errorf("%s 未读取到 %s", fixture.category, word)
			}
		}
	}
}

// TestFilingPackageRecognizesVersionedTemplates 验证上载原始模板名称时可区分备案表和定级报告。
// 参数 t 为测试上下文。
// 返回值 无。
func TestFilingPackageRecognizesVersionedTemplates(t *testing.T) {
	for name, want := range map[string]string{
		"附件1 网络安全等级保护定级报告模版（2025版）.docx": filingPackageReport,
		"附件2 网络安全等级保护备案表（2025版）.doc":     filingPackageForm,
		"附件1 网络安全等级保护定级报告草稿（2025版）.docx": "",
	} {
		if got := filingPackageCategory(name); got != want {
			t.Errorf("%s classified as %q, want %q", name, got, want)
		}
	}
}
