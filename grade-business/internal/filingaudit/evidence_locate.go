package filingaudit

import (
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

const (
	evidenceVerified           = "verified"
	evidenceUnverifiable       = "unverifiable"
	evidenceNotChecked         = "not_checked"
	evidenceLocationIssueField = "evidence_location"
)

// EvidenceLocationCounts 记录终审批次去重后的引文回查计数，不包含原文。
type EvidenceLocationCounts struct {
	Verified     int
	Unverifiable int
	NotChecked   int
}

type evidenceLocator struct {
	documents map[materialKey]*evidenceDocumentText
	statuses  map[Evidence]string
}

type evidenceDocumentText struct {
	pdf       bool
	ordered   []orderedEvidenceLine
	locations map[string][]string
	wordCells map[WordEvidenceAnchor][]string
	cellAt    map[string]WordEvidenceAnchor
	wordAt    map[string]WordEvidenceAnchor
	// rowCells 保存同一物理表行的单元格顺序，用于回查跨列的表格引文。
	rowCells map[string][]WordEvidenceAnchor
}

// LocateEvidence 用途 在已解析的同一材料范围内回查已发布规则的引文。
// 参数 docs 为本批实际读取的原件，results 为待标注的规则结果。
// 返回值 仅引文状态有变化的规则结果副本，业务结论及原有引文保持原样。
func LocateEvidence(docs []Document, results []Result) []Result {
	locator := newEvidenceLocator(docs)
	results = slices.Clone(results)
	locator.locateResults(results)
	return results
}

// PublishEvidenceLocations 用途 标注终审输出并追加需要人工回查引文的独立待核项。
// 参数 docs 为原件，checks、coverage、issues 为尚未持久化的规则、覆盖和问题。
// 返回值 补齐待核项的问题列表和去重引文计数；原有规则、覆盖状态及问题判定不变。
func PublishEvidenceLocations(docs []Document, checks []Result, coverage *Coverage,
	issues []Issue,
) ([]Issue, EvidenceLocationCounts) {
	locator := newEvidenceLocator(docs)
	locator.locateResults(checks)
	for i := range issues {
		issues[i].Evidence = DeduplicateAndSortEvidence(locator.locate(issues[i].Evidence))
	}
	if coverage != nil {
		for i := range coverage.Subchecks {
			item := &coverage.Subchecks[i]
			item.Evidence = DeduplicateAndSortEvidence(locator.locate(item.Evidence))
		}
	}
	return appendUnlocatedEvidenceIssues(issues, checks), locator.counts()
}

// newEvidenceLocator 用途 建立同附件、同归档成员、同合订范围的实际原文索引。
// 参数 docs 为与本次终审对应的材料。
// 返回值 可按引文范围重复核查的索引；脱敏后无法唯一定位的材料不参与回查。
func newEvidenceLocator(docs []Document) *evidenceLocator {
	locator := &evidenceLocator{
		documents: make(map[materialKey]*evidenceDocumentText, len(docs)),
		statuses:  make(map[Evidence]string),
	}
	for _, doc := range docs {
		if doc.AttachmentID == "" {
			continue
		}
		key := redactEvidence(doc.evidenceAt("", "")).materialKey()
		if _, exists := locator.documents[key]; exists {
			locator.documents[key] = nil
			continue
		}
		locator.documents[key] = indexEvidenceDocumentText(doc)
	}
	return locator
}

// indexEvidenceDocumentText 用途 按原始位置登记文字，并保留 Word 物理单元格对应关系。
// 参数 doc 为同一附件成员及范围中已解析的材料。
// 返回值 用于按位置取字的索引，不复制文档正文。
func indexEvidenceDocumentText(doc Document) *evidenceDocumentText {
	extension := strings.ToLower(path.Ext(doc.FileName))
	index := &evidenceDocumentText{
		pdf:       extension == ".pdf",
		locations: make(map[string][]string),
		wordCells: make(map[WordEvidenceAnchor][]string),
		cellAt:    make(map[string]WordEvidenceAnchor),
		wordAt:    make(map[string]WordEvidenceAnchor),
		rowCells:  make(map[string][]WordEvidenceAnchor),
	}
	for _, line := range doc.Lines {
		location := line.Location
		if index.pdf {
			location = normalizedPageLocation(location)
		}
		index.ordered = append(index.ordered, orderedEvidenceLine{location: location, text: line.Text})
		index.locations[location] = append(index.locations[location], line.Text)
		word := extension == ".docx" || extension == ".doc"
		if word {
			index.wordAt[location] = displayWordAnchor(line)
		}
		if cell := line.Structure; word && cell != nil &&
			cell.Table > 0 && cell.Row > 0 && cell.Column > 0 {
			anchor := WordEvidenceAnchor{Table: cell.Table, Row: cell.Row, Column: cell.Column}
			index.cellAt[location] = anchor
			index.wordCells[anchor] = append(index.wordCells[anchor], line.Text)
			key := wordRowKey(anchor)
			if !slices.Contains(index.rowCells[key], anchor) {
				index.rowCells[key] = append(index.rowCells[key], anchor)
			}
		}
	}
	return index
}

// locateResults 用途 为规则直接引文、图文对照、行业和保存的问题引文附同一回查口径。
// 参数 checks 为需要附上引文状态的规则结果。
// 返回值 无；替换的引文切片不会改写此前的原件、检查点或模型输入。
func (locator *evidenceLocator) locateResults(checks []Result) {
	for i := range checks {
		check := &checks[i]
		check.Evidence = DeduplicateAndSortEvidence(locator.locate(check.Evidence))
		check.TopologyComparisons = slices.Clone(check.TopologyComparisons)
		for j := range check.TopologyComparisons {
			comparison := &check.TopologyComparisons[j]
			comparison.Evidence = locator.locate(comparison.Evidence)
		}
		if check.Industry != nil && check.Industry.Evidence != nil {
			industry := *check.Industry
			ref := locator.locate([]Evidence{*industry.Evidence})[0]
			industry.Evidence = &ref
			check.Industry = &industry
		}
		check.Issues = slices.Clone(check.Issues)
		for j := range check.Issues {
			check.Issues[j].Evidence = locator.locate(check.Issues[j].Evidence)
		}
	}
}

// locate 用途 给每条引文标注回查状态，重复投影共用一次核验。
// 参数 refs 为规则或问题携带的原件引用。
// 返回值 保留原内容和坐标的标注副本。
func (locator *evidenceLocator) locate(refs []Evidence) []Evidence {
	located := slices.Clone(refs)
	for i, ref := range located {
		sectionEmpty := false
		if refined, ok := locator.rollAndFallback(ref); ok {
			located[i] = refined
			ref = refined
			sectionEmpty = refined.VerificationStatus == evidenceUnverifiable
		}
		key := redactEvidence(ref)
		key.WordAnchor = WordEvidenceAnchor{}
		key.HighlightSnippet, key.AnchorRole = "", ""
		key.VerificationStatus = ""
		status, known := locator.statuses[key]
		if !known {
			status = locator.verificationStatus(key)
			locator.statuses[key] = status
		}
		if sectionEmpty {
			status = evidenceUnverifiable
		}
		result := &located[i]
		result.VerificationStatus = status
		if doc := locator.documents[key.materialKey()]; doc != nil {
			if anchor := doc.wordAt[ref.Location]; anchor.Paragraph > 0 {
				result.WordAnchor = anchor
				if status == evidenceVerified {
					result.HighlightSnippet = wordHighlightSnippet(ref, doc.locations[ref.Location])
					if result.HighlightSnippet == "" {
						result.HighlightSnippet = wordHighlightSnippet(ref, doc.wordCells[doc.cellAt[ref.Location]])
					}
				}
			}
		}
	}
	return located
}

// verificationStatus 用途 分开标识文本命中、文本无法定位和不适用文本回查的依据。
// 参数 ref 为带材料归属和原件位置的脱敏引文。
// 返回值 对应引文范围的核验状态。
func (locator *evidenceLocator) verificationStatus(ref Evidence) string {
	if ref.Kind != "" || !ref.HasDirectQuote() {
		return evidenceNotChecked
	}
	quote := strings.TrimSuffix(strings.TrimSpace(ref.Quote), "…")
	quote = normalizedEvidenceText(quote)
	if quote == "" {
		return evidenceNotChecked
	}
	doc := locator.documents[ref.materialKey()]
	if doc != nil && doc.matches(ref.Location, quote) {
		return evidenceVerified
	}
	return evidenceUnverifiable
}

// matches 用途 在原件位置或同一物理单元格连续原文中匹配。
// 参数 location 为引用位置，quote 为已归一化的非空引文。
// 返回值 同范围实际原文包含该连续引文时为真。
func (doc *evidenceDocumentText) matches(location, quote string) bool {
	if location == "" {
		return false
	}
	if doc.pdf {
		return doc.matchesPDF(location, quote)
	}
	if containsEvidenceText(quote, doc.locations[location]) {
		return true
	}
	cell, known := doc.cellAt[location]
	if !known {
		// 旧版 Word 没有单元格坐标，按相邻段落回查表单标签与取值。
		return doc.matchesParagraphWindow(location, quote)
	}
	if containsEvidenceText(quote, doc.wordCells[cell]) {
		return true
	}
	return doc.matchesRow(cell, quote)
}

// matchesRow 用途 在同一物理表行内按列顺序回查跨列的表格字段引文。
// 参数 anchor 为引文所在单元格，quote 为已归一化的非空引文。
// 返回值 同一行相邻列拼合后包含该引文时为真；不同行仍不匹配。
func (doc *evidenceDocumentText) matchesRow(anchor WordEvidenceAnchor, quote string) bool {
	anchors := slices.Clone(doc.rowCells[wordRowKey(anchor)])
	if len(anchors) < 2 {
		return false
	}
	sort.Slice(anchors, func(i, j int) bool { return anchors[i].Column < anchors[j].Column })
	var lines []string
	for _, item := range anchors {
		lines = append(lines, doc.wordCells[item]...)
	}
	return containsEvidenceText(quote, lines)
}

// matchesParagraphWindow 用途 在相邻段落范围内回查跨段的表单引文。
// 参数 location 为引文段落，quote 为已归一化的非空引文。
// 返回值 相邻两到四段拼合后包含该引文时为真；段落号无法解析或引文过短时不做回退。
func (doc *evidenceDocumentText) matchesParagraphWindow(location, quote string) bool {
	number := paragraphNumber(location)
	if number == 0 || len([]rune(quote)) < 6 {
		return false
	}
	for width := 2; width <= 4; width++ {
		for start := number - width + 1; start <= number; start++ {
			if start < 1 {
				continue
			}
			parts := make([][]string, 0, width)
			complete := true
			for offset := 0; offset < width; offset++ {
				lines, exists := doc.locations[paragraphEvidenceLocation(start+offset)]
				if !exists {
					complete = false
					break
				}
				parts = append(parts, lines)
			}
			if complete && containsEvidenceText(quote, parts...) {
				return true
			}
		}
	}
	return false
}

// paragraphNumber 用途 读取段落标签中的正整数段号。
// 参数 location 为段落定位。
// 返回值 段号；不是单一段落标签时为零。
func paragraphNumber(location string) int {
	match := paragraphEvidencePattern.FindStringSubmatch(strings.TrimSpace(location))
	if len(match) != 2 {
		return 0
	}
	number, err := strconv.Atoi(match[1])
	if err != nil || number < 1 {
		return 0
	}
	return number
}

// paragraphEvidenceLocation 用途 生成与 Word 解析输出一致的段定位。
// 参数 number 为段号。
// 返回值 可与该段正文关联的标签。
func paragraphEvidenceLocation(number int) string {
	return "第 " + strconv.Itoa(number) + " 段"
}

// paragraphEvidencePattern 匹配 Word 段落定位标签。
var paragraphEvidencePattern = regexp.MustCompile(`^第\s*([0-9]+)\s*段$`)

// wordRowKey 用途 生成物理表行的稳定索引键。
// 参数 anchor 为单元格坐标。
// 返回值 可区分不同表格和行号的键。
func wordRowKey(anchor WordEvidenceAnchor) string {
	return strconv.Itoa(anchor.Table) + ":" + strconv.Itoa(anchor.Row)
}

// matchesPDF 用途 在实际页及其前后各一页回查，允许引文跨一个页界。
// 参数 location 为引用的物理页，quote 为已归一化的非空引文。
// 返回值 实际存在的页或一个相邻两页范围内命中时为真。
func (doc *evidenceDocumentText) matchesPDF(location, quote string) bool {
	page := evidencePageNumber(location)
	current, exists := doc.locations[normalizedPageLocation(location)]
	if !exists {
		return false
	}
	if containsEvidenceText(quote, current) {
		return true
	}
	if page == 0 {
		return false
	}
	previous := doc.locations[pdfEvidenceLocation(page-1)]
	next := doc.locations[pdfEvidenceLocation(page+1)]
	return containsEvidenceText(quote, previous, current) || containsEvidenceText(quote, current, next)
}

// normalizedPageLocation 用途 统一物理页标签中的版式空白。
// 参数 location 为解析或引文提供的原件位置。
// 返回值 可用于已解析页索引的定位；非独立页标签保持原样。
func normalizedPageLocation(location string) string {
	if page := evidencePageNumber(location); page != 0 {
		return pdfEvidenceLocation(page)
	}
	return location
}

// evidencePageNumber 用途 读取物理页面标签中的正整数页码。
// 参数 location 为可能包含页码的引用位置。
// 返回值 页码，位置不是单页时为零。
func evidencePageNumber(location string) int {
	location = strings.TrimSpace(location)
	if !issuePageLocation.MatchString(location) {
		return 0
	}
	number := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(location, "第"), "页"))
	page, err := strconv.Atoi(number)
	if err != nil {
		return 0
	}
	return page
}

// pdfEvidenceLocation 用途 生成与 PDF 解析输出一致的页定位。
// 参数 page 为物理页序号。
// 返回值 可与该页正文关联的标签。
func pdfEvidenceLocation(page int) string { return "第 " + strconv.Itoa(page) + " 页" }

// containsEvidenceText 用途 按原有顺序在一个连续位置范围内回查脱敏后的引文。
// 参数 quote 为归一引文，parts 为同一定位或相邻页的原文行。
// 返回值 原件范围内存在连续匹配时为真。
func containsEvidenceText(quote string, parts ...[]string) bool {
	var text strings.Builder
	for _, lines := range parts {
		for _, line := range lines {
			text.WriteString(line)
			text.WriteByte('\n')
		}
	}
	joined := normalizedEvidenceText(text.String())
	if strings.Contains(joined, quote) {
		return true
	}
	// 表单引文常省略冒号、顿号等标点，按去标点文本再比一次。
	compact := compactEvidenceText(quote)
	if len([]rune(compact)) < 4 {
		return false
	}
	return strings.Contains(compactEvidenceText(joined), compact)
}

// evidenceIgnoredPunctuation 是不会改变字段含义的标点，小数点、连字符和标识大小写不在此列。
const evidenceIgnoredPunctuation = `：:，,；;、（）()【】[]{}“”‘’"'`

// compactEvidenceText 用途 去掉可忽略标点，便于匹配省略标点的表单引文。
// 参数 text 为已归一化的原文或引文。
// 返回值 保留小数点、连字符和字母大小写的紧凑文本。
func compactEvidenceText(text string) string {
	return strings.Map(func(char rune) rune {
		switch {
		case strings.ContainsRune(evidenceIgnoredPunctuation, char):
			return -1
		case strings.ContainsRune(evidenceCheckedMarker, char):
			return '√'
		case strings.ContainsRune(evidenceUncheckedMarker, char):
			return '□'
		default:
			return char
		}
	}, text)
}

// evidenceCheckedMarker 是表单中的已勾选标记，比较时统一为 √。
const evidenceCheckedMarker = "☑✓✔√■☒⊠"

// evidenceUncheckedMarker 是表单中的未勾选方框，比较时统一为 □。
// 勾选与未勾选保持区分，避免把未选中的选项当成已选中的证据。
const evidenceUncheckedMarker = "□☐▢"

// normalizedEvidenceText 用途 复用送审脱敏和全半角转换，统一引用符号和排版空白。
// 参数 text 为原文或公开引文。
// 返回值 本地比较键，保留小数点、编号标点及标识大小写。
func normalizedEvidenceText(text string) string {
	text = maskPersonalData(width.Fold.String(text))
	return strings.Map(func(char rune) rune {
		switch {
		case unicode.IsSpace(char) || unicode.Is(unicode.Cf, char):
			return -1
		case strings.ContainsRune("“”„‟「」『』", char):
			return '"'
		case strings.ContainsRune("‘’‚‛", char):
			return '\''
		default:
			return char
		}
	}, text)
}

// appendUnlocatedEvidenceIssues 用途 给存在未找到文本引文的通过或不通过规则追加独立复核项。
// 参数 issues 为已发布问题，checks 为已标注的规则结论。
// 返回值 每条受影响规则至多追加一个待核项，保持其原有判定。
func appendUnlocatedEvidenceIssues(issues []Issue, checks []Result) []Issue {
	published := issues
	for _, check := range checks {
		if check.Status != "pass" && check.Status != "fail" {
			continue
		}
		missing := unlocatedRuleEvidence(check, published)
		if len(missing) == 0 {
			continue
		}
		message := "有引文未在对应原件范围内定位，请人工核对引文出处。"
		if check.Status == "fail" {
			message = "模型明确给出缺陷，但引文未在对应原件范围内定位；请人工核对后方可结清。"
		}
		issue := IdentifyIssue(RedactIssue(Issue{RuleID: check.RuleID, Field: evidenceLocationIssueField,
			Kind: "pending", Status: "pending", Source: "local_rules", Evidence: missing,
			Message: message}))
		if !slices.ContainsFunc(issues, func(existing Issue) bool { return existing.ID == issue.ID }) {
			issues = append(issues, issue)
		}
	}
	return issues
}

// unlocatedRuleEvidence 用途 汇集支持该条结论或已发布问题的全部未定位引文。
// 参数 check 为通过或不通过的规则，issues 为已经发布的同批问题。
// 返回值 去重后的待核引文，不包括旧的引文复核警示。
func unlocatedRuleEvidence(check Result, issues []Issue) []Evidence {
	var missing []Evidence
	missing = appendUnlocatedRefs(missing, check.Evidence)
	for _, comparison := range check.TopologyComparisons {
		missing = appendUnlocatedRefs(missing, comparison.Evidence)
	}
	if check.Industry != nil && check.Industry.Evidence != nil {
		missing = appendUnlocatedRefs(missing, []Evidence{*check.Industry.Evidence})
	}
	for _, issue := range issues {
		if issue.RuleID == check.RuleID && issue.Field != evidenceLocationIssueField {
			missing = appendUnlocatedRefs(missing, issue.Evidence)
		}
	}
	return missing
}

// appendUnlocatedRefs 用途 合并同条规则的未定位引文，避免重复显示相同依据。
// 参数 missing 为已收集引文，refs 为新增待检查的引用。
// 返回值 保持原顺序的未定位引文列表。
func appendUnlocatedRefs(missing, refs []Evidence) []Evidence {
	for _, ref := range refs {
		if ref.VerificationStatus == evidenceUnverifiable && !slices.Contains(missing, ref) {
			missing = append(missing, ref)
		}
	}
	return missing
}

// counts 用途 汇总单批已核对的唯一范围与引文组合。
// 参数 无。
// 返回值 可用于试运行采样的三级计数。
func (locator *evidenceLocator) counts() EvidenceLocationCounts {
	var counts EvidenceLocationCounts
	for _, status := range locator.statuses {
		switch status {
		case evidenceVerified:
			counts.Verified++
		case evidenceUnverifiable:
			counts.Unverifiable++
		case evidenceNotChecked:
			counts.NotChecked++
		}
	}
	return counts
}
