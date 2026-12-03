package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"grade-business/internal/privacy"
)

// Image 保存从实际备案附件提取的有界图片及其原件位置。
type Image struct {
	Approved              bool
	Topology              bool   `json:",omitempty"`
	CertificateTechnology string `json:",omitempty"`
	RuleID                string
	Question              string
	Location              string
	MIME                  string
	Data                  []byte
}

const groupedSourceTextBudget = 12 << 10

var personalPhone = regexp.MustCompile(`\b1[3-9][0-9]{9}\b`)

// maskPersonalData 遮盖平台备案编号、身份证号码及手机号中间字段。
// 参数 text 为出现在材料、输出或证据内的原文。
// 返回值 可用于推理和展示的脱敏文字。
func maskPersonalData(text string) string {
	text = maskKnownPlatformNumbers(text, platformNumbersInText(text))
	text = privacy.MaskIdentityNumbers(text)
	return personalPhone.ReplaceAllStringFunc(text, func(number string) string {
		return number[:3] + "****" + number[7:]
	})
}

// prepareAISources 用途 为单件原件的脱敏正文生成有界引用表。
// 参数 doc 为本次解析的原件。
// 返回值 带原件定位的输入及文字是否因大小或条数上限被裁剪。
func prepareAISources(doc Document) ([]preparedSource, bool) {
	return prepareDocumentSources(doc, nil)
}

// prepareDocumentSources 用途为按规则范围选出脱敏原文，优先保留结构化依据和相邻字段值。
// 参数 doc 为原件，group 为空时保留常规整件读取方式。
// 返回值 本轮可引用的段落及范围内的字节截取标记。
func prepareDocumentSources(doc Document, group *ruleGroup) ([]preparedSource, bool) {
	doc = suppressIndustryRemarkForModel(doc)
	var sources, derived []preparedSource
	remaining := 24 << 10
	if group != nil {
		remaining = groupedSourceTextBudget
	}
	refs := filingSourceReferences(doc)
	for _, ref := range refs {
		entry := filingReferenceSource(doc, ref)
		if group != nil && !sourceMatchesGroup(entry.Prompt, *group) {
			continue
		}
		entry.Prompt.ID = "D" + strconv.Itoa(len(derived)+1)
		remaining -= len(entry.Prompt.Text)
		derived = append(derived, entry)
	}
	truncated := false
	lines := maskedLineTexts(doc.Lines)
	var matrixLines, gradeLines, businessLines, otherLines []int
	business := make(map[int]string)
	for _, passage := range businessPassages(doc) {
		business[passage.line] = passage.section
	}
	var grades map[int]bool
	if doc.Kind == report {
		grades = reportLevelLines(doc)
	}
	for index, line := range doc.Lines {
		switch {
		case doc.Kind == report && line.Matrix != nil:
			matrixLines = append(matrixLines, index)
		case business[index] != "":
			businessLines = append(businessLines, index)
		case grades[index]:
			gradeLines = append(gradeLines, index)
		default:
			otherLines = append(otherLines, index)
		}
	}
	for _, index := range slices.Concat(matrixLines, gradeLines, businessLines, otherLines) {
		if remaining < 120 || len(sources)+len(derived) >= 480 {
			truncated = true
			break
		}
		text, shortened := limitedPromptLine(lines[index], doc.Kind == report || doc.Kind == form)
		line := doc.Lines[index]
		entry := aiSource(len(sources)+1, doc, line.Location)
		entry.Prompt.Text = text
		entry.Prompt.BusinessSection = business[index]
		entry.Prompt.Structure = line.Structure
		if doc.Kind == report {
			entry.Prompt.Matrix = line.Matrix
		}
		if group != nil {
			entry.Prompt.ID = "G" + strconv.Itoa(index+1)
			related := grades[index] && group.id == "protection"
			if doc.Kind == form && slices.Contains(group.rules, UnitInformationRuleID) {
				related = related || strings.Contains(text, "行业") || selectedIndustry.MatchString(text)
			}
			if index > 0 && group.id != "business" && line.Matrix == nil && business[index] == "" {
				related = related || containsOne(comparable(lines[index-1]), group.keywords)
			}
			if !related && !sourceMatchesGroup(entry.Prompt, *group) {
				continue
			}
		}
		truncated = truncated || shortened || len(text) > remaining
		hasSymbol := line.Structure != nil && len(line.Structure.Symbols) != 0
		if (text == "" && !hasSymbol && (line.Matrix == nil || doc.Kind != report)) || len(text) > remaining {
			continue
		}
		sources = append(sources, entry)
		remaining -= len(text)
	}
	sources = append(sources, derived...)
	maskProofSourceNumbers(sources, documentPlatformNumbers(doc))
	return sources, truncated
}

// maskedLineTexts 用途 在截取模型输入前识别跨行号码，并保留原件行索引。
// 参数 lines 为按原件次序解析的正文段落或行。
// 返回值 与原件行数一一对应的脱敏文字。
func maskedLineTexts(lines []Line) []string {
	if len(lines) == 0 {
		return nil
	}
	texts := make([]string, len(lines))
	for index, line := range lines {
		texts[index] = strings.Join(strings.Fields(line.Text), " ")
	}
	return strings.Split(maskPersonalData(strings.Join(texts, "\n")), "\n")
}

// limitedPromptLine 用途 保留可核对的原文并限定单条依据的长度。
// 参数 raw 为已脱敏的文字，keepPartial 表示备案表或定级报告中的部分填写内容应保留。
// 返回值 规范化文字和是否因长度上限被截断。
func limitedPromptLine(raw string, keepPartial bool) (string, bool) {
	text := strings.TrimSpace(raw)
	candidate := text
	if keepPartial {
		candidate = strings.ReplaceAll(strings.ToUpper(text), "XXX", "")
	}
	if !filled(candidate) {
		return "", false
	}
	runes := []rune(text)
	if len(runes) > 1000 {
		return string(runes[:1000]), true
	}
	return text, false
}

// aiSource 创建材料引用，模型读取可读类型、文件名和位置。
// 参数 ordinal、doc、location 为顺序、原件与物理位置。
// 返回值 可用于对照模型引用的来源。
func aiSource(ordinal int, doc Document, location string) preparedSource {
	return preparedSource{
		OriginalText: doc.Lines,
		Prompt: promptSource{ID: "S" + strconv.Itoa(ordinal), Category: doc.Kind,
			File: maskPersonalData(doc.FileName), Location: maskPersonalData(location)},
		Ref: doc.evidenceAt(location, ""),
	}
}
