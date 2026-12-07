package filingaudit

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestBlankFilingCaptionKeepsPhysicalTable 用途 验证留空的页码及拆行标题均保留实填表格和日期证据。
// 参数 t 为合成 Word 版式测试上下文。
// 返回值 无。
func TestBlankFilingCaptionKeepsPhysicalTable(t *testing.T) {
	for _, tc := range []struct {
		name    string
		caption []string
	}{
		{"same paragraph", []string{"表三（ / ）定级对象定级情况"}},
		{"split paragraphs", []string{"表三（ / ）", "定级对象定级情况"}},
		{"split page field", []string{"表三", "（ ／ ）", "定级对象定级情况"}},
		{"one side blank", []string{"表三（ / 1）", "", "定级对象定级情况"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var markup strings.Builder
			markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
			for _, line := range tc.caption {
				fmt.Fprintf(&markup, "<w:p><w:r><w:t>%s</w:t></w:r></w:p>", line)
			}
			markup.WriteString("<w:tbl>")
			writeObjectFieldRows(&markup, [][]string{{"定级时间", "2026年9月4日"}, {"填表日期", "2026年9月4日"}})
			markup.WriteString("</w:tbl><w:p><w:r><w:t>补充说明</w:t></w:r></w:p><w:tbl>")
			writeObjectFieldRows(&markup, [][]string{{"其他表的日期", "2026年9月5日"}})
			markup.WriteString("</w:tbl></w:body></w:document>")
			doc := parseSyntheticFilingDocx(t, markup.String())
			groups := filingSubcheckTables(doc, 3)
			if len(groups) != 1 || len(groups[0].rows) != 2 {
				t.Fatalf("只能把两行实填绑定到表三，实际 %+v", groups)
			}
			var out evaluation
			evaluateFilingFormDates(&out, []Document{doc})
			if len(out.Failed) != 0 || len(out.Manual) != 0 || len(out.Evidence) != 2 {
				t.Fatalf("应核完表三两个实填日期，实际 %+v", out)
			}
		})
	}
}

// TestBlankFilingCaptionKeepsLegacyFinalGrade 用途 验证拆开的表二及表三题签保留最终等级双边核对。
// 参数 t 为旧版 DOC 文字层与报告 R14 的测试上下文。
// 返回值 无。
func TestBlankFilingCaptionKeepsLegacyFinalGrade(t *testing.T) {
	doc := auditFixture(form, "备案表.doc",
		"表二（1 / ）", "定级对象情况", "定级对象", "合成系统", "定级对象编号", "2",
		"表三（ / ）", "定级对象定级情况", "定级对象安全保护等级",
		"√第二级 □第三级 □第四级 □第五级", "定级时间", "2026年9月4日")
	for i := range doc.Lines {
		doc.Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
	}
	reportDoc, _, _ := reportConclusionNameFixture(t, "合成系统")
	items := PlanAuditSubchecks([]Document{doc, reportDoc}, Unit{})
	index := slices.IndexFunc(items, func(item AuditSubcheck) bool {
		return item.Key == finalProtectionComparisonField && item.Status == "checked" &&
			len(item.Evidence) == 2 && item.Evidence[0].Location == "第 10 段"
	})
	if index < 0 {
		t.Fatal("拆开的题签下仍应以第 10 段的实填等级与报告 R14 形成双边回执")
	}
}

// TestBlankFilingCaptionDoesNotSkipOtherSheets 用途 验证一个表六题签空白不会跳过其余题签或表体。
// 参数 t 为同材料多张表六的测试上下文。
// 返回值 无。
func TestBlankFilingCaptionDoesNotSkipOtherSheets(t *testing.T) {
	doc := formWithTableSixCaptions(t, []string{"（ / ）", "（3/2）"})
	var out evaluation
	refs := checkFilingDataCaptions(doc, &out)
	if len(refs) != 2 || len(out.Manual) != 1 || !strings.Contains(out.Manual[0], "第 1 张") ||
		len(out.Failed) != 1 || !strings.Contains(out.Failed[0], "第 2 张") {
		t.Fatalf("空白的第一张标题应待核，第二张应独立检出编号错误：%+v，证据 %v", out, refs)
	}
}

// TestBlankFilingCaptionKeepsDataFields 用途 验证同一张表中标题和表体有独立核验，实填缺陷仍可定位。
// 参数 t 为带实填和空白条件字段的合成 Word 备案表。
// 返回值 无。
func TestBlankFilingCaptionKeepsDataFields(t *testing.T) {
	doc := branchWordFixture(t, "表六（ / ）数据摸底调查表", [][]string{
		{"个人信息涉及情况", "☑涉及一般个人信息"},
		{"数据总量", "120 GB，____万条"},
	})
	items := planFilingDetailSubchecks([]Document{doc})
	if !slices.ContainsFunc(items, func(item AuditSubcheck) bool {
		return item.Key == filingDataCaptionField && item.Status == "insufficient_evidence"
	}) {
		t.Fatal("空白题签需要独立回执")
	}
	if !slices.ContainsFunc(items, func(item AuditSubcheck) bool {
		return item.Key != filingDataCaptionField && item.Status == "issue_found" &&
			strings.Contains(item.Message, "万条") && len(item.Evidence) != 0
	}) {
		t.Fatalf("页码空白时表内仍应检出可见的个人信息条数未填写：%+v", items)
	}
}

// TestBlankFilingCaptionCatiForm 用途 用本地真实旧版备案表核对题签留空时仍有等级和日期回执。
// 参数 t 为可由 GRADE_CATI_FORM_DOC、GRADE_R03_CATI_DOCX 指定本地原件的测试上下文。
// 返回值 无。
func TestBlankFilingCaptionCatiForm(t *testing.T) {
	formPath, reportPath := os.Getenv("GRADE_CATI_FORM_DOC"), os.Getenv("GRADE_R03_CATI_DOCX")
	if formPath == "" || reportPath == "" {
		t.Skip("未提供本地 CATI 备案表及报告")
	}
	formDoc, reportDoc := parseLocalCatiFiling(t, formPath, form), parseLocalCatiFiling(t, reportPath, report)
	if !slices.ContainsFunc(filingFormCaptions(formDoc.Lines), func(caption filingFormCaption) bool {
		return caption.number == 3 && filingCaptionPage.MatchString(caption.text) &&
			comparable(filingCaptionPage.FindStringSubmatch(caption.text)[1]) == "" &&
			comparable(filingCaptionPage.FindStringSubmatch(caption.text)[2]) == ""
	}) {
		t.Fatal("真实备案原件应有表三空白页码题签")
	}
	if item, ok := legacyFinalProtectionReceipt([]Document{formDoc, reportDoc}); !ok ||
		item.Status != "checked" || len(item.Evidence) != 2 {
		t.Fatalf("原件表三实填和报告 R14 应有双边核对回执，结果 %s", item.Status)
	}
	var out evaluation
	evaluateFilingFormDates(&out, []Document{formDoc})
	if len(out.Evidence) < 2 {
		t.Fatalf("应核对 CATI 原件表内两项日期，发现 %d 条证据", len(out.Evidence))
	}
}

// parseLocalCatiFiling 用途 通过产品的 Word 解析入口读取本机回放原件。
// 参数 t、path、kind 分别为测试、已授权的原件路径及材料类型。
// 返回值 带原件段落的备案表或定级报告。
func parseLocalCatiFiling(t *testing.T, path, kind string) Document {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(path)
	lines, err := Parse(t.Context(), name, file, info.Size(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return Document{Kind: kind, FileName: name, AttachmentID: kind + "-local-fixture", Lines: lines}
}
