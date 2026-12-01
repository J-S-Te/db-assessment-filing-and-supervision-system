package cases

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"grade-business/internal/wordtext"
)

var errFilingDOCUnavailable = errors.New("LibreOffice Writer unavailable")
var filingDOCWorkers = make(chan struct{}, 2)

const filingDOCProfile = `<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry">
 <item oor:path="/org.openoffice.Office.Common/Security/Scripting">
  <prop oor:name="DisableMacrosExecution" oor:op="fuse"><value>true</value></prop>
 </item>
 <item oor:path="/org.openoffice.Office.Writer/Content/Update">
  <prop oor:name="Link" oor:op="fuse"><value>0</value></prop>
 </item>
</oor:items>`

// prepareLegacyFilingLayout 用途 校验旧版 Word 原件并生成独立的版式副本。
// 参数 ctx 为审阅请求上下文，input 为已授权的 DOC 材料。
// 返回值 供预览的 DOCX、原始 DOC 段落或转换错误。
func prepareLegacyFilingLayout(ctx context.Context, input filingLayoutDocument) (filingLayoutDocument, []string, error) {
	paragraphs, err := wordtext.DOC(input, input.size)
	if err != nil {
		return filingLayoutDocument{}, nil, err
	}
	content, err := convertFilingDOC(ctx, input)
	if err != nil {
		return filingLayoutDocument{}, nil, err
	}
	name := strings.TrimSuffix(input.name, path.Ext(input.name)) + ".docx"
	return filingLayoutDocument{bytes.NewReader(content), int64(len(content)), name}, paragraphs, nil
}

// convertFilingDOC 用途 在独立临时目录执行有并发和时间限制的本机转换。
// 参数 ctx 为审阅请求上下文，input 为已校验的 DOC 材料。
// 返回值 转换生成的有界 DOCX 字节或可分类的转换错误。
func convertFilingDOC(ctx context.Context, input filingLayoutDocument) ([]byte, error) {
	binary, err := exec.LookPath("soffice")
	if err != nil {
		return nil, errFilingDOCUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case filingDOCWorkers <- struct{}{}:
		defer func() { <-filingDOCWorkers }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	dir, err := os.MkdirTemp("", "filing-doc-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := runFilingDOCConversion(ctx, binary, dir, input); err != nil {
		return nil, err
	}
	file, err := os.Open(filepath.Join(dir, "material.docx"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxDocumentSize+1))
	if err == nil && (len(content) == 0 || len(content) > maxDocumentSize) {
		return nil, ErrFileSize
	}
	return content, err
}

// runFilingDOCConversion 用途 准备禁用宏和链接更新的配置，使用固定文件名生成 DOCX。
// 参数 ctx 为受限的转换上下文，binary 和 dir 为本机程序及临时目录，input 为原件。
// 返回值 转换命令的执行错误，输出写到临时目录。
func runFilingDOCConversion(ctx context.Context, binary, dir string, input filingLayoutDocument) error {
	source := filepath.Join(dir, "material.doc")
	file, err := os.OpenFile(source, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(file, io.NewSectionReader(input, 0, input.size))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if written != input.size {
		return io.ErrUnexpectedEOF
	}
	profile := filepath.Join(dir, "profile")
	user := filepath.Join(profile, "user")
	if err := os.MkdirAll(user, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(user, "registrymodifications.xcu"), []byte(filingDOCProfile), 0600); err != nil {
		return err
	}
	profileURL := url.URL{Scheme: "file", Path: filepath.ToSlash(profile)}
	command := exec.CommandContext(ctx, binary, "-env:UserInstallation="+profileURL.String(),
		"--headless", "--norestore", "--infilter=MS Word 97", "--convert-to", "docx:Office Open XML Text",
		"--outdir", dir, source)
	command.Dir = dir
	// 版式转换只需静态图文。禁用媒体插件，且不继承应用服务的凭据。
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir,
		"GST_PLUGIN_SYSTEM_PATH_1_0=", "GST_PLUGIN_PATH_1_0="}
	return command.Run()
}
