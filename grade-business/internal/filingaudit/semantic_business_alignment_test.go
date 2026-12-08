package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestBusinessSummaryRequiresBothReportSections 用途 验证业务摘要比较须引用表二 04、R06 和 R10。
// 参数 t 为独立回归上下文。
// 返回值 无。
func TestBusinessSummaryRequiresBothReportSections(t *testing.T) {
	left := filingDetailTestDocument(t, [][]string{
		{"04 业务描述", "管理档案目录并对公众提供查档服务"},
		{"05 业务类型", "其他服务"},
	})
	right := Document{Kind: report, AttachmentID: "report", FileName: "合成定级报告.docx",
		Lines: wordLines([]string{
			"R04 承载数据", "无关的承载数据",
			"R06 业务信息描述", "管理档案目录和电子档案",
			"R10 系统服务描述", "向公众提供查询及现场查档服务",
		})}
	d := &DeepSeek{productionSemantic: true}
	spec := checkpointRegistration{"business_description", "filing_business_description", aiSemantic, bundleC, onForm, ""}
	job := semanticJob{compact: true, owner: "paired", bundle: bundleC,
		docs: []Document{left, right}, checks: []checkpointRegistration{spec}}
	all := append(d.semanticSources(left, job.owner), d.semanticSources(right, job.owner)...)
	job.sources = compactSemanticSources(all, job)
	index := indexPreparedSources(job.sources)
	var refs []aiCitation
	for _, phrase := range []string{"管理档案目录并", "管理档案目录和", "向公众提供查询"} {
		pos := slices.IndexFunc(job.sources, func(src preparedSource) bool {
			return strings.Contains(src.Prompt.Text, phrase)
		})
		if pos < 0 {
			t.Fatalf("待审业务摘要缺少所需原文 %s", phrase)
		}
		src := job.sources[pos]
		refs = append(refs, aiCitation{SourceID: src.Prompt.ID, Quote: src.Prompt.Text})
	}
	if slices.ContainsFunc(job.sources, func(src preparedSource) bool {
		return strings.Contains(src.Prompt.Text, "无关的承载数据")
	}) {
		t.Fatal("无关章节进入业务摘要核验")
	}
	item := aiItem{RuleID: spec.RuleID, CheckKey: spec.CheckpointID, Status: "pass", Evidence: refs[:2]}
	if got := semanticJudgment(spec, item, job, index); got.Status != "manual" {
		t.Fatalf("没有 R10 依据不能通过：%s", got.Status)
	}
	if got := compactSemanticPass(spec, job, index); got.Status != "manual" {
		t.Fatalf("无引文通过码不能代替实际双边核对：%s", got.Status)
	}
	item.Evidence = refs
	if got := semanticJudgment(spec, item, job, index); got.Status != "pass" || len(got.Evidence) != 3 {
		t.Fatalf("三处真实证据应通过并保留坐标：%s，%d", got.Status, len(got.Evidence))
	}
	item.Status = "manual"
	item.Findings = []aiFinding{{Text: "表二与报告的服务对象需要核对"}}
	if got := semanticJudgment(spec, item, job, index); !strings.Contains(got.Message, "服务对象需要核对") {
		t.Fatal("应保留有双边原文支持的差异原因")
	}
}

// TestProtectionImpactPromptLinksActualAssets 用途 验证等级包同时核对实际业务、客体、后果和程度。
// 参数 t 为等级包请求构建测试上下文。
// 返回值 无。
func TestProtectionImpactPromptLinksActualAssets(t *testing.T) {
	spec := checkpointRegistration{"protection_level", "business_impact_subject", aiSemantic, bundleD, onReport, "R08-01"}
	job := semanticJob{compact: true, bundle: bundleD, checks: []checkpointRegistration{spec}}
	wire, err := (&DeepSeek{}).semanticJobWire(job, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"R06 的实际业务数据", "R10 的实际系统服务", "客观表现", "具体后果", "矩阵实选等级格"} {
		if !strings.Contains(string(wire), text) {
			t.Errorf("缺少等级论证核对约束 %s", text)
		}
	}
}

// TestFilingExternalNoInteractionEvidenceIsVerbatim 用途 核验实际勾选与题签之间有未选项时的证据。
// 参数 t 为表六 Word 原件解析和发布的回归上下文。
// 返回值 无。
func TestFilingExternalNoInteractionEvidenceIsVerbatim(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{"11 与其他数据处理者的交互情况",
		"□1对外提供给___ □2委托___处理 □3与___共同处理 ☑4无交互"}})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	facts := filingDetailFacts(doc)[filingExternalInteractionField]
	if len(facts) != 1 {
		t.Fatalf("应只提取实际勾选，得到 %d 项", len(facts))
	}
	checks := []Result{{RuleID: carriedDataRuleID, Status: "pass", Evidence: []Evidence{facts[0].source}}}
	issues, _ := PublishEvidenceLocations([]Document{doc}, checks, nil, nil)
	if len(issues) != 0 || checks[0].Evidence[0].VerificationStatus != evidenceVerified {
		t.Fatal("未选选项应留在原件中，实际勾选应直接可定位")
	}
}

// TestTypedCausalReceiptRequiresConcreteConsequence 用途 排除仅复述损害程度的论证并认可具体业务后果。
// 参数 t 为业务信息与系统服务两个原件论证的测试上下文。
// 返回值 无。
func TestTypedCausalReceiptRequiresConcreteConsequence(t *testing.T) {
	for _, sample := range []struct {
		key, section, parent, effect string
	}{
		{"business_impact_reason", "R07", "R08", "实际后果表现为：档案信息泄露。"},
		{"service_impact_reason", "R11", "R12", "查档服务中断导致公众无法查询和利用档案。"},
	} {
		for _, effect := range []string{"将造成严重损害。", sample.effect} {
			doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx",
				Lines: wordLines([]string{sample.section + " 客体",
					"所侵害的客体是公民的合法权益。", effect,
					sample.parent + " 程度", "实际侵害程度为严重损害。"})}
			job := semanticJob{compact: true, owner: "object", bundle: bundleD, docs: []Document{doc}}
			job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(doc, job.owner)
			cite := func(i int) aiCitation {
				src := job.sources[i]
				return aiCitation{SourceID: src.Prompt.ID, Quote: src.Prompt.Text}
			}
			spec := checkpointRegistration{"protection_level", sample.key, aiSemantic, bundleD, onReport, sample.parent}
			item := aiItem{RuleID: spec.RuleID, CheckKey: spec.CheckpointID, Status: "pass",
				Causal: &causalEvidenceSlots{Subject: cite(1), Degree: cite(4), Consequence: cite(2)}}
			_, accepted := causalEvidenceFor(spec, job, item, indexPreparedSources(job.sources))
			if accepted != (effect == sample.effect) {
				t.Errorf("%s 的后果 %q 验收结果为 %t", sample.key, effect, accepted)
			}
		}
	}
}

// TestSemanticDataFlowAllowsActualTableSixInteraction 用途 核对流转子项只能引用表六的实际交互格。
// 参数 t 为带相邻数据来源和交互实填项的 Word 回归上下文。
// 返回值 无。
func TestSemanticDataFlowAllowsActualTableSixInteraction(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	markup.WriteString(`<w:body><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"09 数据来源", "本单位业务过程产生"},
		{"11 与其他数据处理者的交互情况", "☑4无交互"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	sources := (&DeepSeek{}).semanticSources(doc, "object")
	for _, key := range []string{dataCallFlowField, "report_data_exchange"} {
		spec := checkpointRegistration{RuleID: carriedDataRuleID, CheckpointID: key, Bundle: bundleE}
		for _, sample := range []struct {
			text string
			want bool
		}{
			{"☑4无交互", true},
			{"本单位业务过程产生", false},
			{"11 与其他数据处理者的交互情况", false},
		} {
			at := slices.IndexFunc(sources, func(src preparedSource) bool { return src.Prompt.Text == sample.text })
			if at < 0 {
				t.Fatalf("原件解析后缺少 %q", sample.text)
			}
			if got := semanticEvidenceSupports(spec, sources[at], sample.text); got != sample.want {
				t.Errorf("%s 引用 %q 验收结果为 %t", key, sample.text, got)
			}
		}
	}
}
