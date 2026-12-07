package filingaudit

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// semanticJobCitation 用途 在已送审的同对象原文中定位连续引文。
// 参数 job、rule、citation、index 为章节计划、规则、模型引文和服务端出处。
// 返回值 出处、实际原文和匹配状态，兼容模式沿用原逐字校验。
func semanticJobCitation(job semanticJob, rule string, citation aiCitation,
	index map[string]preparedSource,
) (preparedSource, string, bool) {
	src := index[citation.SourceID]
	quote := citation.Quote
	if job.compact && !strings.Contains(src.Prompt.Text, quote) {
		var found bool
		quote, found = semanticQuoteSpan(src.Prompt.Text, quote)
		if !found {
			return preparedSource{}, "", false
		}
	}
	src, ok := semanticFindSource(job.owner, rule, aiCitation{SourceID: citation.SourceID, Quote: quote}, index)
	return src, quote, ok
}

// semanticQuoteSpan 用途 将排版归一后的子串映射回原输入中的连续字符。
// 参数 text、quote 为已送审原文及模型引文。
// 返回值 可回查的原句；归一结果为空或内容不同则返回假。
func semanticQuoteSpan(text, quote string) (string, bool) {
	return semanticQuoteSpanWith(text, quote, normalizedEvidenceText)
}

// semanticQuoteSpanWith 用途 按指定比对口径定位原文中的真实连续片段。
// 参数 text、quote 为原文和待定位片段，normalize 为按字符及全文一致的归一方法。
// 返回值 原文字面片段与是否定位成功。
func semanticQuoteSpanWith(text, quote string, normalize func(string) string) (string, bool) {
	target := []rune(normalize(quote))
	if len(target) == 0 {
		return "", false
	}
	var key []rune
	var offsets []int
	for index, char := range text {
		for _, folded := range normalize(string(char)) {
			key = append(key, folded)
			offsets = append(offsets, index)
		}
	}
	start := citationKeyIndex(key, target)
	if start < 0 {
		return "", false
	}
	end := offsets[start+len(target)-1]
	_, size := utf8.DecodeRuneInString(text[end:])
	return text[offsets[start] : end+size], true
}

// compactSemanticPass 用途 将已明确回复的语义通过编号绑定到本轮真实送审范围。
// 参数 spec、job、index 为检查点声明、对象章节包和送审出处。
// 返回值 可定位的已核回执；专用字段证据不足时仍待核。
func compactSemanticPass(spec checkpointRegistration, job semanticJob, index map[string]preparedSource) Result {
	item := aiItem{RuleID: spec.RuleID, CheckKey: spec.CheckpointID, Status: "pass"}
	used := make(map[string]bool)
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || used[meta.DocType] || src.Ref.Kind == "image_location" ||
			(meta.DocType == report && spec.ReportCheck != "" && !semanticTargetSource(spec, src, job.sources)) ||
			(meta.DocType == form && spec.Trigger != onPairedObject && spec.ReportCheck != "") ||
			(meta.DocType == report && (spec.Trigger == onForm || spec.Trigger == onBoundUnit)) ||
			strings.TrimSpace(src.Prompt.Text) == "" ||
			(meta.DocType == report && semanticReportHeading(src.Prompt.Text) != "") {
			continue
		}
		if spec.RuleID == "seals" && src.Ref.Kind != "image" {
			continue
		}
		ref := aiCitation{SourceID: src.Prompt.ID, Quote: src.Prompt.Text}
		if _, quote, ok := semanticJobCitation(job, spec.RuleID, ref, index); !ok ||
			!semanticEvidenceSupports(spec, src, quote) {
			continue
		}
		item.Evidence = append(item.Evidence, ref)
		used[meta.DocType] = true
	}
	if spec.CheckpointID == "filing_industry_identity" || spec.CheckpointID == "report_topology_scope" {
		item.Evidence = nil // 此两项需专门提取或图像证据，不能由通用通过码代为证明。
	}
	return semanticJudgment(spec, item, job, index)
}

// compactSubsystemReceipt 用途 将模型返回的实填子系统格位配对恢复为逐行原文证据。
// 参数 spec、job、index、rows 为检查点声明、对象章节包、出处及模型读到的行。
// 返回值 使用原文双栏校验的 R03 回执，未成对的行保留核验缺口。
func compactSubsystemReceipt(spec checkpointRegistration, job semanticJob,
	index map[string]preparedSource, rows [][]string,
) semanticReceipt {
	result := Result{RuleID: spec.RuleID, Status: "pass", CheckKeys: []string{spec.CheckpointID},
		Message: "已逐行核对实填子系统名称与功能"}
	var facts []value
	for _, pair := range rows {
		if len(pair) != 2 || pair[0] == pair[1] {
			continue
		}
		var refs []value
		for _, id := range pair {
			src := index[id]
			citation := aiCitation{SourceID: id, Quote: src.Prompt.Text}
			src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
			if !ok || src.Prompt.Category != report || src.Prompt.Metadata.SectionCode != "R03" {
				break
			}
			ref := src.Ref
			ref.Quote = evidenceQuote(quote)
			refs = append(refs, value{text: quote, source: ref})
		}
		if len(refs) != 2 {
			continue
		}
		if _, valid := verifiedSubsystemRow(reviewFinding{Kind: "checked", Evidence: []Evidence{refs[0].source, refs[1].source}}, index); !valid {
			continue
		}
		for _, fact := range refs {
			if !slices.Contains(result.Evidence, fact.source) {
				result.Evidence = append(result.Evidence, fact.source)
				facts = append(facts, fact)
			}
		}
	}
	return semanticReceipt{spec: spec, result: semanticSubsystemReceipt(spec, result, facts, index)}
}
