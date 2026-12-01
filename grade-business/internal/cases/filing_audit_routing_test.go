package cases

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

// TestDirectAuditRoutingUsesFormalTitles 验证合订文档的两种顺序及原件定位。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingUsesFormalTitles(t *testing.T) {
	form := []string{"备案表编号：测试编号", "网络安全等级保护备案表", "备案单位：示例单位", "表一 单位基本情况"}
	report := []string{"示例工单系统网络安全等级保护定级报告", "一、定级对象描述", "（一）责任主体"}
	for _, test := range []struct {
		name, filename string
		first, second  []string
		kinds          []string
	}{
		{"中性文件名及备案表在前", "申请材料.docx", form, report,
			[]string{"filing_form", "classification_report"}},
		{"误导文件名及定级报告在前", "备案表.docx", report, form,
			[]string{"classification_report", "filing_form"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			original := append(append([]string(nil), test.first...), test.second...)
			docs := readRoutingWord(t, filingpolicy.DirectDocumentKind, test.filename, original...)
			if len(docs) != 2 {
				t.Fatalf("一次解析应取得两份逻辑材料，得到 %+v", docs)
			}
			var assembled []string
			for i, doc := range docs {
				if doc.Kind != test.kinds[i] || doc.ScopeID != test.kinds[i] ||
					doc.AttachmentID != "attachment" || doc.FileName != test.filename {
					t.Fatalf("逻辑材料应保留类别和原件标识，得到 %+v", doc)
				}
				wantLines := len(test.first)
				if i == 1 {
					wantLines = len(test.second)
				}
				if len(doc.Lines) != wantLines || len(doc.LocalTopologyText) != 1 ||
					doc.LocalTopologyText[0].Location != doc.Lines[0].Location {
					t.Fatalf("正文和取证应位于各自范围，得到 %+v", doc)
				}
				for _, line := range doc.Lines {
					assembled = append(assembled, line.Text)
					if want := fmt.Sprintf("第 %d 段", len(assembled)); line.Location != want {
						t.Errorf("原件位置为 %q，预期 %q", line.Location, want)
					}
				}
			}
			if !reflect.DeepEqual(assembled, original) {
				t.Fatalf("两个范围应按顺序完整覆盖原件，得到 %v", assembled)
			}
		})
	}
}

// TestDirectAuditRoutingWithCombinedContents 验证总目录后的正式标题可由分行字段取值印证。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingWithCombinedContents(t *testing.T) {
	form := []string{"网络安全等级保护备案表", "备案单位：", "示例技术有限公司"}
	report := []string{"网络安全等级保护定级报告", "定级责任单位：", "示例技术有限公司"}
	spreadForm := []string{form[0], "备 案 单 位", form[2]}
	spreadReport := []string{report[0], "（一）责任主体", "示例单位负责运营"}
	for _, test := range []struct {
		name, firstKind, secondKind string
		first, second               []string
	}{
		{"备案表在前", "filing_form", "classification_report", form, report},
		{"定级报告在前", "classification_report", "filing_form", report, form},
		{"无冒号的备案表字段在前", "filing_form", "classification_report", spreadForm, report},
		{"无冒号的定级报告章节在前", "classification_report", "filing_form", spreadReport, form},
	} {
		t.Run(test.name, func(t *testing.T) {
			lines := []string{"目录", form[0] + "……2", report[0] + "……3"}
			lines = append(append(lines, test.first...), test.second...)
			docs := readRoutingWord(t, filingpolicy.DirectDocumentKind, "申报材料.docx", lines...)
			if len(docs) != 2 || docs[0].ScopeID != test.firstKind || docs[1].ScopeID != test.secondKind {
				t.Fatalf("总目录后的两个正文应各有范围，得到 %+v", docs)
			}
			if !slices.ContainsFunc(docs[0].Lines, func(line filingaudit.Line) bool {
				return line.Location == "第 4 段" && line.Text == test.first[0]
			}) || docs[1].Lines[0].Location != "第 7 段" || docs[1].Lines[0].Text != test.second[0] ||
				docs[1].LocalTopologyText[0].Location != "第 7 段" {
				t.Fatalf("应保留两份正文标题及取证的原始段号，得到 %+v", docs)
			}
		})
	}
}

// TestDirectAuditRoutingKeepsUncertainContentsBoundary 验证目录后缺少足够正文时隔离待核范围。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingKeepsUncertainContentsBoundary(t *testing.T) {
	docs := readRoutingWord(t, filingpolicy.DirectDocumentKind, "申报材料.docx",
		"目录", "定级报告……2", "网络安全等级保护备案表", "备 案 单 位", "12",
		"网络安全等级保护定级报告", "责任主体：示例技术有限公司")
	if len(docs) != 1 || docs[0].Kind != "classification_report" || len(docs[0].Lines) != 2 ||
		docs[0].Lines[0].Location != "第 6 段" || !strings.Contains(docs[0].UnreadableReason, "第 3 段") {
		t.Fatalf("目录后的待核范围应有原件定位，只有确认的报告内容可送审，得到 %+v", docs)
	}
}

// TestDirectAuditRoutingRejectsContentsWithoutBodyEvidence 验证目录没有实质正文时保留待核类别。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingRejectsContentsWithoutBodyEvidence(t *testing.T) {
	for _, test := range []struct {
		name, filename string
		lines          []string
	}{
		{"文件名明确但原件只有目录", "备案表.docx", []string{"目录", "备案表……1", "定级报告……2"}},
		{"无页码目录含普通短标题", "申报材料.docx",
			[]string{"目录", "定级报告", "一、定级对象描述", "项目背景", "备案表", "备案单位", "单位信息"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := readRoutingWord(t, filingpolicy.DirectDocumentKind, test.filename, test.lines...)
			if len(docs) != 1 || docs[0].Kind != filingpolicy.DirectDocumentKind ||
				docs[0].ScopeID != "" || !strings.Contains(docs[0].UnreadableReason, "目录") {
				t.Fatalf("只有目录时应保留直传类别与目录覆盖缺口，得到 %+v", docs)
			}
		})
	}
}

// TestDirectAuditRoutingExcludesExtraHeadingFromCombinedRanges 验证合订中额外标题的区间和缺口。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingExcludesExtraHeadingFromCombinedRanges(t *testing.T) {
	const form = "网络安全等级保护备案表"
	const report = "网络安全等级保护定级报告"
	const detached = "无归属说明，仍待人工核实。"
	for _, test := range []struct {
		name   string
		lines  []string
		starts [2]string
		gap    string
	}{
		{"前置", []string{form, detached, report, "一、定级对象描述", form, "备案单位：示例"},
			[2]string{"第 3 段", "第 5 段"}, "第 1 段"},
		{"中间", []string{report, "一、定级对象描述", form, detached, form, "备案单位：示例"},
			[2]string{"第 1 段", "第 5 段"}, "第 3 段"},
		{"后置", []string{report, "一、定级对象描述", form, "备案单位：示例", report, detached},
			[2]string{"第 1 段", "第 3 段"}, "第 5 段"},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := readRoutingWord(t, filingpolicy.DirectDocumentKind, "申报材料.docx", test.lines...)
			if len(docs) != 2 || docs[0].ScopeID != "classification_report" || docs[1].ScopeID != "filing_form" {
				t.Fatalf("应保留两个可确认的材料范围，得到 %+v", docs)
			}
			var gap bool
			for i, doc := range docs {
				gap = gap || strings.Contains(doc.UnreadableReason, test.gap)
				if len(doc.Lines) != 2 || doc.Lines[0].Location != test.starts[i] ||
					doc.LocalTopologyText[0].Location != test.starts[i] {
					t.Fatalf("应仅送审已确认正文并保留原定位，得到 %+v", doc)
				}
			}
			if !gap {
				t.Fatalf("应标记未确认标题所在原件位置 %s，得到 %+v", test.gap, docs)
			}
		})
	}
}

// TestAuditReadOrderReservesBudgetForKnownDocuments 验证主要登记件优先使用批次读取预算。
// 参数 t 为测试上下文。
// 返回值 无。
func TestAuditReadOrderReservesBudgetForKnownDocuments(t *testing.T) {
	direct := auditMaterialKind(filingpolicy.DirectDocumentKind, "定级报告.pdf")
	for _, known := range []string{"filing_form", "classification_report", filingpolicy.PackageKind} {
		if auditMaterialPriority(known) >= auditMaterialPriority(direct) {
			t.Errorf("登记类别 %s 应早于尚未分类的直传文档使用读取预算", known)
		}
	}
}

// TestDirectAuditRoutingKeepsMissingSourceKind 验证物理原件无法打开时保留直传登记类别。
// 参数 t 为使用空暂存目录的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingKeepsMissingSourceKind(t *testing.T) {
	service := Service{attachmentDir: t.TempDir()}
	item := attachmentRow{fileKey: strings.Repeat("a", 48), Attachment: Attachment{
		ID: "attachment", Kind: filingpolicy.DirectDocumentKind, FileName: "定级报告.pdf", Size: 10,
	}}
	budget := int64(maxAuditInputBytes)
	docs := service.readAuditAttachment(t.Context(), item, &budget, maxAuditDocuments, nil, nil)
	if len(docs) != 1 || docs[0].Kind != filingpolicy.DirectDocumentKind || docs[0].AttachmentID != "attachment" ||
		docs[0].FileName != "定级报告.pdf" || docs[0].UnreadableReason == "" || len(docs[0].Lines) != 0 {
		t.Fatalf("无法打开原件时应保留原登记类别与读取失败原因，得到 %+v", docs)
	}
}

// TestDirectAuditRoutingKeepsUncertainMaterialVisible 验证目录、模板引用及无标题材料的处理。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingKeepsUncertainMaterialVisible(t *testing.T) {
	for _, test := range []struct {
		name, kind, filename, want string
		lines                      []string
		wantGap                    bool
	}{
		{"正式标题优先", filingpolicy.DirectDocumentKind, "定级报告.docx", "filing_form",
			[]string{"网络安全等级保护备案表", "备案单位：示例单位"}, false},
		{"目录和模板引用保持单一范围", filingpolicy.DirectDocumentKind, "合订材料.docx", "classification_report",
			[]string{"示例系统网络安全等级保护定级报告", "目录", "网络安全等级保护备案表", "……12",
				"一、定级对象描述", "见附件中的《网络安全等级保护备案表》模板。", "备案表模板（2025版）"}, false},
		{"报告名称的句内引用不会误作独立标题", filingpolicy.DirectDocumentKind, "申请材料.docx", "filing_form",
			[]string{"网络安全等级保护备案表", "备案单位：示例单位", "请参照网络安全等级保护定级报告", "定级对象名称：示例系统"}, false},
		{"独立引用不能成为合订边界", filingpolicy.DirectDocumentKind, "申请材料.docx", "classification_report",
			[]string{"网络安全等级保护定级报告", "一、定级对象描述", "相关参考材料", "网络安全等级保护备案表",
				"参照此表填报，另附备案表原件。"}, true},
		{"只有目录", filingpolicy.DirectDocumentKind, "申请材料.docx", "",
			[]string{"目录", "网络安全等级保护定级报告", "网络安全等级保护备案表", "说明及索引"}, true},
		{"目录同时罗列标题和章节名", filingpolicy.DirectDocumentKind, "申请材料.docx", "",
			[]string{"目录", "定级报告", "一、定级对象描述", "备案表", "备案单位", "3"}, true},
		{"无正式标题保留旧文件名回退并提供缺口", filingpolicy.DirectDocumentKind,
			"备案表.docx", "filing_form", []string{"已填单位：示例单位"}, true},
		{"通用文件名按正文识别专家意见", filingpolicy.DirectDocumentKind, "补充材料.docx",
			filingaudit.ExpertOpinion, []string{"定级评审专家意见", "专家结论：同意定级"}, false},
		{"保留目录之前的辅助材料标题", filingpolicy.DirectDocumentKind, "补充材料.docx",
			filingaudit.ExpertOpinion, []string{"定级评审专家意见", "目录", "一、专家结论"}, false},
		{"目录中的辅助材料标题不触发分类", filingpolicy.DirectDocumentKind, "补充材料.docx",
			filingpolicy.DirectDocumentKind, []string{"目录", "定级评审专家意见"}, true},
		{"标准文件名识别委托书", filingpolicy.DirectDocumentKind, "备案授权书.docx",
			filingaudit.AuthorizationLetter, []string{"授权受托单位办理备案手续。"}, false},
		{"辅助材料文件名不覆盖正式主件标题", filingpolicy.DirectDocumentKind, "备案授权书.docx",
			"filing_form", []string{"网络安全等级保护备案表", "备案单位：示例单位"}, false},
		{"已登记分件不重新分类", "filing_form", "定级报告.docx", "filing_form",
			[]string{"网络安全等级保护定级报告", "一、定级对象描述"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := readRoutingWord(t, test.kind, test.filename, test.lines...)
			if len(docs) != 1 || docs[0].ScopeID != "" || test.want != "" && docs[0].Kind != test.want ||
				(docs[0].UnreadableReason != "") != test.wantGap {
				t.Fatalf("预期单一范围 %q、带缺口 %t，得到 %+v", test.want, test.wantGap, docs)
			}
			if test.want == "" && (docs[0].Kind == "filing_form" || docs[0].Kind == "classification_report") {
				t.Fatalf("目录未形成可单独审核的主材料：%+v", docs[0])
			}
		})
	}
}

// TestDirectAuditRoutingIsolatesUnconfirmedCompetingRange 验证有疑义的范围不会混入已确认正文。
// 参数 t 为使用本地合成 DOCX 原件的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingIsolatesUnconfirmedCompetingRange(t *testing.T) {
	for _, test := range []struct {
		name               string
		lines              []string
		locations          []string
		kind, uncertainLoc string
	}{
		{"未确认范围在后",
			[]string{"网络安全等级保护定级报告", "一、定级对象描述", "网络安全等级保护备案表", "共享内容"},
			[]string{"第 1 段", "第 2 段"}, "classification_report", "第 3 段"},
		{"未确认范围在前",
			[]string{"网络安全等级保护定级报告", "共享内容", "备案表编号：示例", "网络安全等级保护备案表", "备案单位：示例单位"},
			[]string{"第 3 段", "第 4 段", "第 5 段"}, "filing_form", "第 1 段"},
		{"两个标题都无法确认",
			[]string{"网络安全等级保护备案表", "共享内容", "网络安全等级保护定级报告", "补充说明"},
			nil, filingpolicy.DirectDocumentKind, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := readRoutingWord(t, filingpolicy.DirectDocumentKind, "备案表.docx", test.lines...)
			if len(docs) != 1 || docs[0].Kind != test.kind || docs[0].UnreadableReason == "" ||
				!strings.Contains(docs[0].UnreadableReason, test.uncertainLoc) {
				t.Fatalf("应记录已确认类别和未确认范围，得到 %+v", docs)
			}
			if test.locations == nil {
				return
			}
			var locations []string
			for _, line := range docs[0].Lines {
				locations = append(locations, line.Location)
			}
			if !reflect.DeepEqual(locations, test.locations) {
				t.Fatalf("送审位置为 %v，预期 %v", locations, test.locations)
			}
		})
	}
}

// TestDirectAuditRoutingPreservesVisualFallback 验证有已知类别时正文解析失败仍可取得视觉证据。
// 参数 t 为使用合成不可读 DOCX 的测试上下文。
// 返回值 无。
func TestDirectAuditRoutingPreservesVisualFallback(t *testing.T) {
	const raw = "synthetic unreadable DOCX"
	doc := filingaudit.Document{AttachmentID: "attachment", FileName: "备案表.docx", Kind: filingpolicy.DirectDocumentKind}
	docs := readAuditSource(t.Context(), doc, doc.FileName, strings.NewReader(raw), int64(len(raw)), 2,
		"原件正文无法解析", func(ctx context.Context, doc filingaudit.Document, name string, source io.ReaderAt,
			size int64,
		) (filingaudit.Document, error) {
			var err error
			doc.Lines, err = filingaudit.Parse(ctx, name, source, size, nil)
			return doc, err
		}, func(_ context.Context, docs []filingaudit.Document, _ string, source io.ReaderAt, size int64) {
			file, err := io.ReadAll(io.NewSectionReader(source, 0, size))
			if err != nil || !bytes.Equal(file, []byte(raw)) || len(docs) != 1 {
				t.Fatalf("正文解析失败后仍须能读取同一原件，得到 %q、%v，范围 %+v", file, err, docs)
			}
			docs[0].Images = []filingaudit.Image{{Location: "第 1 页", RuleID: "seals", Approved: true}}
		})
	if len(docs) != 1 || docs[0].Kind != "filing_form" || docs[0].ScopeID != "" ||
		docs[0].UnreadableReason == "" || len(docs[0].Images) != 1 || !docs[0].Images[0].Approved {
		t.Fatalf("应保留已知范围、解析缺口和批准区域，得到 %+v", docs)
	}
}

// readRoutingWord 从临时附件目录调用生产读取和真实 DOCX 解析入口。
// 参数 t、kind、filename、lines 为测试上下文、登记类别、原件名及有序原文段落。
// 返回值 已解析分类并记录取证位置的文档。
func readRoutingWord(t *testing.T, kind, filename string, lines ...string) []filingaudit.Document {
	t.Helper()
	var body strings.Builder
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, line := range lines {
		body.WriteString(`<w:p><w:r><w:t>`)
		if err := xml.EscapeText(&body, []byte(line)); err != nil {
			t.Fatal(err)
		}
		body.WriteString(`</w:t></w:r></w:p>`)
	}
	body.WriteString(`</w:body></w:document>`)
	content := buildFilingPackage(t, filingPackageFixtureMember{"word/document.xml", body.String()})
	const key = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, key), content, 0600); err != nil {
		t.Fatal(err)
	}
	service := Service{attachmentDir: dir}
	item := attachmentRow{fileKey: key, Attachment: Attachment{
		ID: "attachment", Kind: kind, FileName: filename, Size: int64(len(content)),
	}}
	budget := int64(maxAuditInputBytes)
	var reads, evidenceReads int
	docs := service.readAuditAttachment(t.Context(), item, &budget, maxAuditDocuments, func(ctx context.Context,
		doc filingaudit.Document, name string, source io.ReaderAt, size int64,
	) (filingaudit.Document, error) {
		reads++
		var err error
		doc.Lines, err = filingaudit.Parse(ctx, name, source, size, nil)
		return doc, err
	}, func(_ context.Context, docs []filingaudit.Document, name string, source io.ReaderAt, size int64) {
		evidenceReads++
		if reads != 1 || name != filename || size != int64(len(content)) || len(docs) == 0 {
			t.Fatalf("取证前应取得已解析原件及分类范围，实际解析 %d 次，原件 %s，范围 %+v", reads, name, docs)
		}
		var magic [2]byte
		if _, err := source.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "PK" {
			t.Fatalf("取证时应仍可读取同一原件，得到 %q、%v", magic, err)
		}
		for i := range docs {
			doc := &docs[i]
			switch doc.Kind {
			case directAuditForm, directAuditReport, filingaudit.ExpertOpinion, filingaudit.AuthorizationLetter:
			default:
				t.Fatalf("取证前应已确定材料类别，得到 %+v", doc)
			}
			if len(doc.Lines) == 0 {
				t.Fatalf("取证前应已确定正文范围，得到 %+v", doc)
			}
			doc.LocalTopologyText = []filingaudit.TopologyText{{Location: doc.Lines[0].Location, Text: "测试证据"}}
		}
	})
	if reads != 1 || budget != maxAuditInputBytes-int64(len(content)) {
		t.Fatalf("物理原件应只解析和扣除预算一次，解析 %d 次，剩余预算 %d", reads, budget)
	}
	if len(docs) != 0 && docs[0].Kind != filingpolicy.DirectDocumentKind && evidenceReads != 1 {
		t.Fatalf("已分类原件应统一取证一次，实际 %d 次", evidenceReads)
	}
	return docs
}
