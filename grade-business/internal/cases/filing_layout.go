package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/httpx"
	"grade-business/internal/wordtext"
)

type filingLayoutDocument struct {
	io.ReaderAt
	size int64
	name string
}

// writeFilingLayout 用途 按受控附件范围向浏览器提供 Word 预览。
// 参数 ctx、w 为请求上下文与响应，source、item 为已授权附件。
// packaged 和 member 指定归档成员，anchored 指示是否生成定位副本。
// 返回值 无，响应 DOCX 字节或可展示的业务错误。
func writeFilingLayout(ctx context.Context, w http.ResponseWriter, source io.ReaderAt, item Attachment,
	packaged bool, member string, anchored bool,
) {
	input, err := filingLayoutInput(source, item, packaged, member)
	if err != nil {
		respondError(w, err)
		return
	}
	legacy := strings.EqualFold(path.Ext(input.name), ".doc")
	normalized, size, cleanup, prefix, err := openFilingWord(ctx, input.name, input, input.size, anchored)
	if errors.Is(err, wordtext.ErrDOCConverterUnavailable) {
		httpx.Error(w, 503, "filing_layout_converter_unavailable", "当前服务未配置旧版 DOC 版式转换，请下载原件核对。")
		return
	}
	if err != nil {
		httpx.Error(w, 422, "filing_layout_unreadable", "无法读取 Word 版式，请下载原件核对。")
		return
	}
	defer cleanup()
	input.ReaderAt, input.size = normalized, size
	input.name = strings.TrimSuffix(input.name, path.Ext(input.name)) + ".docx"
	if validateFilingLayout(input) != nil {
		httpx.Error(w, 422, "filing_layout_unreadable", "无法读取 Word 版式，请下载原件核对。")
		return
	}
	if prefix != "" {
		w.Header().Set("X-Filing-Word-Anchor-Prefix", prefix)
	} else if anchored {
		preview, prefix, err := wordtext.AnchoredDOCX(input, input.size)
		if err == nil {
			input.ReaderAt, input.size = bytes.NewReader(preview), int64(len(preview))
			w.Header().Set("X-Filing-Word-Anchor-Prefix", prefix)
		}
	}
	if legacy {
		w.Header().Set("X-Filing-Word-Legacy", "1")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Length", strconv.FormatInt(input.size, 10))
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, io.NewSectionReader(input, 0, input.size))
}

// filingLayoutInput 用途 按完整归档路径选择受控的单份 Word 文件。
// 参数 source 与 item 是附件内容和元数据，packaged 与 member 指定是否从归档选择。
// 返回值 格式和大小受限的 Word 输入或业务错误。
func filingLayoutInput(source io.ReaderAt, item Attachment, packaged bool, member string) (filingLayoutDocument, error) {
	if !packaged {
		return filingLayoutDocument{source, item.Size, item.FileName}, nil
	}
	return filingArchivePreviewInput(source, item, member, ".docx", ".doc")
}

// filingArchivePreviewInput 用途 按精确归档路径提取大小受控的可预览附件。
// 参数 source、item、member、extensions 为授权附件、外层元数据、成员路径及受支持扩展名。
// 返回值 归档成员的原始字节和大小，或归档校验错误。
func filingArchivePreviewInput(source io.ReaderAt, item Attachment, member string,
	extensions ...string,
) (filingLayoutDocument, error) {
	if member == "" {
		return filingLayoutDocument{}, ErrInvalid
	}
	archive, err := zip.NewReader(source, item.Size)
	if err != nil {
		return filingLayoutDocument{}, ErrFileType
	}
	members, err := filingPackageMembers(archive, maxPackageSize)
	if err != nil {
		return filingLayoutDocument{}, err
	}
	for _, entry := range members {
		if entry.Name != member || filingPackageMetadata(entry.Name) {
			continue
		}
		extension := strings.ToLower(path.Ext(entry.Name))
		if !slices.Contains(extensions, extension) {
			return filingLayoutDocument{}, ErrFileType
		}
		if entry.UncompressedSize64 > maxDocumentSize {
			return filingLayoutDocument{}, ErrFileSize
		}
		var content bytes.Buffer
		if err := readFilingPackageMember(entry, &content); err != nil {
			return filingLayoutDocument{}, err
		}
		return filingLayoutDocument{bytes.NewReader(content.Bytes()), int64(content.Len()), entry.Name}, nil
	}
	return filingLayoutDocument{}, ErrNotFound
}

// writeFilingPDFMember 用途 为有权限的监管预览请求返回备案包中已核验的 PDF 原件。
// 参数 w、r、source、item、member 为响应、请求、已授权附件及精确归档路径。
// 返回值 无，成功时可按字节范围读取原件，成员无效时返回业务错误。
func writeFilingPDFMember(w http.ResponseWriter, r *http.Request, source io.ReaderAt, item Attachment,
	member string,
) {
	input, err := filingArchivePreviewInput(source, item, member, ".pdf")
	if err != nil {
		respondError(w, err)
		return
	}
	if input.size < 9 {
		respondError(w, ErrFileType)
		return
	}
	raw, err := io.ReadAll(io.NewSectionReader(input, 0, input.size))
	if err != nil || !validFilingPackagePDF(raw) {
		respondError(w, ErrFileType)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, path.Base(input.name), item.UploadedAt, bytes.NewReader(raw))
}

// validateFilingLayout 用途 限制浏览器预览的原件体积并校验 DOCX 结构。
// 参数 input 为待送往浏览器的原件。
// 返回值 可以预览时为空，否则返回类型、大小或内容错误。
func validateFilingLayout(input filingLayoutDocument) error {
	if !strings.EqualFold(path.Ext(input.name), ".docx") {
		return ErrFileType
	}
	if input.size <= 0 || input.size > maxDocumentSize {
		return ErrFileSize
	}
	archive, err := zip.NewReader(input, input.size)
	if err != nil || len(archive.File) > 2000 {
		return ErrFileType
	}
	var remaining uint64 = 64 << 20
	for _, entry := range archive.File {
		if entry.UncompressedSize64 > remaining {
			return ErrFileSize
		}
		remaining -= entry.UncompressedSize64
	}
	_, err = wordtext.DOCX(input, input.size)
	return err
}
