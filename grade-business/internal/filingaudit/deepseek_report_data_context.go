package filingaudit

import (
	"cmp"
	"math/bits"
	"regexp"
	"slices"
	"strings"
)

const (
	carriedDataRuleID        = "carried_data"
	reportDataContextVersion = "summary-report-data-context-v2"
	reportDataCall           = "R03"
	reportCarriedData        = "R04"
	reportBusinessInfo       = "R06"
	reportDataSectionLimit   = 4
)

var reportDataOutlineHeading = regexp.MustCompile(
	`^(?:[（(][一二三四五六七八九十0-9]+[）)]|[一二三四五六七八九十0-9]+(?:[、)）]|[.．](?:[^\p{N}]|$)))`)

var reportDataFields = []string{
	"系统范围", "数据类别", "数据类型", "存储位置", "数据存储", "数据责任", "数据级别",
	"数据使用范围与流转", "数据使用范围", "数据流转", "数据处理环节", "数据规模", "数据量", "数据调用",
}

var reportDataFacets = [][]string{
	{"数据类别", "数据类型", "个人信息", "业务记录", "办件记录"},
	{"存储", "保存", "主库", "备份", "机房", "数据库"},
	{"责任", "负责", "归口", "管理部门"},
	{"数据级别", "一般数据", "重要数据", "核心数据"},
	{"流转", "交换", "推送", "同步", "跨单位", "外发", "传输"},
	{"规模", "数据量", "万条", "增长", "gb", "tb"},
}

type reportDataExcerpt struct {
	index   int
	ref     Evidence
	facets  uint8
	section string
}

// reportDataHeading 用途 识别原件上的承载业务、承载数据和业务信息描述标题及同行正文。
// 参数 raw 为原件当前行。标题可带报告章节编号和排版序号。
// 返回值 归属章节和同行正文，无法确认标题时返回空。
func reportDataHeading(raw string) (section, body string) {
	text := fieldText(raw)
	code := ""
	if match := proofReportCode.FindStringSubmatch(text); match != nil {
		code = "R" + match[1]
		text = strings.TrimLeft(strings.TrimPrefix(text, code), " \t　：:")
	}
	name, body, _ := strings.Cut(strings.Replace(text, "：", ":", 1), ":")
	name = strings.Join(strings.Fields(headingPrefix.ReplaceAllString(name, "")), "")
	switch {
	case name == "承载业务" && (code == "" || code == reportDataCall):
		return reportDataCall, strings.TrimSpace(body)
	case name == "承载数据" && (code == "" || code == reportCarriedData):
		return reportCarriedData, strings.TrimSpace(body)
	case name == "业务信息描述" && (code == "" || code == reportBusinessInfo):
		return reportBusinessInfo, strings.TrimSpace(body)
	}
	return "", ""
}

// endsReportDataSection 用途 在进入其他章节或独立示例范围时停止收集当前章节。
// 参数 text 为原件实填行或标题。
// 返回值 应终止本节范围时为真，已识别的数据字段小节留在现有章节。
func endsReportDataSection(text string) bool {
	if standaloneProtectionExample.MatchString(text) {
		return true
	}
	title := headingPrefix.ReplaceAllString(text, "")
	label, _, _ := strings.Cut(strings.Replace(title, "：", ":", 1), ":")
	label = strings.Join(strings.Fields(label), "")
	if slices.Contains(reportDataFields, label) {
		return false
	}
	if _, _, recognized := protectionSection(strings.Join(strings.Fields(title), "")); recognized {
		return true
	}
	// 大纲编号和表内的独立数量值可能都有小数点，数量不结束章节。
	return proofReportCode.MatchString(text) || reportDataOutlineHeading.MatchString(text) ||
		slices.Contains([]string{"目录", "安全责任", "责任主体", "定级对象构成", "承载业务",
			"最终结论", "定级结论", "附件", "填表说明", "填写说明"}, label)
}

// reportDataExcerpts 用途 从同一份报告按真实章节定位收集脱敏可引用原文。
// 参数 doc 为本次定级报告及其物理位置。
// 返回值 R03 实际调用及 R04、R06 的有界证据，按原件位置排序。
func reportDataExcerpts(doc Document) []reportDataExcerpt {
	if doc.Kind != report {
		return nil
	}
	var masked []string
	candidates := make(map[string][]reportDataExcerpt, 3)
	section := ""
	for i, line := range doc.Lines {
		text := fieldText(line.Text)
		body := text
		if next, inline := reportDataHeading(text); next != "" {
			section, body = next, inline
		} else if strings.HasPrefix(text, "R03-06") {
			section = reportDataCall
		} else if section != "" && endsReportDataSection(text) {
			section = ""
		}
		if section == "" || line.Location == "" || line.Matrix != nil ||
			!filled(body) || nonActualProtectionText.MatchString(body) ||
			section == reportDataCall && !reportDataCallText(body) {
			continue
		}
		if masked == nil {
			masked = maskedLineTexts(doc.Lines)
		}
		quote := evidenceQuote(masked[i])
		if quote != "" {
			candidates[section] = append(candidates[section], reportDataExcerpt{
				index: i, ref: doc.evidenceAt(line.Location, quote),
				facets: reportDataExcerptFacets(quote), section: section,
			})
		}
	}
	selected := slices.Concat(selectReportDataExcerpts(candidates[reportDataCall]),
		selectReportDataExcerpts(candidates[reportCarriedData]), selectReportDataExcerpts(candidates[reportBusinessInfo]))
	slices.SortFunc(selected, func(a, b reportDataExcerpt) int { return cmp.Compare(a.index, b.index) })
	return selected
}

// reportDataExcerptFacets 用途 识别摘录覆盖的取证主题，仅用于证据排序。
// 参数 quote 为实际可发送的脱敏原文。
// 返回值 用于比较不同摘录覆盖面的主题位集合。
func reportDataExcerptFacets(quote string) uint8 {
	var facets uint8
	text := comparable(quote)
	for i, words := range reportDataFacets {
		if containsOne(text, words) {
			facets |= 1 << i
		}
	}
	return facets
}

// selectReportDataExcerpts 用途 在每小节独立额度内优先覆盖不同的实际数据主题。
// 参数 candidates 为按原件顺序收集且可引用的章节摘录。
// 返回值 按主题覆盖优先选出的有界原文。
func selectReportDataExcerpts(candidates []reportDataExcerpt) []reportDataExcerpt {
	if len(candidates) <= reportDataSectionLimit {
		return candidates
	}
	var selected []reportDataExcerpt
	var covered uint8
	for range reportDataSectionLimit {
		best, uncovered := 0, -1
		for i, candidate := range candidates {
			if count := bits.OnesCount8(candidate.facets &^ covered); count > uncovered {
				best, uncovered = i, count
			}
		}
		selected = append(selected, candidates[best])
		covered |= candidates[best].facets
		candidates = slices.Delete(candidates, best, best+1)
	}
	return selected
}

// appendSummaryReportDataSources 用途 为 R03 调用、R04、R06 保留原文并复用已有引用。
// 参数 files、sources、index 为实际终审材料、已有脱敏来源和其原件位置索引。
// 返回值 可供承载数据核验的章节依据以及原有规则来源。
func appendSummaryReportDataSources(files []reviewedDocument, sources []preparedSource,
	index map[Evidence]string,
) []preparedSource {
	positions := make(map[string]int, len(sources))
	for i, source := range sources {
		positions[source.Prompt.ID] = i
	}
	for _, file := range files {
		for _, item := range reportDataExcerpts(file.doc) {
			if i, exists := positions[index[item.ref]]; exists &&
				(sources[i].Prompt.DataSection == "" || sources[i].Prompt.DataSection == item.section) {
				sources[i].Prompt.DataSection = item.section
				sources[i].Prompt.ProtectionContext = sources[i].Prompt.ProtectionContext ||
					item.section == reportBusinessInfo
				continue
			}
			entry := aiSource(len(sources)+1, file.doc, item.ref.Location)
			entry.Prompt.Text, entry.Prompt.RuleID = item.ref.Quote, carriedDataRuleID
			entry.Prompt.DataSection, entry.Ref = item.section, item.ref
			if item.section == reportDataCall {
				entry.Prompt.BusinessSection = carriedBusiness
			}
			entry.Prompt.ProtectionContext = item.section == reportBusinessInfo
			positions[entry.Prompt.ID] = len(sources)
			index[item.ref] = entry.Prompt.ID
			sources = append(sources, entry)
		}
	}
	return sources
}

// summaryReportDataContextPrompt 用途 说明已定位 R04、R06 证据的审核边界。
// 参数 sources、rules 为本轮实际终审的原件依据和审核范围。
// 返回值 承载数据规则有可引用上下文时返回本轮提示，否则为空。
func summaryReportDataContextPrompt(sources []preparedSource, rules []Rule) string {
	if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == carriedDataRuleID }) ||
		!slices.ContainsFunc(sources, func(source preparedSource) bool { return source.Prompt.DataSection != "" }) {
		return ""
	}
	return "\n承载数据使用 dataSection 标记的报告原文核对 R03 调用与 R04 流转，以及 R04、R06 的数据描述。" +
		"仅在同一原件、同一定级对象和同一类数据范围内比较，分别核对存储用途、责任、流转、级别和规模。" +
		"这些原文是定位摘录，未出现的段落或字段仍按待核范围处理。"
}
