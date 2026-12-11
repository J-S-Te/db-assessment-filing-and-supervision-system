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
	PDFAnchor             PDFEvidenceAnchor `json:"pdfAnchor,omitzero"`
	PixelRedacted         bool              `json:"pixelRedacted,omitempty"`
	Dynamic               bool              `json:"dynamic,omitempty"`
	MaskedRegions         int               `json:"maskedRegions,omitempty"`
	DynamicCrop           *VisionRect       `json:"dynamicCrop,omitempty"`
	Approved              bool
	Topology              bool   `json:",omitempty"`
	CertificateTechnology string `json:",omitempty"`
	RuleID                string
	Question              string
	Location              string
	MIME                  string
	Data                  []byte
	OCRImageDigest        string `json:"ocrImageDigest,omitempty"`
	originalOCRImage      []byte
	visualSourceDigest    string
}

const groupedSourceTextBudget = 12 << 10

var (
	personalPhone    = regexp.MustCompile(`\b1[3-9][0-9]{9}\b`)
	personalLandline = regexp.MustCompile(`\b(0[0-9]{2,3})[- ]?([0-9]{7,8})\b`)
	personalEmail    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

// maskPersonalData 遮盖平台备案编号、身份证号码、手机号、座机和邮箱。
// 参数 text 为出现在材料、输出或证据内的原文。
// 返回值 可用于推理和展示的脱敏文字。
func maskPersonalData(text string) string {
	text = personalEmail.ReplaceAllString(text, "[邮箱]")
	text = maskKnownPlatformNumbers(text, platformNumbersInText(text))
	text = privacy.MaskIdentityNumbers(text)
	text = personalPhone.ReplaceAllStringFunc(text, func(number string) string {
		return number[:3] + "****" + number[7:]
	})
	return personalLandline.ReplaceAllStringFunc(text, func(number string) string {
		match := personalLandline.FindStringSubmatch(number)
		if match == nil {
			return number
		}
		return match[1] + "-****"
	})
}

// prepareAISources 用途 为单件原件的脱敏正文生成有界引用表。
// 参数 doc 为本次解析的原件。
// 返回值 带原件定位的输入及文字是否因大小或条数上限被裁剪。
func prepareAISources(doc Document) ([]preparedSource, bool) {
	return prepareDocumentSources(doc, nil)
}

// indexPreparedSources 用途 按请求出处编号建立来源索引，供回包核验统一查证。
// 参数 sources 为本次请求允许的原件来源。
// 返回值 以 sourceId 为键的来源表。
func indexPreparedSources(sources []preparedSource) map[string]preparedSource {
	index := make(map[string]preparedSource, len(sources))
	for _, source := range sources {
		index[source.Prompt.ID] = source
	}
	return index
}

// prepareDocumentSources 用途为按规则范围选出脱敏原文，优先保留结构化依据和相邻字段值。
// 参数 doc 为原件，group 为空时保留常规整件读取方式。
// 返回值 本轮可引用的段落及范围内的字节截取标记。
func prepareDocumentSources(doc Document, group *ruleGroup) ([]preparedSource, bool) {
	doc = suppressIndustryRemarkForModel(doc)
	// 同一材料的请求内（或同批次）分节、脱敏行和来源共享缓存，避免逐组重复扫描。
	proof := doc.proof
	if proof == nil {
		proof = &proofSections{doc: doc}
		proof.doc.proof = proof
	}
	doc.proof = proof
	var sources, derived []preparedSource
	remaining := 24 << 10
	if group != nil {
		remaining = groupedSourceTextBudget
	}
	refs := proof.loadRefs()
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
	lines := maskedLinesFor(doc)
	var matrixLines, gradeLines, businessLines, subsystemLines, otherLines []int
	subsystem := subsystemSourceLines(doc, group)
	var rationaleLines [2][]int
	business := make(map[int]string)
	for _, passage := range proof.loadBusinessPassages() {
		business[passage.line] = passage.section
	}
	var grades map[int]bool
	var flowContext map[int]string
	var rationale map[int]int
	if doc.Kind == report {
		grades = proof.loadReportLevels()
		if group == nil || slices.Contains(group.rules, carriedDataRuleID) {
			flowContext = reportCarriedDataFlowContext(doc)
		}
		if group != nil && group.id == "protection" {
			rationale = reportProtectionRationale(doc)
		}
	}
	for index, line := range doc.Lines {
		switch {
		case subsystem[index]:
			subsystemLines = append(subsystemLines, index)
		case doc.Kind == report && line.Matrix != nil:
			matrixLines = append(matrixLines, index)
		case flowContext[index] != "" || business[index] != "" && rationale[index] == 0:
			businessLines = append(businessLines, index)
		case grades[index]:
			gradeLines = append(gradeLines, index)
		case rationale[index] != 0:
			part := rationale[index] - 1
			rationaleLines[part] = append(rationaleLines[part], index)
		default:
			otherLines = append(otherLines, index)
		}
	}
	for _, index := range slices.Concat(matrixLines, gradeLines, balancedProtectionRationale(rationaleLines),
		businessLines, subsystemLines, otherLines) {
		if remaining < 120 || len(sources)+len(derived) >= 480 {
			truncated = true
			break
		}
		text, shortened := limitedPromptLine(lines[index], doc.Kind == report || doc.Kind == form)
		line := doc.Lines[index]
		entry := aiSource(len(sources)+1, doc, line.Location)
		entry.Prompt.Text = text
		entry.Prompt.BusinessSection = business[index]
		if subsystem[index] {
			entry.Prompt.BusinessSection = carriedBusiness
			entry.subsystemCell = true
		}
		entry.Prompt.DataSection = flowContext[index]
		if entry.Prompt.DataSection == reportDataCall {
			entry.Prompt.BusinessSection = carriedBusiness
		}
		entry.Prompt.ProtectionContext = rationale[index] != 0
		entry.Prompt.Structure = line.Structure
		if doc.Kind == report {
			entry.Prompt.Matrix = line.Matrix
		}
		if group != nil {
			entry.Prompt.ID = "G" + strconv.Itoa(index+1)
			related := entry.Prompt.DataSection != "" || grades[index] && group.id == "protection"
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
	for index := range sources {
		sources[index].proof = proof
		markSourceObjectID(&sources[index], doc.objectID)
	}
	maskProofSourceNumbers(sources, proof.loadPlatformNumbers())
	return sources, truncated
}

// reportCarriedDataFlowContext 用途 为承载数据比较保留同报告 R03 调用及 R04 流转出处。
// 参数 doc 为已定位章节和正文的定级报告。
// 返回值 实际调用、流转原文的段落下标与章节。
func reportCarriedDataFlowContext(doc Document) map[int]string {
	found := make(map[int]string)
	for _, excerpt := range reportDataExcerpts(doc) {
		if excerpt.section == reportDataCall || excerpt.section == reportCarriedData &&
			containsOne(comparable(excerpt.ref.Quote), []string{"流转", "调用", "调取", "交换", "推送", "外发", "传输", "接收"}) {
			found[excerpt.index] = excerpt.section
		}
	}
	return found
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
		Ref: doc.evidenceAt(location, ""), proof: doc.proof,
	}
}
