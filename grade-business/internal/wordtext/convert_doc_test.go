package wordtext

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestDocConversionUsesTemporaryWordCopy 用途 核对 DOC 转换只读原件、走 DOCX 表格解析并清理副本。
// 参数 t 为隔离的转换程序替身及原件夹具上下文。
// 返回值 无。
func TestDocConversionUsesTemporaryWordCopy(t *testing.T) {
	dir, source := wordConversionFixture(t, false)
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	converted, cleanup, err := ConvertDocToTempDocx(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	scratch := filepath.Dir(converted)
	if filepath.Dir(scratch) != dir || scratch == filepath.Dir(source) {
		t.Fatalf("应使用独立临时目录，转换文件位于 %q", scratch)
	}
	reader, err := os.Open(converted)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := reader.Stat()
	if err != nil {
		reader.Close()
		t.Fatal(err)
	}
	text, tables, err := DOCXWithTables(reader, stat.Size())
	_ = reader.Close()
	if err != nil || len(tables) != 1 || len(text) != 2 || text[1] != "首条实填" {
		t.Fatalf("应由现有 DOCX 正文及表格读取器处理：文本=%v，表格=%v，错误=%v", text, tables, err)
	}
	cleanup()
	if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("临时目录没有被清理：%v", err)
	}
	data, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(data, original) {
		t.Fatalf("上传原件被修改：%v", err)
	}
}

// TestDocConversionSharesThreeProcessSlots 用途 用并发替身验证所有转换共用三个槽位。
// 参数 t 为使用同一转换程序的测试上下文。
// 返回值 无。
func TestDocConversionSharesThreeProcessSlots(t *testing.T) {
	_, source := wordConversionFixture(t, true)
	var workers sync.WaitGroup
	for range 6 {
		workers.Go(func() {
			_, cleanup, err := ConvertDocToTempDocx(t.Context(), source)
			if err != nil {
				t.Errorf("并发转换错误：%v", err)
				return
			}
			cleanup()
		})
	}
	workers.Wait()
}

// TestDocConversionMissingWriter 用途 验证没有 soffice 时产生可识别的降级错误。
// 参数 t 为无转换程序的测试环境。
// 返回值 无。
func TestDocConversionMissingWriter(t *testing.T) {
	_, source := wordConversionFixture(t, false)
	t.Setenv("PATH", t.TempDir())
	path, cleanup, err := ConvertDocToTempDocx(t.Context(), source)
	if !errors.Is(err, ErrDOCConverterUnavailable) || path != "" || cleanup != nil {
		t.Fatalf("缺少 Writer 时不应产生可预览副本：%q、%v", path, err)
	}
}

// TestDocConversionCancellationCleansTemporaryCopy 用途 验证正在转换的任务取消后立即释放资源。
// 参数 t 为受控的慢转换程序及临时目录。
// 返回值 无。
func TestDocConversionCancellationCleansTemporaryCopy(t *testing.T) {
	dir, source := wordConversionFixture(t, false)
	if err := os.WriteFile(filepath.Join(dir, "soffice"), []byte("#!/bin/sh\n/bin/sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	path, cleanup, err := ConvertDocToTempDocx(ctx, source)
	if !errors.Is(err, context.DeadlineExceeded) || path != "" || cleanup != nil {
		t.Fatalf("转换应响应期限并清理，path=%q，err=%v", path, err)
	}
	entries, err := filepath.Glob(filepath.Join(dir, "filing-doc-*"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("取消后不得遗留转换目录：%v，err=%v", entries, err)
	}
}

// wordConversionFixture 用途 创建受控的测试 soffice 和具有结构化表格的 DOCX 产物。
// 参数 t 为独立测试上下文，checkSlots 表示替身是否拒绝第三个同时运行的进程。
// 返回值 临时目录及只读原始 DOC 位置。
func wordConversionFixture(t *testing.T, checkSlots bool) (string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("TMPDIR", dir)
	docBytes, err := os.ReadFile("../../cmd/manager/testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "原件.DOC")
	if err := os.WriteFile(source, docBytes, 0600); err != nil {
		t.Fatal(err)
	}
	var converted bytes.Buffer
	archive := zip.NewWriter(&converted)
	node, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprint(node, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>合成备案表</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>首条实填</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`)
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(dir, "fixture.docx")
	if err := os.WriteFile(fixture, converted.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nset -eu\n"
	if checkSlots {
		script += fmt.Sprintf("slot=%q\n", filepath.Join(dir, "occupied"))
		script += `
if /bin/mkdir "${slot}1" 2>/dev/null; then
  held="${slot}1"
elif /bin/mkdir "${slot}2" 2>/dev/null; then
  held="${slot}2"
elif /bin/mkdir "${slot}3" 2>/dev/null; then
  held="${slot}3"
else
  exit 79
fi
trap '/bin/rmdir "$held" || true' EXIT
/bin/sleep 0.12
`
	}
	script += `
case "$1" in -env:UserInstallation=file://*/profile) ;; *) exit 80 ;; esac
test -f profile/user/registrymodifications.xcu
test -f material.doc
`
	script += fmt.Sprintf("/bin/cp %q material.docx\n", fixture)
	if err := os.WriteFile(filepath.Join(dir, "soffice"), []byte(strings.TrimLeft(script, "\n")), 0700); err != nil {
		t.Fatal(err)
	}
	return dir, source
}
