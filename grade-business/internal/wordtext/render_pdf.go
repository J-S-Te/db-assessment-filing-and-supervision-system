package wordtext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"grade-business/internal/localwork"
)

// RenderWordPDF 用途 将已收口到 DOCX 的 Word 副本在本机渲染为临时版式 PDF。
// 参数 ctx、source、size 为预提取期限、有效原件流和字节数。
// 返回值 可读的 PDF 文件、关闭和删除回调，或转换错误。
func RenderWordPDF(ctx context.Context, source io.ReaderAt, size int64) (*os.File, func(), error) {
	if size <= 0 || size > maxDOCXConversionBytes {
		return nil, nil, ErrInvalid
	}
	binary, err := exec.LookPath("soffice")
	if err != nil {
		return nil, nil, ErrDOCConverterUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case docConversionSlots <- struct{}{}:
		defer func() { <-docConversionSlots }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	dir, err := os.MkdirTemp("", "filing-word-pdf-")
	if err != nil {
		return nil, nil, err
	}
	file, err := renderWordCopy(ctx, binary, dir, source, size)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	return file, func() { file.Close(); _ = os.RemoveAll(dir) }, nil
}

// renderWordCopy 用途 以独立用户目录关闭宏及外链更新并生成一次 PDF。
// 参数 ctx、binary、dir、source、size 为任务、程序、临时根目录和 DOCX 内容。
// 返回值 临时 PDF 或失败原因，调用方负责清理目录。
func renderWordCopy(ctx context.Context, binary, dir string, source io.ReaderAt, size int64) (*os.File, error) {
	input := filepath.Join(dir, "material.docx")
	if err := copyDOC(input, source, size); err != nil {
		return nil, err
	}
	profile := filepath.Join(dir, "profile")
	user := filepath.Join(profile, "user")
	if err := os.MkdirAll(user, 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(user, "registrymodifications.xcu"), []byte(docConversionProfile), 0600); err != nil {
		return nil, err
	}
	profileURL := url.URL{Scheme: "file", Path: filepath.ToSlash(profile)}
	command := localwork.CommandContext(ctx, binary, "-env:UserInstallation="+profileURL.String(),
		"--headless", "--norestore", "--convert-to", "pdf:writer_pdf_Export", "--outdir", dir, input)
	command.Dir = dir
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	command.WaitDelay = time.Second
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir,
		"GST_PLUGIN_SYSTEM_PATH_1_0=", "GST_PLUGIN_PATH_1_0="}
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("生成 Word 版式 PDF: %w", err)
	}
	output := filepath.Join(dir, "material.pdf")
	info, err := os.Stat(output)
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 || info.Size() > 40<<20 {
		return nil, ErrInvalid
	}
	return os.Open(output)
}
