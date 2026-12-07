package filingaudit

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// IssueReviewLocation 是供人工检查的原件范围，Quote 始终为空。
type IssueReviewLocation struct {
	Evidence
	Label string `json:"label"`
}

var issueFormTable = regexp.MustCompile(`表[一二三四五六]\s*[0-9０-９]{2}(?:[^0-9０-９]|$)`)
var issuePageLocation = regexp.MustCompile(`^第\s*[1-9][0-9]*\s*页$`)
var issueWordParagraphMention = regexp.MustCompile(
	`(?:(定级报告|备案表)(?:的|中)?\s*)?第\s*([1-9][0-9]{0,5})\s*段`)
var issueWordQuote = regexp.MustCompile(`“([^”]+)”|「([^」]+)」|"([^"]+)"|([。！？；])`)
var issueReportHeadings = func() map[string]string {
	sections := regexp.MustCompile(`(?m)^(R(?:0[1-9]|1[0-4])) (.+?) →`)
	headings := make(map[string]string, 14)
	for _, match := range sections.FindAllStringSubmatch(classificationReportReviewPrompt, -1) {
		headings[match[1]] = comparable(headingPrefix.ReplaceAllString(match[2], ""))
	}
	return headings
}()

type issueReviewTarget struct {
	kind, label, code, table, date string
	opening                        bool
}

// AttachIssueReviewLocations 用途 为可确定原件归属的待核项增加导航线索。
// 参数 docs、issues 为本批原件快照和审核事项，load 按需读取快照对应的历史原件。
// 返回值 无。原有证据、意见和问题标识保持不变。
func AttachIssueReviewLocations(docs []Document, issues []Issue, load func(Document) []Line) {
	loaded := make(map[materialKey][]Line)
	for i := range issues {
		issue := &issues[i]
		if issue.Status != "pending" || issue.Source == "human" || strings.Contains(issue.Message, crossObjectReviewNote) {
			continue
		}
		for _, target := range issueReviewTargets(*issue) {
			doc, ok := issueReviewDocument(docs, target.kind)
			if !ok || issueHasReviewEvidence(*issue, doc, target) {
				continue
			}
			key := redactEvidence(doc.evidenceAt("", "")).materialKey()
			rangeIndex := slices.IndexFunc(issue.ReviewLocations, func(ref IssueReviewLocation) bool {
				return ref.materialKey() == key
			})
			if rangeIndex >= 0 && issue.ReviewLocations[rangeIndex].Location != "" {
				continue
			}
			cues := issueWordCues(issue.Message, target.kind)
			if len(cues) != 0 && load != nil && len(doc.Lines) == 0 && issueReviewIsWord(doc) {
				if _, cached := loaded[key]; !cached {
					loaded[key] = load(doc)
				}
				doc.Lines = loaded[key]
			}
			if locations := verifiedIssueWordLocations(doc, cues, target.label); len(locations) != 0 {
				if rangeIndex >= 0 {
					issue.ReviewLocations = slices.Replace(issue.ReviewLocations, rangeIndex, rangeIndex+1, locations...)
				} else {
					issue.ReviewLocations = append(issue.ReviewLocations, locations...)
				}
				continue
			}
			if rangeIndex >= 0 {
				continue
			}
			position := issueReviewPosition(doc, target)
			ref := redactEvidence(doc.evidenceAt(position, ""))
			issue.ReviewLocations = append(issue.ReviewLocations, IssueReviewLocation{Evidence: ref, Label: target.label})
		}
	}
}

type issueWordCue struct {
	location string
	quotes   []string
}

// issueWordCues 用途 从摘要中读取已明确材料归属的段号和该段引述。
// 参数 text 为摘要，kind 为本轮核对的材料类别。
// 返回值 候选段落及连续引述，未指明材料或未引用原话时忽略。
func issueWordCues(text, kind string) []issueWordCue {
	var cues []issueWordCue
	current := ""
	matches := issueWordParagraphMention.FindAllStringSubmatchIndex(text, 12)
	for i, ref := range matches {
		if ref[2] >= 0 {
			current = form
			if text[ref[2]:ref[3]] == "定级报告" {
				current = report
			}
		}
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		quotes, sentenceEnded := issueWordClauseQuotes(text[ref[1]:end])
		if current == kind && len(quotes) != 0 {
			cues = append(cues, issueWordCue{"第 " + text[ref[4]:ref[5]] + " 段", quotes})
		}
		if sentenceEnded {
			current = ""
		}
	}
	return cues
}

// issueWordClauseQuotes 用途 读取同一句内对段落的明确引述，保留引号内部的句末标点。
// 参数 clause 为段号之后直至下一段号的摘要文字。
// 返回值 可供核验的引述和句子是否已结束。
func issueWordClauseQuotes(clause string) ([]string, bool) {
	var quotes []string
	for _, match := range issueWordQuote.FindAllStringSubmatch(clause, -1) {
		if match[4] != "" {
			return quotes, true
		}
		quote := comparable(match[1] + match[2] + match[3])
		if len([]rune(quote)) >= 4 {
			quotes = append(quotes, quote)
		}
	}
	return quotes, false
}

// issueReviewIsWord 用途 确认复核材料支持 Word 段落定位。
// 参数 doc 为预审批次中的目标原件。
// 返回值 DOC 或 DOCX 材料为真。
func issueReviewIsWord(doc Document) bool {
	switch strings.ToLower(path.Ext(doc.FileName)) {
	case ".doc", ".docx":
		return true
	default:
		return false
	}
}

// verifiedIssueWordLocations 用途 在对应 Word 原件核验摘要段号及全部有效引述。
// 参数 doc、cues、label 为实际原件、候选段落和复核入口名称。
// 返回值 核验通过的原文位置，可导航但不作为审核证据。
func verifiedIssueWordLocations(doc Document, cues []issueWordCue, label string) []IssueReviewLocation {
	if len(cues) == 0 || !issueReviewIsWord(doc) {
		return nil
	}
	var locations []IssueReviewLocation
	for _, cue := range cues {
		for _, line := range doc.Lines {
			if line.Location != cue.location {
				continue
			}
			text := comparable(fieldText(line.Text))
			if !slices.ContainsFunc(cue.quotes, func(quote string) bool { return !strings.Contains(text, quote) }) {
				evidence := redactEvidence(doc.evidenceAt(line.Location, ""))
				evidence.WordAnchor = originalWordAnchor(line)
				ref := IssueReviewLocation{Evidence: evidence, Label: label}
				if !slices.Contains(locations, ref) {
					locations = append(locations, ref)
				}
			}
			break
		}
	}
	return locations
}

// issueReviewTargets 用途 从实际字段标识和明确的原件称谓区分待核侧。
// 参数 issue 为待人工查阅的事项。
// 返回值 可尝试查阅的备案表、定级报告或双方范围。
func issueReviewTargets(issue Issue) []issueReviewTarget {
	switch issue.Field {
	case crossDateFieldPrefix + "classification_date":
		return []issueReviewTarget{
			{kind: form, label: "核查备案表定级日期", table: "表三"},
			{kind: report, label: "核查报告定级日期", date: "classification_date"},
		}
	case crossDateFieldPrefix + "commission_date":
		return []issueReviewTarget{
			{kind: form, label: "核查备案表投运日期", table: "表二"},
			{kind: report, label: "核查报告投运日期", date: "commission_date"},
		}
	}
	text := issue.Place + " " + issue.Message
	code := issueCode.FindString(issue.Code + " " + text)
	opening := containsOne(text, []string{"报告标题", "报告封面"}) ||
		strings.Contains(text, "定级报告") && containsOne(text, []string{"标题", "封面"})
	var targets []issueReviewTarget
	if code != "" || opening || strings.Contains(text, "定级报告") {
		label := "查阅定级报告"
		if opening {
			label = "核查报告标题"
		} else if code != "" {
			label = "核查报告 " + code
		}
		targets = append(targets, issueReviewTarget{kind: report, label: label, code: code, opening: opening})
	}
	tableField := []rune(issueFormTable.FindString(text))
	if len(tableField) >= 2 {
		table := string(tableField[:2])
		targets = append(targets, issueReviewTarget{kind: form, label: "核查备案" + table, table: table})
	} else if strings.Contains(text, "备案表") {
		targets = append(targets, issueReviewTarget{kind: form, label: "查阅备案表"})
	}
	return targets
}

// issueReviewDocument 用途 从原件快照选择唯一可预览的目标材料。
// 参数 docs、kind 为当前批次的材料及待核侧材料类别。
// 返回值 唯一的原件范围及能否安全归属，多份同类材料时保留歧义。
func issueReviewDocument(docs []Document, kind string) (Document, bool) {
	var found Document
	for _, doc := range docs {
		if doc.Kind != kind || doc.AttachmentID == "" || doc.FileName == "" {
			continue
		}
		if found.AttachmentID != "" && found.materialKey() != doc.materialKey() {
			return Document{}, false
		}
		found = doc
	}
	switch strings.ToLower(path.Ext(found.FileName)) {
	case ".doc", ".docx":
		return found, true
	case ".pdf":
		return found, !strings.Contains(found.FileName, " / ")
	default:
		return Document{}, false
	}
}

// issueHasReviewEvidence 用途 在原件已具备可打开的定位时避免重复提供同侧导航。
// 参数 issue、doc、target 为已有事项、目标原件和所需核验范围。
// 返回值 原有引用已经定位目标侧且无需另看报告开头时为真。
func issueHasReviewEvidence(issue Issue, doc Document, target issueReviewTarget) bool {
	if target.opening {
		return false
	}
	return slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
		location, _, _ := strings.Cut(ref.Location, " · ")
		return ref.materialKey() == doc.materialKey() && (ref.WordAnchor.Paragraph > 0 ||
			originalWordParagraph.MatchString(location) || issuePageLocation.MatchString(ref.Location))
	})
}

// issueReviewPosition 用途 在已辨认原件中寻找可靠的复核起点。
// 参数 doc、target 为原件和目标区域。
// 返回值 实际存在的唯一原段或物理页，无法精确定位时为空。
func issueReviewPosition(doc Document, target issueReviewTarget) string {
	if target.date != "" {
		fields := crossMaterialDateFields(doc)[target.date]
		if len(fields) == 1 {
			return fields[0].source.Location
		}
		return ""
	}
	heading := issueReportHeadings[target.code]
	var found string
	for _, line := range doc.Lines {
		if !originalWordParagraph.MatchString(line.Location) && !issuePageLocation.MatchString(line.Location) {
			continue
		}
		if target.opening {
			return line.Location
		}
		text := comparable(headingPrefix.ReplaceAllString(fieldText(line.Text), ""))
		section := heading != "" && text == heading ||
			target.code == "R14" && text == reportConclusionTitle
		table := target.table != "" && strings.HasPrefix(text, target.table) && filingTableNumber(text) != 0
		if section || table {
			if found != "" && found != line.Location {
				return ""
			}
			found = line.Location
		}
	}
	return found
}
