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
	"strings"
	"syscall"
	"time"

	"grade-business/internal/localwork"
)

const maxDOCXConversionBytes = 20 << 20

var docConversionSlots = make(chan struct{}, 3)

// ErrDOCConverterUnavailable 表示本机缺少 LibreOffice Writer。
var ErrDOCConverterUnavailable = errors.New("LibreOffice Writer 不可用")

const docConversionProfile = `<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry">
 <item oor:path="/org.openoffice.Office.Common/Security/Scripting">
  <prop oor:name="DisableMacrosExecution" oor:op="fuse"><value>true</value></prop>
 </item>
 <item oor:path="/org.openoffice.Office.Writer/Content/Update">
  <prop oor:name="Link" oor:op="fuse"><value>0</value></prop>
 </item>
</oor:items>`

// ConvertDocToTempDocx 用途 将已保存的 DOC 原件复制并转换成临时 DOCX。
// 参数 ctx、srcDocPath 为任务上下文及只读 DOC 原件路径。
// 返回值 临时 DOCX 路径、须在使用结束后执行的清理函数，或转换错误。
func ConvertDocToTempDocx(ctx context.Context, srcDocPath string) (string, func(), error) {
	if !strings.EqualFold(filepath.Ext(srcDocPath), ".doc") {
		return "", nil, ErrInvalid
	}
	file, err := os.Open(srcDocPath)
	if err != nil {
		return "", nil, fmt.Errorf("打开 DOC 原件: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", nil, fmt.Errorf("读取 DOC 原件大小: %w", err)
	}
	return convertDOC(ctx, file, info.Size())
}

type convertedWordReader struct {
	io.ReaderAt
	original     io.ReaderAt
	originalSize int64
}

// OriginalWordSource 用途 为已转换文档的审批核验取回用户上传的原始字节。
// 参数 source、size 为解析使用的 Word 材料和大小。
// 返回值 原件内容、原件大小以及本次是否生成了转换副本。
func OriginalWordSource(source io.ReaderAt, size int64) (io.ReaderAt, int64, bool) {
	if doc, ok := source.(*convertedWordReader); ok {
		return doc.original, doc.originalSize, true
	}
	return source, size, false
}

// ConvertedDOCXView 用途 用已转换的 Word 副本读取内容，同时保留核验时的原始字节。
// 参数 converted、original、size 为转换产物、原始 DOC 输入及原文大小。
// 返回值 在现有原件来源协议下可读取的 DOCX 视图。
func ConvertedDOCXView(converted, original io.ReaderAt, size int64) io.ReaderAt {
	return &convertedWordReader{converted, original, size}
}

// OpenWordDOCX 用途 为独立 Word 或归档成员提供统一的 DOCX 内容流。
// 参数 ctx、name、source、size 为任务、原件名、原件字节流及大小。
// 返回值 DOCX 内容流和大小、结束时需执行的清理函数，或转换错误。
func OpenWordDOCX(ctx context.Context, name string, source io.ReaderAt, size int64,
) (io.ReaderAt, int64, func(), error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".docx":
		return source, size, func() {}, nil
	case ".doc":
	default:
		return nil, 0, nil, ErrInvalid
	}
	output, cleanup, err := convertDOC(ctx, source, size)
	if err != nil {
		return nil, 0, nil, err
	}
	file, err := os.Open(output)
	if err != nil {
		cleanup()
		return nil, 0, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		cleanup()
		return nil, 0, nil, err
	}
	return ConvertedDOCXView(file, source, size), info.Size(), func() {
		file.Close()
		cleanup()
	}, nil
}

// convertDOC 用途 分配全局转换名额并管理转换目录的生命周期。
// 参数 ctx、source、size 为任务及有界 DOC 原件内容。
// 返回值 转换副本路径、清理回调或转换错误。
func convertDOC(ctx context.Context, source io.ReaderAt, size int64) (string, func(), error) {
	if err := ValidateDOCContainer(source, size); err != nil {
		return "", nil, err
	}
	binary, err := exec.LookPath("soffice")
	if err != nil {
		return "", nil, ErrDOCConverterUnavailable
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case docConversionSlots <- struct{}{}:
		defer func() { <-docConversionSlots }()
	case <-bounded.Done():
		return "", nil, bounded.Err()
	}
	dir, err := os.MkdirTemp("", "filing-doc-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	output := filepath.Join(dir, "material.docx")
	if err := runDOCConversion(bounded, binary, dir, source, size); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := normalizeConvertedDOCX(output); err != nil {
		cleanup()
		return "", nil, err
	}
	return output, cleanup, nil
}

// runDOCConversion 用途 在隔离配置下转换复制出的原件，禁用宏和自动链接更新。
// 参数 ctx、binary、dir、source、size 为有限期任务、程序位置、临时目录及原件内容。
// 返回值 复制、配置、取消或进程执行错误。
func runDOCConversion(ctx context.Context, binary, dir string, source io.ReaderAt, size int64) error {
	input := filepath.Join(dir, "material.doc")
	if err := copyDOC(input, source, size); err != nil {
		return err
	}
	profile := filepath.Join(dir, "profile")
	user := filepath.Join(profile, "user")
	if err := os.MkdirAll(user, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(user, "registrymodifications.xcu"), []byte(docConversionProfile), 0600); err != nil {
		return err
	}
	profileURL := url.URL{Scheme: "file", Path: filepath.ToSlash(profile)}
	command := localwork.CommandContext(ctx, binary, "-env:UserInstallation="+profileURL.String(),
		"--headless", "--norestore", "--infilter=MS Word 97", "--convert-to", "docx:Office Open XML Text",
		"--outdir", dir, input)
	command.Dir = dir
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	command.WaitDelay = time.Second
	// 限制为静态图文转换，仅传入运行所需环境，避免继承服务凭据。
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir,
		"GST_PLUGIN_SYSTEM_PATH_1_0=", "GST_PLUGIN_PATH_1_0="}
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("LibreOffice 转换 DOC: %w", err)
	}
	return nil
}

// copyDOC 用途 把有界原件复制为仅本用户可写的临时文件。
// 参数 path、source、size 为临时文件、原件内容流和预期字节数。
// 返回值 写入、关闭或原件读取不足的错误。
func copyDOC(path string, source io.ReaderAt, size int64) error {
	output, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(output, io.NewSectionReader(source, 0, size))
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return err
	}
	if written != size {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// normalizeConvertedDOCX 用途 校验转换产物并规范 LibreOffice 输出的勾选字形。
// 参数 output 为临时 DOCX 文件路径。
// 返回值 大小、格式、读取或原地更新临时副本的错误。
func normalizeConvertedDOCX(output string) error {
	file, err := os.Open(output)
	if err != nil {
		return fmt.Errorf("LibreOffice 未生成可用 DOCX: %w", err)
	}
	info, err := file.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > maxDOCXConversionBytes {
		file.Close()
		return ErrInvalid
	}
	converted, _, rewriteErr := rewriteDOCX(file, info.Size(), func(part []byte) (string, []byte, error) {
		normalized, err := normalizeLegacyCheckboxRuns(part)
		return "", normalized, err
	})
	if err := errors.Join(rewriteErr, file.Close()); err != nil {
		return err
	}
	if len(converted) > maxDOCXConversionBytes {
		return ErrInvalid
	}
	return os.WriteFile(output, converted, 0600)
}
