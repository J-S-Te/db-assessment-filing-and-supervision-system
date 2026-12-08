package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"grade-business/internal/access"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/httpx"
	"grade-business/internal/wordtext"
)

const maxFilingPreviewChars = 40000

var filingSectionHeading = regexp.MustCompile(`^(表[一二三四五六七八九十]+[ 　（(]|[一二三四五六七八九十]+、)`)
var errLegacyFilingWord = fmt.Errorf("%w: unreadable Word 97–2003 document", ErrFileType)

type filingTextSection struct {
	Title            string   `json:"title"`
	TitleParagraph   int      `json:"titleParagraph,omitempty"`
	Paragraphs       []string `json:"paragraphs"`
	ParagraphNumbers []int    `json:"paragraphNumbers"`
}

type filingTextDocument struct {
	FileName  string              `json:"fileName"`
	Member    string              `json:"member,omitempty"`
	Category  string              `json:"category"`
	Sections  []filingTextSection `json:"sections"`
	Truncated bool                `json:"truncated,omitempty"`
	Message   string              `json:"message,omitempty"`
}

// isFilingWordKind 用途为识别支持独立上传旧版 Word 的备案材料类别。
// 参数 kind 为当前材料类别。
// 返回值 备案表、定级报告或直传备案文档返回真。
func isFilingWordKind(kind string) bool {
	return kind == "filing_form" || kind == "classification_report" || kind == filingpolicy.DirectDocumentKind
}

// validateLegacyFilingWord 用途 校验 DOC 容器及加密标记，保持文件原样入库。
// 参数 file 为已经限量暂存的附件，_ 为调用方已检查的扩展名，size 为实际文件大小。
// 返回值 可识别的未加密 Word 容器为空，否则返回附件格式错误。
func validateLegacyFilingWord(file *os.File, _ string, size int64) error {
	if err := wordtext.ValidateDOCContainer(file, size); err != nil {
		return errLegacyFilingWord
	}
	return nil
}

// filingMaterialText 读取监管端当前备案的 Word 材料预览。
// 参数 w 和 r 为响应和包含备案及附件标识的请求。
// 返回值 无。
func (h endpoint) filingMaterialText(w http.ResponseWriter, r *http.Request) {
	h.filingMaterialTextFromScope(w, r, "")
}

// filingMaterialTextFromScope 用途 沿用附件权限，返回文字定位数据或用于版式预览的 Word 原件。
// 参数 w 和 r 为响应及请求，institution 为调用方选定的测评机构范围。
// 返回值 无，成功返回文字分节或 DOCX，失败返回可展示的静态错误。
func (h endpoint) filingMaterialTextFromScope(w http.ResponseWriter, r *http.Request, institution string) {
	layout := r.URL.Query().Get("layout")
	wordLayout, pdfLayout := layout == "word", layout == "pdf"
	review := wordLayout || pdfLayout || r.URL.Query().Get("review") == "1"
	var member string
	if review {
		actor, ok := access.Current(r.Context())
		if !ok || actor.Role != access.Regulator && actor.Role != access.SystemAdmin {
			httpx.Error(w, http.StatusForbidden, "permission_denied", "当前账号无权审阅备案材料。")
			return
		}
		member = r.URL.Query().Get("member")
	}
	item, err := h.service.readAttachment(r.Context(), filing, r.PathValue("id"), r.PathValue("attachmentId"), institution)
	if err != nil {
		respondError(w, err)
		return
	}
	extension := strings.ToLower(path.Ext(item.FileName))
	isPackage := item.Kind == "filing_package" && extension == ".zip"
	if pdfLayout && (!isPackage || member == "") {
		respondError(w, ErrInvalid)
		return
	}
	isWord := extension == ".doc" || extension == ".docx"
	if !isPackage && (member != "" || !isWord || !review && !isFilingWordKind(item.Kind)) {
		httpx.Error(w, 415, "unsupported_filing_word", "请选择 DOC、DOCX 格式的备案表、定级报告或备案文档，也可选择备案材料包。")
		return
	}
	file, err := openAttachment(h.service.attachmentDir, item.fileKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = ErrNotFound
		}
		respondError(w, err)
		return
	}
	defer file.Close()
	if pdfLayout {
		writeFilingPDFMember(w, r, file, item.Attachment, member)
		return
	}
	ctx := h.service.filingWordContext(r.Context())
	if wordLayout {
		writeFilingLayout(ctx, w, file, item.Attachment, isPackage, member, r.URL.Query().Get("anchors") == "1")
		return
	}
	documents, err := filingTextDocuments(ctx, file, item.Attachment, isPackage, member)
	if errors.Is(err, ErrNotFound) {
		respondError(w, err)
		return
	}
	if err != nil {
		httpx.Error(w, 422, "filing_word_unreadable", "无法读取材料文字，请核对原件格式、加密状态或文件完整性。")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, 200, itemResponse[filingTextDocument]{Items: documents})
}

// filingTextDocuments 用途为解析独立备案 Word 原件或归档中的正式材料。
// 参数 ctx、source、item、isPackage、member 为请求、受控附件、元数据、ZIP 及指定成员。
// 返回值 与实际材料一一对应的解析结果，或文件解析错误。
func filingTextDocuments(ctx context.Context, source io.ReaderAt, item Attachment, isPackage bool, member string) ([]filingTextDocument, error) {
	if !isPackage {
		category := "其他材料"
		switch item.Kind {
		case "filing_form":
			category = filingPackageForm
		case "classification_report":
			category = filingPackageReport
		case filingpolicy.DirectDocumentKind:
			category = filingpolicy.DirectDocumentLabel
		}
		file, err := parseFilingWord(ctx, source, item.Size, item.FileName, category)
		if err != nil {
			return nil, err
		}
		return []filingTextDocument{file}, nil
	}
	archive, err := zip.NewReader(source, item.Size)
	if err != nil {
		return nil, err
	}
	members, err := filingPackageMembers(archive, maxPackageSize)
	if err != nil {
		return nil, err
	}
	if member != "" {
		return filingTextMember(ctx, members, member)
	}
	files, err := requiredFilingPackageFiles(members)
	if err != nil {
		return nil, err
	}
	result := make([]filingTextDocument, 0, 2)
	for _, category := range []string{filingPackageForm, filingPackageReport} {
		result = append(result, previewFilingMember(ctx, files[category], category))
	}
	return result, nil
}

// filingTextMember 从受控归档成员中按完整路径选择预览目标。
// 参数 ctx、members、name 为预览请求、已校验成员及审核依据中的完整路径。
// 返回值 单份文档的文字预览，或成员不存在错误。
func filingTextMember(ctx context.Context, members []*zip.File, name string) ([]filingTextDocument, error) {
	for _, entry := range members {
		if entry.Name != name || filingPackageMetadata(entry.Name) {
			continue
		}
		category := filingPackageCategory(entry.Name)
		if category == "" {
			category = "其他材料"
		}
		return []filingTextDocument{previewFilingMember(ctx, entry, category)}, nil
	}
	return nil, ErrNotFound
}

// previewFilingMember 解析备案包内单份材料并保留原始成员路径。
// 参数 ctx、member、category 为预览请求、已定位成员和展示类别。
// 返回值 该成员的正文或简短提示。
func previewFilingMember(ctx context.Context, member *zip.File, category string) filingTextDocument {
	name := path.Base(member.Name)
	result := filingTextDocument{FileName: name, Member: member.Name, Category: category, Sections: []filingTextSection{}}
	extension := strings.ToLower(path.Ext(name))
	if extension != ".doc" && extension != ".docx" {
		result.Message = "当前材料不支持 Word 文字预览，请下载原件核对。"
		return result
	}
	if member.UncompressedSize64 <= maxDocumentSize {
		var content bytes.Buffer
		if err := readFilingPackageMember(member, &content); err == nil {
			parsed, err := parseFilingWord(ctx, bytes.NewReader(content.Bytes()), int64(content.Len()), name, category)
			if err == nil {
				parsed.Member = member.Name
				return parsed
			}
		}
	}
	result.Message = "无法读取该材料文字，请下载核对原件。"
	return result
}

// parseFilingWord 根据格式读取文字，并按模板可识别的章节和表名组织预览。
// 参数 ctx、source、size、name、category 为读取任务、原件内容、大小与展示身份。
// 返回值 保留顺序的正文和表格文字，或文档无法解析错误。
func parseFilingWord(ctx context.Context, source io.ReaderAt, size int64, name, category string,
) (filingTextDocument, error) {
	normalized, length, cleanup, _, err := openFilingWord(ctx, name, source, size, false)
	if err != nil {
		return filingTextDocument{}, err
	}
	defer cleanup()
	paragraphs, err := wordtext.DOCX(normalized, length)
	if err != nil {
		return filingTextDocument{}, err
	}
	result := filingTextDocument{FileName: name, Category: category}
	section := filingTextSection{Title: "正文", Paragraphs: []string{}, ParagraphNumbers: []int{}}
	left := maxFilingPreviewChars
	for index, text := range paragraphs {
		if text == "" {
			continue
		}
		count := utf8.RuneCountInString(text)
		if count > left {
			if left > 0 {
				section.Paragraphs = append(section.Paragraphs, string([]rune(text)[:left]))
				section.ParagraphNumbers = append(section.ParagraphNumbers, index+1)
			}
			result.Truncated = true
			break
		}
		left -= count
		if filingSectionHeading.MatchString(text) {
			if len(section.Paragraphs) > 0 || section.Title != "正文" {
				result.Sections = append(result.Sections, section)
			}
			section = filingTextSection{Title: text, TitleParagraph: index + 1,
				Paragraphs: []string{}, ParagraphNumbers: []int{}}
		} else {
			section.Paragraphs = append(section.Paragraphs, text)
			section.ParagraphNumbers = append(section.ParagraphNumbers, index+1)
		}
	}
	if len(section.Paragraphs) > 0 || section.Title != "正文" {
		result.Sections = append(result.Sections, section)
	}
	if len(result.Sections) == 0 {
		return filingTextDocument{}, wordtext.ErrInvalid
	}
	return result, nil
}
