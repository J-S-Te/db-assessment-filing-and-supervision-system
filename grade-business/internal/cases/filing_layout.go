package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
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
	var paragraphs []string
	if legacy {
		input, paragraphs, err = prepareLegacyFilingLayout(ctx, input)
		if errors.Is(err, errFilingDOCUnavailable) {
			httpx.Error(w, 503, "filing_layout_converter_unavailable", "当前服务未配置旧版 DOC 版式转换，请查看文字定位或下载原件。")
			return
		}
	}
	if err != nil || validateFilingLayout(input) != nil {
		httpx.Error(w, 422, "filing_layout_unreadable", "无法读取 Word 版式，请查看文字定位或下载原件。")
		return
	}
	if legacy || anchored {
		var preview []byte
		var prefix string
		if legacy {
			if !anchored {
				paragraphs = nil
			}
			preview, prefix, err = wordtext.LegacyDOCXPreview(input, input.size, paragraphs)
		} else {
			preview, prefix, err = wordtext.AnchoredDOCX(input, input.size)
		}
		if legacy && err != nil {
			httpx.Error(w, 422, "filing_layout_unreadable", "无法读取转换后的 Word 版式，请查看文字定位或下载原件。")
			return
		}
		if err == nil {
			input.ReaderAt, input.size = bytes.NewReader(preview), int64(len(preview))
			if prefix != "" {
				w.Header().Set("X-Filing-Word-Anchor-Prefix", prefix)
			}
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
		if extension != ".docx" && extension != ".doc" {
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
