package cases

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// TestAuditRefactorArchivedPDFPreview 用途 复验归档 PDF 的精确路径识别与 PDF.js 所需字节范围读取。
// 参数 t 为测试上下文和本地受信 PDF 夹具。
// 返回值 无。
func TestAuditRefactorArchivedPDFPreview(t *testing.T) {
	pdf, err := os.ReadFile("../reportextract/testdata/text.pdf")
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("甲/报告.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(pdf); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/preview", nil)
	r.Header.Set("Range", "bytes=0-7")
	item := Attachment{Kind: "filing_package", FileName: "备案包.zip", Size: int64(archive.Len())}
	w := httptest.NewRecorder()
	writeFilingPDFMember(w, r, bytes.NewReader(archive.Bytes()), item, "甲/报告.pdf")
	if w.Code != http.StatusPartialContent || w.Header().Get("Content-Type") != "application/pdf" ||
		!bytes.Equal(w.Body.Bytes(), pdf[:8]) {
		t.Fatalf("没有返回该物理 PDF 的所请求字节范围，状态 %d", w.Code)
	}
	w = httptest.NewRecorder()
	writeFilingPDFMember(w, r, bytes.NewReader(archive.Bytes()), item, "报告.pdf")
	if w.Code != http.StatusNotFound {
		t.Fatalf("不应接受脱离归档目录的同名成员，状态 %d", w.Code)
	}
}
