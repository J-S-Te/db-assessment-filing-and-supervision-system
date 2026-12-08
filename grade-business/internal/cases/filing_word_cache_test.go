package cases

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"grade-business/internal/wordtext"
)

// TestFilingWordCacheSharesPersistedConversion 用途 验证冷缓存的并发预览只转换一次，并复用重启前的书签副本。
// 参数 t 为私有附件、转换器替身及模拟进程重启的测试上下文。
// 返回值 无。
func TestFilingWordCacheSharesPersistedConversion(t *testing.T) {
	original, counter := filingWordCacheFixture(t)
	volume := t.TempDir()
	service := &Service{attachmentDir: volume}
	if err := service.EnableFilingWordCache(); err != nil {
		t.Fatal(err)
	}
	item := Attachment{FileName: "旧版备案表.doc", Size: int64(len(original))}
	var group sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, 2)
	for index := range responses {
		responses[index] = httptest.NewRecorder()
		group.Go(func() {
			writeFilingLayout(service.filingWordContext(t.Context()), responses[index], bytes.NewReader(original),
				item, false, "", true)
		})
	}
	group.Wait()
	for _, response := range responses {
		if response.Code != http.StatusOK || response.Header().Get("X-Filing-Word-Anchor-Prefix") == "" {
			t.Fatalf("原件版式及书签未返回，状态 %d", response.Code)
		}
	}
	if !bytes.Equal(responses[0].Body.Bytes(), responses[1].Body.Bytes()) {
		t.Fatal("并发预览未复用同一版式")
	}

	restarted := &Service{attachmentDir: volume}
	if err := restarted.EnableFilingWordCache(); err != nil {
		t.Fatal(err)
	}
	ctx := restarted.filingWordContext(t.Context())
	source, size, cleanup, _, err := openFilingWord(ctx, item.FileName, bytes.NewReader(original), item.Size, false)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	paragraphs, err := wordtext.DOCX(source, size)
	if err != nil || len(paragraphs) != 1 || paragraphs[0] != "备案原文" {
		t.Fatalf("重启后应复用已规范化正文，实际 %v，错误 %v", paragraphs, err)
	}
	raw, length, ok := wordtext.OriginalWordSource(source, size)
	rawBytes, err := io.ReadAll(io.NewSectionReader(raw, 0, length))
	if err != nil || !ok || !bytes.Equal(rawBytes, original) {
		t.Fatal("审批核验必须仍使用用户上传的 DOC 原件")
	}
	calls, err := os.ReadFile(counter)
	if err != nil || strings.Count(string(calls), "1") != 1 {
		t.Fatalf("预览、预审和重启合计应只转换一次，实际 %q，错误 %v", calls, err)
	}
}

// TestFilingWordCacheWorkerPersistsCompletedUpload 用途 验证后台自动处理已经上传的旧 Word 并记录持久状态。
// 参数 t 为隔离 PostgreSQL 模式及临时附件目录的测试上下文。
// 返回值 无。
func TestFilingWordCacheWorkerPersistsCompletedUpload(t *testing.T) {
	service, _ := fixtureService(t)
	original, counter := filingWordCacheFixture(t)
	if err := service.EnableFilingWordCache(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	file, err := stageFileWithValidation(service.attachmentDir, "备案表.doc",
		bytes.NewReader(original), validateLegacyFilingWord)
	if err != nil {
		t.Fatal(err)
	}
	var filingID, attachmentID string
	if err := service.db.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES ('filing','转换测试','合成系统','合成单位','','2') RETURNING id::text`).Scan(&filingID); err != nil {
		t.Fatal(err)
	}
	if err := service.db.QueryRow(ctx, `INSERT INTO case_attachments
		(case_id,kind,file_name,file_key,size_bytes) VALUES ($1,'filing_form',$2,$3,$4) RETURNING id::text`,
		filingID, file.FileName, file.fileKey, file.Size).Scan(&attachmentID); err != nil {
		t.Fatal(err)
	}
	if err := service.processFilingWordConversion(ctx); err != nil {
		t.Fatal(err)
	}
	var cached bool
	if err := service.db.QueryRow(ctx, "SELECT filing_word_cached_at IS NOT NULL FROM case_attachments WHERE id=$1",
		attachmentID).Scan(&cached); err != nil || !cached {
		t.Fatalf("后台转换应保存任务成功状态，实际 %v，错误 %v", cached, err)
	}
	if err := service.processFilingWordConversion(ctx); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(counter)
	if err != nil || strings.Count(string(calls), "1") != 1 {
		t.Fatalf("后续后台轮询不得重复转换已完成原件，实际 %q，错误 %v", calls, err)
	}
}

// filingWordCacheFixture 用途 为旧版转换轮询和预览测试安装可计数的隔离替身。
// 参数 t 为测试上下文。
// 返回值 实际 DOC 容器和替身调用计数文件路径。
func filingWordCacheFixture(t *testing.T) ([]byte, string) {
	t.Helper()
	original, err := os.ReadFile("../../cmd/manager/testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	tool := t.TempDir()
	t.Setenv("PATH", tool)
	converted := buildFilingPackage(t, filingPackageFixtureMember{"word/document.xml",
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>备案原文</w:t></w:r></w:p></w:body></w:document>`})
	output, counter := filepath.Join(tool, "output.docx"), filepath.Join(tool, "counter")
	if err := os.WriteFile(output, converted, 0600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '1\\n' >> %q\n/bin/cp %q material.docx\n", counter, output)
	if err := os.WriteFile(filepath.Join(tool, "soffice"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return original, counter
}
