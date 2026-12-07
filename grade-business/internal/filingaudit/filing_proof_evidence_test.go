package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const proofFixtureNumber = "ZJ-AUDIT-768234-NUM"

// TestFilingProofGroupIncludesAnchoredReportAndFormEvidence 用途 验证证明续审提交双方原件关键字段并隐藏平台编号。
// 参数 t 为回环模型和两份合成主材料的测试上下文。
// 返回值 无。
func TestFilingProofGroupIncludesAnchoredReportAndFormEvidence(t *testing.T) {
	formDoc, reportDoc := proofFixtureDocs(proofFixtureNumber, "合成政务平台")
	reportDoc.FileName = "合成报告-" + proofFixtureNumber + ".docx"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(wire), proofFixtureNumber) {
			t.Error("证明号出现在模型请求中")
		}
		group, scoped := readGroupFixture(t, wire)
		if !scoped || len(group.Rules) != 1 || group.Rules[0].ID != "filing_certificate" {
			t.Errorf("证明补查调用范围异常：%+v", group.Rules)
		}
		for _, tc := range []struct{ category, text, location string }{
			{form, "是否采用云计算技术：☑是 □否", "第 3 段"},
			{form, "是否采用大数据技术：□是 ☑否", "第 6 段"},
			{report, "本对象部署在市级政务专属区。", "第 3 段"},
			{report, "服务对象为辖区各预算单位。", "第 7 段"},
		} {
			if !slices.ContainsFunc(group.Sources, func(src promptSource) bool {
				return src.Category == tc.category && src.Text == tc.text && src.Location == tc.location && src.ID != ""
			}) {
				t.Errorf("证明请求缺少原件引文 %s %s %q", tc.category, tc.location, tc.text)
			}
		}
		writeScopedFixture(w, group.Rules, true)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "filing_certificate" })
	previous := Result{RuleID: "filing_certificate", Status: "manual", Message: "前轮引用原件凭据 " + proofFixtureNumber}
	_, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: reportDoc, checks: []Result{previous}},
		[]reviewedDocument{{doc: formDoc}}, Unit{}, nil, ComparingMaterials, nil, auditRuleGroups[4], rules)
	if err != nil {
		t.Fatal(err)
	}
}

// TestFilingProofWindowMasksKnownNumberInMetadata 用途 遮盖编号列不在当前原文段时的文件名和位置。
// 参数 t 为隔离的分段审核模型及不同分段的合成原件。
// 返回值 无。
func TestFilingProofWindowMasksKnownNumberInMetadata(t *testing.T) {
	_, doc := proofFixtureDocs(proofFixtureNumber, "合成政务平台")
	doc.FileName = "合成报告-" + proofFixtureNumber + ".docx"
	location := "段落 " + proofFixtureNumber
	lines := []Line{{Text: "系统面向合成政务单位，提供在线申请和材料受理。", Location: location}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(wire), proofFixtureNumber) || !strings.Contains(string(wire), platformNumberMask) {
			t.Error("分段审核应在输入中隐藏已识别的原件编号")
		}
		var request struct {
			Messages []struct{ Content json.RawMessage }
		}
		if err := json.Unmarshal(wire, &request); err != nil || len(request.Messages) < 2 {
			t.Errorf("无法读取分段规则计划：%v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := readWindowCoverageFixture(t, request.Messages[1].Content)
		writeScopedFixture(w, payload.Rules, false)
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	meta := reviewWindow{Number: 2, Total: 2, First: location, Last: location}
	result, truncated, err := model.assessDocumentWindow(t.Context(), doc, lines, meta, Unit{}, nil, nil)
	if err != nil || truncated || len(result.Checks) != len(documentRules(report)) {
		t.Fatalf("已脱敏的分段应完成审核：%d，裁剪 %t，%v", len(result.Checks), truncated, err)
	}
}

// TestFilingProofNumberComparisonRequiresUnambiguousAnchors 用途 验证编号的精确配对只在本地完成。
// 参数 t 为有相符、矛盾、失证或错对象的合成原件测试上下文。
// 返回值 无。
func TestFilingProofNumberComparisonRequiresUnambiguousAnchors(t *testing.T) {
	for _, tc := range []struct{ name, number, platform, want string }{
		{"完整一致", proofFixtureNumber, "合成政务平台", "checked"},
		{"同平台实填不同", "ZJ-AUDIT-121999-NUM", "合成政务平台", "cross_defect"},
		{"缺少一侧编号", "", "合成政务平台", "pending"},
		{"平台无法配对", proofFixtureNumber, "另一合成平台", "pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formDoc, reportDoc := proofFixtureDocs(tc.number, tc.platform)
			index := make(map[string]preparedSource)
			var citations []aiCitation
			for _, doc := range []Document{formDoc, reportDoc} {
				for _, line := range doc.Lines {
					src := aiSource(len(index)+1, doc, line.Location)
					src.Prompt.Text = maskPersonalData(line.Text)
					index[src.Prompt.ID] = src
					if strings.Contains(line.Text, "平台名称") || strings.Contains(line.Text, "平台备案编号") {
						citations = append(citations, aiCitation{src.Prompt.ID, src.Prompt.Text})
					}
				}
			}
			raw := aiFinding{Kind: "compare", Field: "cloud_certificate_number_comparison",
				Text: "请核对同一云平台备案编号", Evidence: citations}
			finding, ok := verifiedFinding("filing_certificate", raw, index)
			if !ok || finding.Kind != tc.want {
				t.Fatalf("预期 %s，实际 %+v", tc.want, finding)
			}
			for _, ref := range finding.Evidence {
				if strings.Contains(ref.Quote, proofFixtureNumber) ||
					tc.number != "" && strings.Contains(ref.Quote, tc.number) {
					t.Fatalf("核对结果包含原始证明号：%+v", ref)
				}
			}
		})
	}
}

// proofFixtureDocs 用途 构造表四实填、R02 部署和 R10 服务对象来源。
// 参数 reportNumber、reportPlatform 为报告实际填报的编号和平台名称。
// 返回值 同一定级对象的备案表和定级报告合成材料。
func proofFixtureDocs(reportNumber, reportPlatform string) (Document, Document) {
	reportNumberLine := "待核查资料"
	if reportNumber != "" {
		reportNumberLine = "云平台备案编号：" + reportNumber
	}
	formDoc := Document{Kind: form, AttachmentID: "proof-form", FileName: "合成备案表.docx",
		Lines: wordLines([]string{"定级对象名称：合成预算系统", "表四 新技术新应用场景",
			"是否采用云计算技术：☑是 □否", "云平台名称：合成政务平台",
			"云平台备案编号：" + proofFixtureNumber, "是否采用大数据技术：□是 ☑否"})}
	reportDoc := Document{Kind: report, AttachmentID: "proof-report", FileName: "合成报告.docx",
		Lines: wordLines([]string{"定级对象名称：合成预算系统", "（二）定级对象构成",
			"本对象部署在市级政务专属区。", "云平台名称：" + reportPlatform, reportNumberLine,
			"1、系统服务描述", "服务对象为辖区各预算单位。", "平台对应的登记凭据 " + reportNumber})}
	return formDoc, reportDoc
}

// TestFilingProofNumberClaimAndPresenceStaySeparate 用途 验证编号结论及证明是否存在各自需要原文。
// 参数 t 为平台编号及证明提供判断的合成案例。
// 返回值 无。
func TestFilingProofNumberClaimAndPresenceStaySeparate(t *testing.T) {
	formDoc, _ := proofFixtureDocs(proofFixtureNumber, "合成政务平台")
	index := make(map[string]preparedSource)
	var number, choice aiCitation
	for _, line := range formDoc.Lines {
		src := aiSource(len(index)+1, formDoc, line.Location)
		src.Prompt.Text = maskPersonalData(line.Text)
		index[src.Prompt.ID] = src
		switch {
		case strings.HasPrefix(line.Text, "云平台备案编号"):
			number = aiCitation{src.Prompt.ID, src.Prompt.Text}
		case strings.HasPrefix(line.Text, "是否采用云计算技术"):
			choice = aiCitation{src.Prompt.ID, src.Prompt.Text}
		}
	}
	claim := aiItem{RuleID: "filing_certificate", Status: "fail",
		Message: "两份材料的云平台备案编号不一致。", Evidence: []aiCitation{number}}
	if got := verifiedAIItem(claim, index); got.Status != "manual" || got.CrossMaterial ||
		strings.Contains(got.Message, "编号不一致") {
		t.Fatalf("一侧脱敏占位不能证明编号差异：%+v", got)
	}
	presence := aiItem{RuleID: "filing_certificate", Status: "pass",
		Message: "已选云计算，证明完整。", Evidence: []aiCitation{choice, number}}
	if got := verifiedAIItem(presence, index); got.Status != "manual" {
		t.Fatalf("选项与原文编号不足以证明实际证明内容可读：%+v", got)
	}
}

// TestFilingProofMaskHidesSplitAndRepeatedNumbers 用途 验证段内、分栏和重复写出的编号统一脱敏。
// 参数 t 为可能发往模型的合成原文和引用历史的测试上下文。
// 返回值 无。
func TestFilingProofMaskHidesSplitAndRepeatedNumbers(t *testing.T) {
	lines := wordLines([]string{"04 云平台备案编号：", proofFixtureNumber, "另处重复 " + proofFixtureNumber})
	masked := maskedLineTexts(lines)
	if len(masked) != 3 || masked[0] != lines[0].Text || masked[1] != platformNumberMask ||
		masked[2] != "另处重复 "+platformNumberMask {
		t.Fatalf("脱敏必须保留原件行索引并遮盖重复原值：%q", masked)
	}
}

// TestFilingProofMaskPreservesOtherNumericFields 用途 防止短编号遮盖日期或长计数中的相同数字。
// 参数 t 为含编号、实际日期和长数量的合成原文测试上下文。
// 返回值 无。
func TestFilingProofMaskPreservesOtherNumericFields(t *testing.T) {
	lines := wordLines([]string{"云平台备案编号：2025", "定级日期：2025-11-10", "累计数量：1202512"})
	want := []string{"云平台备案编号：" + platformNumberMask, lines[1].Text, lines[2].Text}
	if got := maskedLineTexts(lines); !slices.Equal(got, want) {
		t.Fatalf("编号脱敏须保留其他字段，实际 %q，预期 %q", got, want)
	}
}

// TestFilingProofImagePresenceIsIndependentFromContents 用途 验证经结构定位的附图可确认已提供。
// 参数 t 为表四已附但没有可读图像观察的合成原件。
// 返回值 无。
func TestFilingProofImagePresenceIsIndependentFromContents(t *testing.T) {
	formDoc, _ := proofFixtureDocs(proofFixtureNumber, "合成政务平台")
	formDoc.Lines = append(formDoc.Lines, Line{Location: "第 7 段", CertificateTechnology: "cloud",
		CertificateSlot: "第 6 段"})
	refs := certificateImageEvidence(formDoc, "cloud")
	if len(refs) != 1 {
		t.Fatalf("合成原件未提供实际附图位置：%+v", refs)
	}
	src := filingReferenceSource(formDoc, filingSourceReference{"filing_certificate", refs[0]})
	finding := reviewFinding{Kind: "defect", Field: "cloud_certificate_presence",
		Text: "云平台备案证明未提供", Evidence: refs}
	got, ok := verifyFilingCertificateFact(finding, map[string]preparedSource{src.Prompt.ID: src})
	if !ok || got.Kind != "checked" || got.Field != finding.Field || !slices.Equal(got.Evidence, refs) {
		t.Fatalf("可定位的附图已经证明提供情况：%+v", got)
	}
}

// TestFilingProofSummaryKeepsSeparateR10Citations 用途 验证同一 R10 原文在业务和证明终审两组都可引用。
// 参数 t 为终审实际来源表和两组规则的测试上下文。
// 返回值 无。
func TestFilingProofSummaryKeepsSeparateR10Citations(t *testing.T) {
	formDoc, reportDoc := proofFixtureDocs(proofFixtureNumber, "合成政务平台")
	_, sources := summarySources([]reviewedDocument{{doc: formDoc}, {doc: reportDoc}})
	for _, i := range []int{1, 4} {
		group := auditRuleGroups[i]
		rule := group.rules[len(group.rules)-1]
		selected := selectGroupSources(sources, group, nil)
		at := slices.IndexFunc(selected, func(source preparedSource) bool {
			return source.Ref.AttachmentID == reportDoc.AttachmentID && source.Ref.Location == "第 7 段" &&
				source.Prompt.Text == "服务对象为辖区各预算单位。" &&
				(source.Prompt.RuleID == rule || source.Prompt.RuleID == "")
		})
		if at < 0 {
			t.Fatalf("%s 终审没有保留可引用的 R10 段落", rule)
		}
	}
}
