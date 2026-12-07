package cases

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestAuditDOCSharesConvertedTextAndEvidence 用途 核对预提取只转换一次并让正文和取证共用同一 DOCX。
// 参数 t 为原件及 LibreOffice 替身的测试上下文。
// 返回值 无。
func TestAuditDOCSharesConvertedTextAndEvidence(t *testing.T) {
	original, err := os.ReadFile("../../cmd/manager/testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Setenv("PATH", root)
	converted := buildFilingPackage(t, filingPackageFixtureMember{"word/document.xml",
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:tbl><w:tr><w:tc><w:p><w:r><w:t>已转换字段</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`})
	output := filepath.Join(root, "output.docx")
	if err := os.WriteFile(output, converted, 0600); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(root, "counter")
	script := fmt.Sprintf("#!/bin/sh\nprintf '1\\n' >> %q\n/bin/cp %q material.docx\n", counter, output)
	if err := os.WriteFile(filepath.Join(root, "soffice"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var textSource io.ReaderAt
	seenEvidence := false
	doc := filingaudit.Document{Kind: "filing_form", AttachmentID: "original", FileName: "备案材料.DOC"}
	docs := readAuditSource(t.Context(), doc, doc.FileName, bytes.NewReader(original), int64(len(original)), 1,
		"文档未读取",
		func(ctx context.Context, d filingaudit.Document, name string, source io.ReaderAt, size int64) (filingaudit.Document, error) {
			textSource = source
			d.Lines, err = filingaudit.Parse(ctx, name, source, size, nil)
			return d, err
		}, func(_ context.Context, _ []filingaudit.Document, name string, source io.ReaderAt, _ int64) {
			seenEvidence = name == "备案材料.docx" && source == textSource
		})
	calls, err := os.ReadFile(counter)
	if err != nil || strings.Count(string(calls), "1") != 1 || !seenEvidence || len(docs) != 1 ||
		docs[0].FileName != doc.FileName || len(docs[0].Lines) != 1 || docs[0].Lines[0].Structure == nil {
		t.Fatalf("应仅转换一次并保留原件身份和单元格结构：%+v，err=%v", docs, err)
	}
}

// TestAuditDOCMissingConverterLeavesPendingMaterial 用途 验证无 Writer 时保留原件及明确待核原因。
// 参数 t 为没有安装转换程序的测试环境。
// 返回值 无。
func TestAuditDOCMissingConverterLeavesPendingMaterial(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	original, err := os.ReadFile("../../cmd/manager/testdata/legacy-topology.doc")
	if err != nil {
		t.Fatal(err)
	}
	doc := filingaudit.Document{Kind: "classification_report", AttachmentID: "original", FileName: "报告.doc"}
	docs := readAuditSource(t.Context(), doc, doc.FileName, bytes.NewReader(original), int64(len(original)), 1,
		"文档未读取", func(context.Context, filingaudit.Document, string, io.ReaderAt, int64) (filingaudit.Document, error) {
			t.Fatal("转换缺失时不应进入解析器")
			return filingaudit.Document{}, nil
		}, func(context.Context, []filingaudit.Document, string, io.ReaderAt, int64) {
			t.Fatal("转换缺失时不应读取图像")
		})
	if len(docs) != 1 || docs[0].AttachmentID != "original" ||
		!strings.Contains(docs[0].UnreadableReason, "LibreOffice Writer") || len(docs[0].Lines) != 0 {
		t.Fatalf("应保留原件身份并标为待人工核对：%+v", docs)
	}
}
