package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const platformNumberMask = "【平台备案编号已脱敏】"

const certificateEvidencePrompt = "依据已核验的表四实际技术选项和资产采用情况确认适用证明。分别核对证明是否提供、内容可读性及与报告平台和服务对象的对应。" +
	"已脱敏的证明编号交由本地按双方原件精确核对；需要比对时引用两处编号字段并使用 cloud_certificate_number_comparison 或 bigdata_certificate_number_comparison。"

var platformNumberText = regexp.MustCompile(
	`((?:(?:云(?:计算|服务)?|大数据)?平台(?:的)?)?备案(?:编号|号)[\t 　]*(?:为[\t 　]*)?[:：]?[\t 　]*(?:\r?\n[\t 　]*)?(?:[_＿]+[\t 　]*)?)([A-Za-z0-9Ａ-Ｚａ-ｚ０-９\p{Han}][A-Za-z0-9Ａ-Ｚａ-ｚ０-９\p{Han}._／/－—-]{3,63})`)
var platformNumberToken = regexp.MustCompile(`^[A-Za-z0-9Ａ-Ｚａ-ｚ０-９\p{Han}][A-Za-z0-9Ａ-Ｚａ-ｚ０-９\p{Han}._／/－—-]{3,63}$`)
var platformNumberDigit = regexp.MustCompile(`[0-9０-９]`)
var proofReportCode = regexp.MustCompile(`^R([0-9]{2})(?:[- 　:：]|$)`)
var proofMainHeading = regexp.MustCompile(`^(?:[（(][一二三四五六七八九十]+[）)]|[一二三四五六七八九十]+[、.])`)
var proofFormTable = regexp.MustCompile(`^表[一二三四五六七八九十](?:[\s（(0-9]|[\p{Han}]|$)`)

// platformNumbersInText 用途 收集材料中明确标注的号码，仅供本地脱敏。
// 参数 text 为原件文字或已有结论。
// 返回值 在平台编号字段中出现的原始实填号码。
func platformNumbersInText(text string) []string {
	var numbers []string
	for _, match := range platformNumberText.FindAllStringSubmatch(text, -1) {
		number := strings.TrimRight(match[2], ".")
		if platformNumberDigit.MatchString(number) && !slices.Contains(numbers, number) {
			numbers = append(numbers, number)
		}
	}
	slices.SortFunc(numbers, func(a, b string) int { return len(b) - len(a) })
	return numbers
}

// documentPlatformNumbers 用途 收集当前批次应在所有文本请求中隐藏的原始平台编号。
// 参数 docs 为一批原件，原始编号不写入检查点或日志。
// 返回值 本地脱敏使用的原始编号。
func documentPlatformNumbers(docs ...Document) []string {
	var all strings.Builder
	for _, doc := range docs {
		all.WriteString(doc.FileName)
		all.WriteByte('\n')
		for _, line := range doc.Lines {
			all.WriteString(line.Text)
			all.WriteByte('\n')
		}
		all.WriteByte('\n')
	}
	return platformNumbersInText(all.String())
}

// maskKnownPlatformNumbers 用途 在文字副本中遮盖本机已知的实填号码以及重复出现的相同值。
// 参数 text、numbers 为可能出站的文字及原件中有明确字段的号码。
// 返回值 可发送的脱敏副本，保留位置及其余原文。
func maskKnownPlatformNumbers(text string, numbers []string) string {
	for _, number := range numbers {
		if number != "" && strings.Contains(text, number) {
			text = maskPlatformToken(text, number)
		}
	}
	return text
}

// maskPlatformToken 用途 仅遮盖实际编号完整字词，避免截断日期及长数值。
// 参数 text、number 为待处理文字及原件中的完整编号。
// 返回值 用固定标记替换已知编号的文字。
func maskPlatformToken(text, number string) string {
	var masked strings.Builder
	offset := 0
	for {
		position := strings.Index(text[offset:], number)
		if position < 0 {
			masked.WriteString(text[offset:])
			return masked.String()
		}
		start := offset + position
		end := start + len(number)
		masked.WriteString(text[offset:start])
		if platformTokenContinues(text[:start], true) || platformTokenContinues(text[end:], false) {
			masked.WriteString(number)
		} else {
			masked.WriteString(platformNumberMask)
		}
		offset = end
	}
}

// platformTokenContinues 用途 判断邻近字词或连接符是否表明命中的号码属于更长字段。
// 参数 text 为命中边界外的文字，backward 表示从命中左侧反向读取。
// 返回值 邻近文字与号码仍属同一编号、长数值或日期时为真。
func platformTokenContinues(text string, backward bool) bool {
	next := utf8.DecodeRuneInString
	if backward {
		next = utf8.DecodeLastRuneInString
	}
	ch, width := next(text)
	if strings.ContainsRune("-－—_./／", ch) {
		connector := ch
		if backward {
			text = text[:len(text)-width]
		} else {
			text = text[width:]
		}
		ch, _ = next(text)
		if connector == '.' {
			// 小数点和日期分隔点连接数字，文件扩展名前的点允许遮盖实际编号。
			return unicode.IsNumber(ch)
		}
	}
	return unicode.IsLetter(ch) && !unicode.Is(unicode.Han, ch) || unicode.IsNumber(ch)
}

// maskProofSourceNumbers 用途 在外送的来源标签及摘录中遮盖已识别的平台编号。
// 参数 sources、numbers 为本轮准备的引用和本机从真实字段取得的编号。
// 返回值 无，只改变请求副本中的文字，保留本地证据的原始位置。
func maskProofSourceNumbers(sources []preparedSource, numbers []string) {
	if len(numbers) == 0 {
		return
	}
	for i := range sources {
		prompt := &sources[i].Prompt
		prompt.File = maskKnownPlatformNumbers(prompt.File, numbers)
		prompt.Location = maskKnownPlatformNumbers(prompt.Location, numbers)
		prompt.Text = maskKnownPlatformNumbers(prompt.Text, numbers)
	}
}

// proofSourceSections 用途 从原件实标题识别表四及报告 R02、R10 的正文范围。
// 参数 doc 为带物理位置的备案表或定级报告。
// 返回值 与原件行下标对应的可核对章节，其他行为空。
func proofSourceSections(doc Document) []string {
	sections := make([]string, len(doc.Lines))
	section := ""
	for i, line := range doc.Lines {
		text := fieldText(line.Text)
		heading := comparable(headingPrefix.ReplaceAllString(text, ""))
		if doc.Kind == form {
			if proofFormTable.MatchString(text) {
				section = ""
				if strings.HasPrefix(heading, "表四") && strings.Contains(heading, "新技术新应用") {
					section = "form4"
				}
				continue
			}
			if line.FormRow != nil && line.FormRow.Table == 4 {
				section = "form4"
			}
		} else if doc.Kind == report {
			if match := proofReportCode.FindStringSubmatch(text); match != nil {
				section = match[1]
			} else if heading == "定级对象构成" {
				section = "02"
				continue
			} else if strings.HasPrefix(heading, "系统服务描述") {
				section = "10"
				if heading == "系统服务描述" {
					continue
				}
			} else if proofMainHeading.MatchString(text) || section == "10" && headingPrefix.MatchString(text) {
				section = ""
			}
		}
		sections[i] = section
	}
	return sections
}

// certificateContextEvidence 用途 补齐证明审核所需的表四选项、实际部署与服务对象。
// 参数 doc 为带来源范围的主材料。
// 返回值 原件行上可引用的实填证据，不拼接相邻位置。
func certificateContextEvidence(doc Document) []Evidence {
	masked := maskedLinesFor(doc)
	counts := make(map[string]int)
	var refs []Evidence
	for i, section := range proofSectionsFor(doc) {
		line, text := doc.Lines[i], masked[i]
		if line.Location == "" || !filled(text) || line.Matrix != nil || counts[section] >= 6 {
			continue
		}
		switch section {
		case "form4":
			if !containsOne(text, []string{"是否采用云计算", "是否采用大数据", "部署模式",
				"服务模式", "云服务商", "云服务客户", "平台名称", "平台备案", "平台安全等级"}) {
				continue
			}
		case "02":
			if !containsOne(text, []string{"部署", "云计算", "云平台", "政务云", "托管", "大数据平台", "机房"}) {
				continue
			}
		case "10":
			if !containsOne(text, []string{"面向", "服务对象", "支撑", "承载", "服务客户"}) {
				continue
			}
		default:
			continue
		}
		counts[section]++
		refs = append(refs, doc.evidenceAt(line.Location, evidenceQuote(text)))
	}
	return refs
}

var certificateFieldLabels = map[string]string{
	"云平台名称": "cloud_name", "云服务平台名称": "cloud_name", "云计算平台名称": "cloud_name",
	"大数据平台名称": "bigdata_name", "大数据系统名称": "bigdata_name",
	"云平台备案编号": "cloud_number", "云平台备案号": "cloud_number",
	"云服务平台备案编号": "cloud_number", "云计算平台备案编号": "cloud_number",
	"大数据平台备案编号": "bigdata_number", "大数据平台备案号": "bigdata_number",
}

// certificatePlatformFields 用途 提取本机可精确核对的平台名称与编号及原件定位。
// 参数 doc 为实际引用的备案表或定级报告。
// 返回值 按技术与字段分组的本地端实填值，号码只在本地保留。
func certificatePlatformFields(doc Document) map[string][]value {
	fields := make(map[string][]value)
	masked := maskedLinesFor(doc)
	for i, section := range proofSectionsFor(doc) {
		if section != "form4" && section != "02" && section != "10" {
			continue
		}
		key, raw, quote := fieldAt(doc.Lines, i, certificateFieldLabels)
		if key == "" || !filled(raw) || nonActualProtectionText.MatchString(raw) {
			continue
		}
		loc := i
		if quote != fieldText(doc.Lines[i].Text) {
			if !protectionFieldValueFollows(doc.Lines[i].Structure, doc.Lines[i+1].Structure) {
				continue
			}
			loc++
		}
		if strings.HasSuffix(key, "_number") && (!platformNumberToken.MatchString(raw) || !platformNumberDigit.MatchString(raw)) {
			continue
		}
		safe := masked[loc]
		if strings.HasSuffix(key, "_number") {
			safe = maskKnownPlatformNumbers(safe, []string{raw})
		}
		ref := doc.evidenceAt(doc.Lines[loc].Location, evidenceQuote(safe))
		fields[key] = append(fields[key], value{raw, ref})
	}
	return fields
}

// compareCertificateNumbers 用途 仅在同对象、同平台以及双方实填编号明确时在本机比较。
// 参数 finding、index、technology 为待核对发现、本轮出处和对应技术。
// 返回值 已核对、明确矛盾或待核的发现，发布引用不含原始编号。
func compareCertificateNumbers(finding reviewFinding, index map[string]preparedSource, technology string) reviewFinding {
	refs := finding.Evidence
	finding.Kind, finding.Source, finding.Evidence = "pending", "local_rules", nil
	finding.Text = "请核对同一对象、同一平台在备案表和定级报告中实填的备案编号。"
	formDoc, reportDoc := uniqueFilingReportPair(citedFilingDocuments(index, refs))
	if formDoc == nil || reportDoc == nil || !sameDateComparisonObject(*formDoc, *reportDoc) {
		return finding
	}
	choices, _ := anchoredTechnologyFields(*formDoc, technology)
	selected, _ := valuesFor(choices, technologyChoice)
	if !slices.Equal(selected, []string{"yes"}) {
		return finding
	}
	left, right := certificatePlatformFields(*formDoc), certificatePlatformFields(*reportDoc)
	leftNames, _ := valuesFor(left[technology+"_name"], comparable)
	rightNames, _ := valuesFor(right[technology+"_name"], comparable)
	if len(leftNames) != 1 || !slices.Equal(leftNames, rightNames) {
		return finding
	}
	first, firstRef := citedDateValue(left[technology+"_number"], refs)
	second, secondRef := citedDateValue(right[technology+"_number"], refs)
	if first == "" || second == "" {
		return finding
	}
	label := certificateTechnologyLabel(technology)
	finding.Kind = "checked"
	finding.Text = "同一对象的同一" + label + "备案编号已使用双方原件在本机核对一致。"
	if first != second {
		finding.Kind = "cross_defect"
		finding.Text = "同一对象的同一" + label + "备案编号在备案表与定级报告中实填不同。"
	}
	finding.Evidence = []Evidence{firstRef, secondRef}
	return finding
}

// anchoredTechnologyFields 用途 提取确认属于表四的实际技术采用选项和所在位置。
// 参数 doc、technology 为备案表原件及技术类别。
// 返回值 已识别的选项原文，以及是否定位到表四。
func anchoredTechnologyFields(doc Document, technology string) ([]value, bool) {
	var choices []value
	sections := proofSectionsFor(doc)
	for i, section := range sections {
		if section != "form4" {
			continue
		}
		if field, found := filingTechnologyFieldAt(doc, i, technology); found && field.text != "" {
			choices = append(choices, field)
		}
	}
	return choices, slices.Contains(sections, "form4")
}

// filingTechnologyFieldAt 用途 读取一处采用栏并区分无法确认的选项和普通正文。
// 参数 doc、index、technology 为备案表、所在段落和待核技术。
// 返回值 可以复核的实填选项与是否发现该技术采用栏，值不明时保留空值。
func filingTechnologyFieldAt(doc Document, index int, technology string) (value, bool) {
	key, raw, quote := fieldAt(doc.Lines, index, auditFieldLabels)
	line := doc.Lines[index]
	if key != technology {
		label := headingPrefix.ReplaceAllString(fieldText(line.Text), "")
		match := filingTechnologyLabel.FindStringSubmatch(label)
		return value{}, match != nil && auditFieldLabels[match[1]] == technology
	}
	if technologyChoice(raw) == "" {
		return value{}, true
	}
	if quote != fieldText(line.Text) {
		next := doc.Lines[index+1]
		if !protectionFieldValueFollows(line.Structure, next.Structure) {
			return value{}, true
		}
		line = next
	}
	ref := doc.evidenceAt(line.Location, evidenceQuote(fieldText(line.Text)))
	return value{raw, ref}, true
}
