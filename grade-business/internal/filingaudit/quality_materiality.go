package filingaudit

import (
	"slices"
	"strings"
	"unicode"
)

// materialQualityKind 用途 识别当前协议定义的实质质量问题。
// 参数 kind 为回包类型。
// 返回值 属于四种实质问题之一时为真。
func materialQualityKind(kind string) bool {
	switch kind {
	case "fact_conflict", "spelling_error", "citation_error", "material_ambiguity":
		return true
	}
	return false
}

// bindQualityEvidence 用途 绑定回包引文，事实冲突的两边须在各自明确的位置核实。
// 参数 ref、docs、kind 分别为模型出处、审核材料和问题类型。
// 返回值 同一实际材料的引文及定位是否成功。
func bindQualityEvidence(ref Evidence, docs []Document, kind string) (Evidence, bool) {
	if kind != "fact_conflict" {
		return qualityEvidence(ref, docs)
	}
	quote := strings.TrimSpace(ref.Quote)
	if ref.FileName == "" || ref.Location == "" || quote == "" {
		return Evidence{}, false
	}
	var result Evidence
	for _, doc := range docs {
		if doc.FileName != ref.FileName {
			continue
		}
		for i, masked := range maskedLinesFor(doc) {
			line := doc.Lines[i]
			if line.Location != ref.Location || !strings.Contains(fieldText(masked), quote) {
				continue
			}
			if result.Location != "" && result.materialKey() != doc.materialKey() {
				return Evidence{}, false
			}
			result = doc.evidenceAt(line.Location, quote)
			result.Kind = "text"
		}
	}
	return result, result.Location != ""
}

// keepQualityAtPublication 用途 在发布端拒绝缺少实质论据的回包和旧版润色建议。
// 参数 finding 为质量意见及其已回查引文。
// 返回值 允许保留该意见时为真，历史已确认项按既有流程复核。
func keepQualityAtPublication(finding QualityFinding) bool {
	if finding.CarriedOver || finding.Severity == "review" {
		return true
	}
	switch finding.Type {
	case "fact_conflict":
		return hasQualityEvidencePair(finding.Evidence)
	case "spelling_error", "typo":
		wrong, correct := qualitySpellingValue(finding.Wrong), qualitySpellingValue(finding.Correct)
		return wrong != "" && correct != "" && wrong != correct && quotesQualityWrongText(finding)
	case "citation_error":
		return finding.Correct != "" && !strings.EqualFold(finding.Wrong, finding.Correct) &&
			quotesQualityWrongText(finding)
	case "material_ambiguity":
		first, second := comparable(finding.Correct), comparable(finding.Alternative)
		return first != "" && second != "" && first != second && quotesQualityWrongText(finding)
	}
	if finding.Severity != "advisory" {
		return true
	}
	if finding.Type == "inconsistent" || (finding.Type == "" &&
		containsOne(finding.Message, []string{"表述矛盾", "前后矛盾", "不一致"})) {
		return hasQualityEvidencePair(finding.Evidence)
	}
	return finding.Type != "duplicate" && !containsOne(finding.Message, []string{
		"略显笼统", "过于笼统", "建议补充", "建议进一步", "建议细化", "建议列举",
		"建议统一", "搭配不当", "搭配欠妥", "表述冗余", "疑似重复", "重复出现",
		"复选框符号", "括号左右", "规范写法为",
	})
}

// qualitySpellingValue 用途 忽略纯排版和书写形式差别后比较术语。
// 参数 text 为报告的原词或修正词。
// 返回值 只保留字母和数字的比较文本。
func qualitySpellingValue(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, comparable(text))
}

// quotesQualityWrongText 用途 确认证据中出现报告的错词或歧义原句。
// 参数 finding 为带原词的质量意见。
// 返回值 存在原词且可以在引文中逐字找到时为真。
func quotesQualityWrongText(finding QualityFinding) bool {
	wrong := strings.TrimSpace(finding.Wrong)
	return wrong != "" && slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
		return ref.Location != "" && strings.Contains(ref.Quote, wrong)
	})
}

// hasQualityEvidencePair 用途 确认证据能指向两条不同的声明。
// 参数 refs 为冲突两边已经回查的引文。
// 返回值 存在不同的事实引文时为真。同位置的截短复述不计作两边。
func hasQualityEvidencePair(refs []Evidence) bool {
	for i, first := range refs {
		left := comparable(first.Quote)
		if first.Location == "" || left == "" {
			continue
		}
		for _, second := range refs[i+1:] {
			right := comparable(second.Quote)
			if second.Location == "" || right == "" || left == right {
				continue
			}
			sameLocation := first.materialKey() == second.materialKey() && first.Location == second.Location
			if !sameLocation || (!strings.Contains(left, right) && !strings.Contains(right, left)) {
				return true
			}
		}
	}
	return false
}
