package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
)

const filingTechAdopted = "yes"
const filingTechNotAdopted = "no"

// reportFilingTechSubject 列出报告中指向当前定级对象的主语写法。
const reportFilingTechSubject = `(?:本|该|此)(?:定级)?对象|本系统|该系统`

var reportFilingAdoptedTech = regexp.MustCompile(
	`^(?:R02(?:-08)?[：:、.． ]*)?(?:` + reportFilingTechSubject +
		`)?(?:已|明确)?(?:采用|使用)(?:了|过)?(?:云计算|移动互联|物联网|工业控制|工控|大数据)(?:技术)?`)
var reportFilingNoTech = regexp.MustCompile(
	`^(?:R02(?:-08)?[：:、.． ]*)?(?:` + reportFilingTechSubject + `)?(?:均未|未|没有)(?:采用|使用)(?:新技术新应用|任何新技术|上述新技术)`)

// readFilingInventoryObjects 用途 用物理表二的实际对象和已关联的表三、表四及报告建立适用条件。
// 参数 inventory、population、docs 为本批表格、表一声明及材料原件。
// 返回值 按原件顺序登记的可证实对象以及其技术、等级和对应报告。
func readFilingInventoryObjects(inventory filingTableInventory, population filingDeclaredPopulation,
	docs []Document,
) []filingInventoryObject {
	tables := inventory.sheets[2]
	if len(tables) == 0 {
		tables = inventory.sheets[3]
	}
	var objects []filingInventoryObject
	for _, table := range tables {
		id := table.object
		if len(id.evidence) == 0 || inventoryObjectIndex(objects, id) >= 0 {
			continue
		}
		label := id.name
		if label == "" {
			label = id.number
		}
		objects = append(objects, filingInventoryObject{id: id, label: label})
	}
	for _, doc := range docs {
		if doc.Kind != report || doc.UnreadableReason != "" {
			continue
		}
		if index := inventoryObjectIndex(objects, filingInventoryReportObject(doc)); index >= 0 {
			objects[index].data = append(objects[index].data, doc)
		}
	}
	single := population.known && population.total == 1 && len(objects) == 1
	for index := range objects {
		object := &objects[index]
		object.level, object.levelRef = inventoryObjectGrade(index, objects, inventory.sheets[3], single)
		if single && population.gradesRead {
			object.level, object.levelRef = addInventoryFact(
				object.level, object.levelRef, singlePopulationGrade(population), population.refs,
			)
		}
		if len(object.data) == 1 {
			grade, ref := filingCurrentReportGrade(object.data[0])
			object.level, object.levelRef = addInventoryFact(object.level, object.levelRef, grade, []Evidence{ref})
		}
		object.tech, object.techRef = inventoryObjectTech(index, objects, inventory, single)
	}
	return objects
}

// inventoryObjectIndex 用途 使用唯一且不矛盾的同口径标识关联物理表或定级报告。
// 参数 objects、id 分别为当前对象清单和待关联材料的已核实标识。
// 返回值 唯一对象索引，无证据或存在多候选时返回负数。
func inventoryObjectIndex(objects []filingInventoryObject, id filingBranchObject) int {
	matched := -1
	for index, object := range objects {
		other := object.id
		same := id.number != "" && id.number == other.number || id.name != "" && id.name == other.name
		if !same || !compatibleFilingBranchObjects(id, other) {
			continue
		}
		if matched >= 0 {
			return -1
		}
		matched = index
	}
	return matched
}

// inventorySheetObjectIndex 用途 给具有明确归属的物理表定位定级对象。
// 参数 objects、sheet、single 为本批对象、当前表和唯一实填对象是否已被独立确认。
// 返回值 可安全归属的对象索引，归属待确认时为负数。
func inventorySheetObjectIndex(objects []filingInventoryObject, sheet filingTableSheet, single bool) int {
	if len(sheet.object.evidence) == 0 && single {
		return 0
	}
	return inventoryObjectIndex(objects, sheet.object)
}

// filingInventoryReportObject 用途 从同一明确对象的报告读取可关联的实际名称或编号。
// 参数 doc 为本批的一份可读报告原件。
// 返回值 原件的唯一对象标识，存在多个冲突名称或编号时为空。
func filingInventoryReportObject(doc Document) filingBranchObject {
	fields := reportedLevelFields(doc)
	names, nameRefs := valuesFor(slices.Concat(fields["system"], reportConclusionNames(doc)), comparable)
	numbers, numberRefs := valuesFor(fields["object"], objectNumberValue)
	if len(names) > 1 || len(numbers) > 1 {
		return filingBranchObject{}
	}
	var id filingBranchObject
	if len(names) == 1 {
		id.name = names[0]
		id.evidence = append(id.evidence, nameRefs...)
	}
	if len(numbers) == 1 {
		id.number = numbers[0]
		id.evidence = append(id.evidence, numberRefs...)
	}
	return id
}

// inventoryObjectGrade 用途 核对已关联表三实际勾选的最终等级，拒绝冲突或歧义。
// 参数 index、objects、sheets、single 为当前对象、对象清单、候选表三与单对象范围。
// 返回值 已证实的实填等级及实际原件引文。
func inventoryObjectGrade(index int, objects []filingInventoryObject, sheets []filingTableSheet,
	single bool,
) (string, []Evidence) {
	var grade string
	var refs []Evidence
	for _, sheet := range sheets {
		if inventorySheetObjectIndex(objects, sheet, single) != index {
			continue
		}
		part := filingTableProtectionParts(*sheet.doc, sheet.group)[2]
		value, ref := part.grade()
		if value == "" && part.label.Location != "" {
			refs = append(refs, part.label)
			return "", refs
		}
		grade, refs = addInventoryFact(grade, refs, value, []Evidence{ref})
	}
	return grade, refs
}

// singlePopulationGrade 用途 从已复算的单个本次定级对象统计读取唯一等级。
// 参数 population 为表一14的当前批次统计。
// 返回值 实际分项填一所对应的等级，不能确认时为空。
func singlePopulationGrade(population filingDeclaredPopulation) string {
	for grade, count := range population.byGrade {
		if count == 1 {
			return strconv.Itoa(grade)
		}
	}
	return ""
}

// addInventoryFact 用途 只合并同口径的实际填写，保留相互冲突的来源。
// 参数 known、refs 为已核值及引用，earlier、source 为本次新增的实际值及引用。
// 返回值 无冲突的值，或冲突后保留两侧证据的空值。
func addInventoryFact(known string, refs []Evidence, earlier string, source []Evidence) (string, []Evidence) {
	if earlier == "" {
		return known, refs
	}
	if len(refs) == 0 {
		return earlier, slices.Clone(source)
	}
	refs = append(refs, source...)
	if earlier != known {
		known = ""
	}
	return known, refs
}

// inventoryObjectTech 用途 从已关联的表二、表四及报告 R02 判断是否采用过任一新技术。
// 参数 index、objects、inventory、single 为对象位置、已证实对象清单、原件表和单对象范围。
// 返回值 采用状态及可定位原文，适用证据冲突或缺失时为空。
func inventoryObjectTech(index int, objects []filingInventoryObject, inventory filingTableInventory,
	single bool,
) (string, []Evidence) {
	var choice string
	var refs []Evidence
	for _, sheet := range slices.Concat(inventory.sheets[2], inventory.sheets[4]) {
		if inventorySheetObjectIndex(objects, sheet, single) != index {
			continue
		}
		state, read := filingSheetTechUse(sheet)
		choice, refs = addInventoryFact(choice, refs, state, read)
	}
	for _, doc := range objects[index].data {
		state, read := reportInventoryTechUse(doc)
		choice, refs = addInventoryFact(choice, refs, state, read)
	}
	return choice, refs
}

// filingSheetTechUse 用途 从已读原格区分实际采用、明确均未采用及无法识别的条件。
// 参数 sheet 为表二或表四的物理表。
// 返回值 有明确勾选支持的采用状态及原件引文。
func filingSheetTechUse(sheet filingTableSheet) (string, []Evidence) {
	doc, rows := *sheet.doc, sheet.group.rows
	overall := branchFieldInput(doc, rows, "是否采用新技术新应用|是否采用新技术和新应用")
	overallChoice := ""
	if overall.known {
		overallChoice = technologyChoice(overall.text)
	}
	negative := 0
	var positive, negativeRefs []Evidence
	for _, field := range filingBranchTechnology {
		entry := branchFieldInput(doc, rows, field.labels)
		if !entry.known {
			continue
		}
		switch technologyChoice(entry.text) {
		case filingTechAdopted:
			positive = append(positive, entry.evidence...)
		case filingTechNotAdopted:
			negative++
			negativeRefs = append(negativeRefs, entry.evidence...)
		}
	}
	types := branchFieldInput(doc, rows, "定级对象类型")
	if types.known && len(branchSelectedOptions(types.text, "云计算技术|移动互联技术|物联网技术|工业控制技术|大数据技术")) != 0 {
		positive = append(positive, types.evidence...)
	}
	switch {
	case len(positive) != 0:
		return addInventoryFact(filingTechAdopted, positive, overallChoice, overall.evidence)
	case negative == len(filingBranchTechnology):
		return addInventoryFact(filingTechNotAdopted, negativeRefs, overallChoice, overall.evidence)
	case overallChoice != "":
		return overallChoice, overall.evidence
	default:
		return "", nil
	}
}

// reportInventoryTechUse 用途 仅取 R02 中直接陈述本对象实际采用或均未采用新技术的原文。
// 参数 doc 为已经明确关联本次对象的定级报告。
// 返回值 无冲突的实际采用声明及其原件引用。
func reportInventoryTechUse(doc Document) (string, []Evidence) {
	var known string
	var refs []Evidence
	for index, section := range proofSectionsFor(doc) {
		line := doc.Lines[index]
		text := fieldText(line.Text)
		if section != "02" || nonActualProtectionText.MatchString(text) ||
			containsOne(text, []string{"计划", "拟", "示例", "如果", "是否", "未说明"}) {
			continue
		}
		choice := ""
		switch {
		case reportFilingNoTech.MatchString(text):
			choice = filingTechNotAdopted
		case reportFilingAdoptedTech.MatchString(text):
			choice = filingTechAdopted
		}
		if choice != "" {
			known, refs = addInventoryFact(known, refs, choice, []Evidence{filingLineEvidence(doc, line, text)})
		}
	}
	return known, refs
}
