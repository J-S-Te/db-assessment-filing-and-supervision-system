package filingaudit

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
)

var formalFilingInventoryTitle = regexp.MustCompile(
	`^(?:附件[二2])?(?:网络安全等级保护)?备案表(?:[（(]?20[0-9]{2}版[）)]?)?$`)
var partialFilingInventoryTitle = regexp.MustCompile(
	`^(?:(?:本次|本文件|本材料|本件|本附件|本册|本文档|本卷)?(?:仅|只)(?:上传|提交|提供|收到|包含|包括|收录|附)(?:了)?(?:部分|节选|摘录|表[一二三四五六1-6])|(?:备案表)?(?:节选|摘录|表格片段)(?:[:：]|$))` +
		`|(?:表[一二三四五六1-6](?:(?:至|到|[-—~～])表?[一二三四五六1-6])?|其余(?:备案)?表(?:格)?)(?:部分)?(?:另附|另册|另(?:行)?(?:提交|提供|上传))`)

type filingTableSheet struct {
	doc    *Document
	group  filingSubcheckRows
	ref    Evidence
	object filingBranchObject
}

type filingTableInventory struct {
	primary       *Document
	cover         Evidence
	sheets        [7][]filingTableSheet
	unrecognized  [7]bool
	complete      bool
	unitKnown     bool
	multipleUnits bool
}

type filingDeclaredPopulation struct {
	total      int
	known      bool
	byGrade    [6]int
	gradesRead bool
	refs       []Evidence
}

type filingInventoryObject struct {
	id       filingBranchObject
	label    string
	level    string
	levelRef []Evidence
	tech     string
	techRef  []Evidence
	data     []Document
}

// readFilingTableInventory 用途 收集同一备案批次的物理表和可核原件范围。
// 参数 docs、unit 为当前原件快照及备案绑定的单位。
// 返回值 汇总的实际物理表、封面和影响缺表判定的范围。
func readFilingTableInventory(docs []Document, unit Unit) filingTableInventory {
	inventory := filingTableInventory{unitKnown: strings.TrimSpace(unit.Name) != ""}
	units := make(map[string]bool)
	blocked := false
	for i := range docs {
		doc := &docs[i]
		if doc.Kind != form {
			if doc.Kind != report && !IsSupplementalMaterial(doc.Kind) && doc.UnreadableReason != "" {
				blocked = true
			}
			continue
		}
		if inventory.primary == nil {
			inventory.primary = doc
		}
		groups := filingSubcheckTables(*doc, 1, 2, 3, 4, 5, 6)
		cover, captions, uncertain := filingInventoryBounds(*doc, groups)
		blocked = blocked || uncertain
		if legacyTextFilingForm(*doc) {
			groups = appendLegacyBodySheets(*doc, groups)
		}
		if inventory.cover.Location == "" && cover.Location != "" {
			inventory.cover, inventory.primary = cover, doc
			inventory.complete = distinctFilingTableTypes(groups) >= 2
		}
		recordInventorySheets(&inventory, doc, groups, captions, units)
	}
	inventory.multipleUnits = len(units) > 1
	inventory.unitKnown = inventory.unitKnown || len(units) == 1
	inventory.complete = inventory.complete && !blocked && !inventory.multipleUnits
	assignSubmittedTableThree(&inventory, docs)
	return inventory
}

// sameSubmittedFilingObject 用途 以已提交的唯一表二、表三及报告名称和单位认定对象范围。
// 参数 filing、reportDoc 为不同物理来源的备案表和报告。
// 返回值 两张物理表能归属于同一实交对象且报告身份一致时为真。
func sameSubmittedFilingObject(filing, reportDoc Document) bool {
	if !separateMaterialSources(filing.evidenceAt("", ""), reportDoc.evidenceAt("", "")) ||
		(!semanticSameNamedUnit(filing, reportDoc) && !semanticSinglePairName(filing, reportDoc)) {
		return false
	}
	objectTables, gradeTables := filingSubcheckTables(filing, 2), filingSubcheckTables(filing, 3)
	if len(objectTables) != 1 || len(gradeTables) != 1 ||
		objectTables[0].table.page >= gradeTables[0].table.page {
		return false
	}
	object := filingBranchObjectAt(filing, objectTables[0])
	return object.name != "" && gradeTableMatchesObject(filing, gradeTables[0], object)
}

// assignSubmittedTableThree 用途 用已配对的报告确认同一备案表内未重复标注对象的表三。
// 参数 inventory 为表格清单，docs 为同批原件。
// 返回值 无。仍使用表一数量独立核算未提交的表格。
func assignSubmittedTableThree(inventory *filingTableInventory, docs []Document) {
	forms, reports := splitFormReports(docs)
	for i := range inventory.sheets[3] {
		sheet := &inventory.sheets[3][i]
		if len(sheet.object.evidence) != 0 {
			continue
		}
		doc := *sheet.doc
		if paired := semanticPairedReport(doc, forms, reports); sameSubmittedFilingObject(doc, paired) {
			sheet.object = filingBranchObjectAt(doc, filingSubcheckTables(doc, 2)[0])
		}
	}
}

// filingInventoryBounds 用途 核实清点使用的是可读的正式备案范围和已辨认的物理表。
// 参数 doc、groups 为同一原件及已识别的物理表。
// 返回值 正式封面、标题出现次数和可能遗漏的原件范围标记。
// 旧版 DOC 没有版式结构，只有在找到正式封面且表一至表六标题齐全时才按完整范围清点。
func filingInventoryBounds(doc Document, groups []filingSubcheckRows) (Evidence, [7]int, bool) {
	var cover Evidence
	var captions [7]int
	ext := strings.ToLower(path.Ext(doc.FileName))
	// 转换后的 DOC 具有相同的物理单元格，按真实结构采用完整范围清点。
	structuredWord := ext == ".docx" || ext == ".doc" && slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return line.Structure != nil && line.Structure.Table > 0
	})
	legacy := legacyTextFilingForm(doc)
	uncertain := !(structuredWord || legacy) || doc.UnreadableReason != "" || len(groups) == 0 ||
		containsOne(path.Base(doc.FileName), []string{"节选", "摘录", "片段", "部分表"})
	knownTables := make(map[int]bool, len(groups))
	firstTable := math.MaxInt
	for _, group := range groups {
		physical := group.table.page + 1
		knownTables[physical] = true
		firstTable = min(firstTable, physical)
	}
	for _, caption := range filingFormCaptions(doc.Lines) {
		captions[caption.number]++
	}
	for _, line := range doc.Lines {
		text := fieldText(line.Text)
		if line.Structure == nil || line.Structure.Table == 0 {
			if formalFilingInventoryTitle.MatchString(comparable(text)) && cover.Location == "" {
				cover = filingLineEvidence(doc, line, text)
			}
			uncertain = uncertain || partialFilingInventoryTitle.MatchString(text)
			continue
		}
		if line.Structure.Table >= firstTable && !knownTables[line.Structure.Table] {
			uncertain = true
		}
	}
	if legacy && (cover.Location == "" || slices.Contains(captions[1:], 0)) {
		uncertain = true
	}
	return cover, captions, uncertain
}

// appendLegacyBodySheets 用途 在没有逻辑行的旧版表三至表五中，以可定位的表体栏目确认存在性。
// 参数 doc 为旧版备案表，groups 为已识别的逻辑表。
// 返回值 按标题顺序排列、有表体依据的各张表。未确认表体的标题仍参与范围判断。
func appendLegacyBodySheets(doc Document, groups []filingSubcheckRows) []filingSubcheckRows {
	captions := filingFormCaptions(doc.Lines)
	for index, caption := range captions {
		table := filingSubcheckTable{number: caption.number, page: caption.at}
		if caption.number < 3 || caption.number > 5 || slices.ContainsFunc(groups, func(group filingSubcheckRows) bool {
			return group.table == table
		}) {
			continue
		}
		end := len(doc.Lines)
		if index+1 < len(captions) {
			end = captions[index+1].at
		}
		body := doc.Lines[caption.end+1 : end]
		if field := legacyInventoryBodyIndex(caption.number, body); field >= 0 {
			location := body[field].Location
			groups = append(groups, filingSubcheckRows{table: table, first: location})
		}
	}
	slices.SortFunc(groups, func(left, right filingSubcheckRows) int {
		return left.table.page - right.table.page
	})
	return groups
}

// legacyInventoryBodyIndex 用途 为旧版表体寻找可在原件打开的专用栏目或表三实填日期。
// 参数 number、body 为当前表号和标题之间的段落范围。
// 返回值 证据段落在表体中的下标，无法确认时返回 -1。
func legacyInventoryBodyIndex(number int, body []Line) int {
	for i, line := range body {
		if legacyInventoryBodyLabel(number, fieldText(line.Text)) {
			return i
		}
		if number == 3 {
			key, raw, _ := fieldAt(body, i, auditFieldLabels)
			if key == "classification_date" && dateValue(raw) != "" {
				return i
			}
		}
	}
	return -1
}

// legacyInventoryBodyLabel 用途 识别表三至表五中可用作表体存在性依据的模板栏目。
// 参数 number 为当前表号，text 为标题范围内的段落文字。
// 返回值 原文完整匹配当前表的栏目时为真，普通说明段落不计入。
func legacyInventoryBodyLabel(number int, text string) bool {
	switch number {
	case 3:
		matched, _, _ := branchLabel(text, "定级对象安全保护等级|定级对象的安全保护等级")
		return matched
	case 4:
		return slices.ContainsFunc(filingBranchTechnology, func(field struct{ key, labels string }) bool {
			matched, _, _ := branchLabel(text, field.labels)
			return matched
		})
	case 5:
		return slices.ContainsFunc(filingBranchMaterialRows, func(field filingBranchChecklist) bool {
			matched, _, _ := branchLabel(text, field.labels)
			return matched
		})
	}
	return false
}

// distinctFilingTableTypes 用途 区分完整封面下的可读正文与单张物理表片段。
// 参数 groups 为同一备案原件的已识别物理表。
// 返回值 实际观察到的不同表号数量。
func distinctFilingTableTypes(groups []filingSubcheckRows) int {
	var seen [7]bool
	count := 0
	for _, group := range groups {
		if !seen[group.table.number] {
			seen[group.table.number] = true
			count++
		}
	}
	return count
}

// recordInventorySheets 用途 登记物理表和正文单位依据，保护有标题但无可读表格的范围。
// 参数 inventory、doc、groups、captions、units 为清点结果、原件、物理表、标题计数和实际单位集合。
// 返回值 无。
func recordInventorySheets(inventory *filingTableInventory, doc *Document, groups []filingSubcheckRows,
	captions [7]int, units map[string]bool,
) {
	var counts [7]int
	for _, group := range groups {
		number := group.table.number
		sheet := filingTableSheet{doc: doc, group: group, ref: inventorySheetEvidence(*doc, group)}
		if number >= 2 && number <= 6 {
			sheet.object = filingBranchObjectAt(*doc, group)
		}
		if number == 1 {
			field := branchFieldInput(*doc, group.rows, "单位名称|备案单位名称")
			if field.known && branchActualValue(field.text) {
				units[filingInventoryUnitKey(field.text)] = true
			}
		}
		counts[number]++
		inventory.sheets[number] = append(inventory.sheets[number], sheet)
	}
	for i := 1; i <= 6; i++ {
		inventory.unrecognized[i] = inventory.unrecognized[i] || captions[i] > counts[i]
	}
	for _, line := range doc.Lines {
		if line.Structure != nil && line.Structure.Table != 0 {
			break
		}
		text := strings.ReplaceAll(fieldText(line.Text), "：", ":")
		label, value, found := strings.Cut(text, ":")
		if found && comparable(label) == "备案单位" && branchActualValue(value) {
			units[filingInventoryUnitKey(value)] = true
		}
	}
}

// filingInventoryUnitKey 用途 归一封面和表一 01 的备案单位名称，避免用章标记被当成另一个单位。
// 参数 text 为封面“备案单位：”或表一 01 的单位名称原文。
// 返回值 去掉排版空白、标点及末尾“盖章”“公章”等用章标记后的名称。
func filingInventoryUnitKey(text string) string {
	key := comparable(text)
	for _, mark := range []string{"盖章", "公章", "签章", "印章"} {
		key = strings.TrimSuffix(key, mark)
	}
	return key
}

// inventorySheetEvidence 用途 获取实际表首行或可打开的其他原件单元格位置。
// 参数 doc、group 为支持结构的原件和当前物理表。
// 返回值 具有对应原件摘录的表格位置；旧版文字表可引用确认表体存在的栏目段。
func inventorySheetEvidence(doc Document, group filingSubcheckRows) Evidence {
	for _, row := range group.rows {
		for _, cell := range row.Cells {
			if ref := filingCellEvidence(doc, cell); locatedFilingCountEvidence(ref) {
				return ref
			}
		}
	}
	if len(group.rows) == 0 {
		if index := slices.IndexFunc(doc.Lines, func(line Line) bool {
			return group.first != "" && line.Location == group.first
		}); index >= 0 {
			return filingLineEvidence(doc, doc.Lines[index], fieldText(doc.Lines[index].Text))
		}
	}
	return doc.evidenceAt(group.first, "")
}

// readFilingDeclaredPopulation 用途 从同一物理表一的第14栏读取本次对象总数及可确认的各级分布。
// 参数 sheets 为本批同单位候选的物理表一。
// 返回值 唯一声明总数、可复算的等级分布和实际原件依据。
func readFilingDeclaredPopulation(sheets []filingTableSheet) filingDeclaredPopulation {
	if len(sheets) != 1 {
		return filingDeclaredPopulation{}
	}
	sheet := sheets[0]
	blocks := countBlocksOnPage(filingCountBlocks(*sheet.doc), sheet.group.table.page)
	blocks = slices.DeleteFunc(blocks, func(block filingCountBlock) bool { return block.key != filingCurrentCount })
	if len(blocks) != 1 {
		return filingDeclaredPopulation{}
	}
	block := blocks[0]
	total, ref, hasTotal := filingPhysicalTotal(*sheet.doc, block)
	if !hasTotal || total <= 0 || !locatedFilingCountEvidence(ref) {
		return filingDeclaredPopulation{}
	}
	population := filingDeclaredPopulation{total: total, known: true, refs: []Evidence{ref}}
	var reading evaluation
	counts := filingGradeCounts(*sheet.doc, &reading, block)
	sum := 0
	for grade, count := range counts {
		if total-sum < count {
			population.known = false
			population.refs = append(population.refs, reading.Evidence...)
			return population
		}
		sum += count
		population.byGrade[grade] = count
	}
	if len(counts) == 4 && len(reading.Manual) == 0 {
		population.known = sum == total
		population.gradesRead = population.known
		population.refs = append(population.refs, reading.Evidence...)
	}
	return population
}
