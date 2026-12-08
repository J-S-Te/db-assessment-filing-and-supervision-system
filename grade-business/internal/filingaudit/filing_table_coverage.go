package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const filingTableCountPrefix = "filing_table_"
const filingTableCountPrompt = "表一至表六的适用性、应有张数和缺整表由本地按原件范围清点。" +
	"仅审核各表已定位字段及需语义判断的事项。报告节选、表题序号和表六斜杠后固定的 1 不能证明缺整表。"

var filingTableNames = [...]string{"", "表一", "表二", "表三", "表四", "表五", "表六"}

type filingTableRequirement struct {
	minimum int
	exact   bool
	basis   string
	pending []string
	refs    []Evidence
	issues  []string
}

// planFilingTableCoverage 用途 按同批备案原件分别核对表一至表六适用性、张数和缺整表。
// 参数 docs、unit 为当前材料快照及关联备案单位。
// 返回值 可独立发布的六张表回执；没有任何备案表文件时沿用主材料缺失处理。
func planFilingTableCoverage(docs []Document, unit Unit) []AuditSubcheck {
	inventory := readFilingTableInventory(docs, unit)
	if inventory.primary == nil {
		return nil
	}
	population := readFilingDeclaredPopulation(inventory.sheets[1])
	objects := readFilingInventoryObjects(inventory, population, docs)
	required := filingTableRequirements(inventory, population, objects)
	plan := make([]AuditSubcheck, 0, 6)
	for number := 1; number <= 6; number++ {
		plan = append(plan, filingTableCoverageCheck(inventory, number, required[number]))
	}
	if check, ok := filingBatchCountReceipt(inventory, population, docs); ok {
		plan = append(plan, check)
	}
	return append(plan, planBatchCrossChecks(bindFilingBatchObjects(inventory, docs))...)
}

// filingTableRequirements 用途 按单位、同一对象、新技术、最终级别和数据分类推导各表数量依据。
// 参数 inventory、population、objects 为实际表格、表一14统计和已核对象。
// 返回值 各表已证明的下限、上限是否确定以及适用证据。
func filingTableRequirements(inventory filingTableInventory, population filingDeclaredPopulation,
	objects []filingInventoryObject,
) [7]filingTableRequirement {
	var required [7]filingTableRequirement
	if inventory.multipleUnits {
		for i := 1; i <= 6; i++ {
			required[i].basis = "同批原件出现不同备案单位，现有表格归属待核"
		}
		return required
	}
	if inventory.unitKnown {
		required[1] = filingTableRequirement{minimum: 1, exact: true, basis: "每个备案单位一张"}
	} else {
		required[1].basis = "备案单位待核"
	}
	objectCount := filingTableRequirement{minimum: len(objects), refs: slices.Clone(population.refs),
		basis: "每个本次定级对象一张，表一 14 本次数待核"}
	for _, object := range objects {
		objectCount.refs = append(objectCount.refs, object.id.evidence...)
	}
	if population.known {
		objectCount.minimum, objectCount.exact = population.total, true
		objectCount.basis = "按表一 14 本次备案对象数，每个对象一张"
		if len(objects) > population.total {
			objectCount.exact = false
			objectCount.pending = []string{"已定位的对象个数与表一 14 声明不符"}
		}
	}
	required[2], required[3] = objectCount, objectCount
	required[2] = compareInventoryObjectSheets(inventory, 2, required[2], population, objects)
	required[3] = compareInventoryObjectSheets(inventory, 3, required[3], population, objects)
	required[4] = compareInventoryObjectSheets(inventory, 4, requiredTechnologySheets(population, objects), population, objects)
	required[5] = compareInventoryObjectSheets(inventory, 5, requiredGradingSheets(population, objects), population, objects)
	required[6] = requiredDataSheets(inventory, population, objects)
	return required
}

// requiredTechnologySheets 用途 按实际采用技术的对象计数，每个对象只需一张表四。
// 参数 population、objects 为本次对象范围和对应技术证据。
// 返回值 已核适用对象数和其余适用性待核原因。
func requiredTechnologySheets(population filingDeclaredPopulation, objects []filingInventoryObject) filingTableRequirement {
	req := filingTableRequirement{basis: "每个确有采用新技术新应用的对象一张",
		exact: population.known && population.total == len(objects)}
	for _, object := range objects {
		req.refs = append(req.refs, object.techRef...)
		switch object.tech {
		case filingTechAdopted:
			req.minimum++
		case filingTechNotAdopted:
		default:
			req.exact = false
			req.pending = append(req.pending, object.label+"采用技术情况待核")
		}
	}
	return req
}

// requiredGradingSheets 用途 按同对象实填最终等级或已复算表一分布确认表五适用性。
// 参数 population、objects 为本次等级统计和已关联对象。
// 返回值 第三级及以上对象的独立证据和应有张数。
func requiredGradingSheets(population filingDeclaredPopulation, objects []filingInventoryObject) filingTableRequirement {
	req := filingTableRequirement{basis: "每个第三级及以上定级对象一张",
		exact: population.known && population.total == len(objects)}
	ambiguous := false
	for _, object := range objects {
		req.refs = append(req.refs, object.levelRef...)
		if object.level == "" {
			ambiguous = ambiguous || len(object.levelRef) != 0
			req.exact = false
		}
		if object.level >= "3" {
			req.minimum++
		}
	}
	if !req.exact && !ambiguous && population.gradesRead && len(objects) <= population.total {
		declared := population.byGrade[3] + population.byGrade[4] + population.byGrade[5]
		if req.minimum <= declared {
			req.minimum, req.exact = declared, true
			req.refs = append(req.refs, population.refs...)
		}
	}
	return req
}

// compareInventoryObjectSheets 用途 核对已确认对象的同类表归属，防止其他对象的表补齐缺失。
// 参数 inventory、number、req、population、objects 为物理清点、表号、数量要求、统计和对象归属。
// 返回值 加入该表归属缺失、重复或待核的数量回执依据。
func compareInventoryObjectSheets(inventory filingTableInventory, number int, req filingTableRequirement,
	population filingDeclaredPopulation, objects []filingInventoryObject,
) filingTableRequirement {
	observed := inventory.sheets[number]
	if len(observed) == 0 || len(objects) == 0 {
		return req
	}
	assigned := make([]int, len(objects))
	unassigned := 0
	single := population.known && population.total == 1 && len(objects) == 1
	for _, sheet := range observed {
		index := inventorySheetObjectIndex(objects, sheet, single)
		if index < 0 {
			unassigned++
			continue
		}
		assigned[index]++
	}
	if unassigned > 0 {
		req.pending = append(req.pending, "部分已读表的对象归属待核")
	}
	closed := inventory.complete && !inventory.unrecognized[number]
	for index, object := range objects {
		applicable := number == 2 || number == 3 || number == 4 && object.tech == filingTechAdopted ||
			number == 5 && object.level >= "3"
		notApplicable := number == 4 && object.tech == filingTechNotAdopted ||
			number == 5 && object.level != "" && object.level < "3"
		switch {
		case applicable && assigned[index] == 0 && unassigned == 0 && closed:
			req.issues = append(req.issues, object.label+"缺少对应的"+filingTableNames[number])
			req.refs = append(req.refs, object.id.evidence...)
		case applicable && assigned[index] > 1:
			req.issues = append(req.issues, object.label+"重复提交"+filingTableNames[number])
			req.refs = append(req.refs, object.id.evidence...)
		case notApplicable && assigned[index] > 0 && req.minimum > 0:
			req.pending = append(req.pending, object.label+"的已读表属于不适用对象，不能替代其他对象")
		case applicable && assigned[index] == 0 && unassigned > 0:
			req.pending = append(req.pending, object.label+"与已读表的对应关系待核")
		}
	}
	return req
}

// requiredDataSheets 用途 表六先按二级及以上判适用，再按已确认的最小数据分类单元计数。
// 参数 inventory、population、objects 为物理表范围、表一统计及已匹配对象。
// 返回值 数据调查数量下限和确证名单，分类清单不完整时不设总张数上限。
func requiredDataSheets(inventory filingTableInventory, population filingDeclaredPopulation,
	objects []filingInventoryObject,
) filingTableRequirement {
	req := filingTableRequirement{basis: "二级及以上单位按每个最小数据分类单元一张"}
	eligible, ambiguous := false, false
	var knownLevels int
	for _, object := range objects {
		req.refs = append(req.refs, object.levelRef...)
		if object.level != "" {
			knownLevels++
		}
		ambiguous = ambiguous || object.level == "" && len(object.levelRef) > 0
		eligible = eligible || object.level >= "2"
	}
	allFirst := population.known && population.total == knownLevels && !eligible
	if !eligible && !allFirst && !ambiguous && population.gradesRead && len(objects) <= population.total {
		eligible = true
		req.refs = append(req.refs, population.refs...)
	}
	if !eligible {
		req.exact = allFirst && !population.gradesRead
		return req
	}
	req.minimum = 1
	return compareDataInventories(inventory, population, objects, req)
}

// compareDataInventories 用途 用已关联报告中的数据最小单元与表六实填名称对照。
// 参数 inventory、population、objects、req 为原件清点、对象统计、对象报告和适用结论。
// 返回值 数据分类数及缺失分类，资料不足只确认可证实的下限。
func compareDataInventories(inventory filingTableInventory, population filingDeclaredPopulation,
	objects []filingInventoryObject, req filingTableRequirement,
) filingTableRequirement {
	var entries []value
	keys := make(map[string]bool)
	all := population.known && population.total == len(objects)
	for _, object := range objects {
		if object.level == "1" {
			continue
		}
		if object.level == "" || len(object.data) != 1 {
			all = false
			continue
		}
		data := reportFilingDataInventory(object.data[0])
		req.refs = append(req.refs, data.evidence...)
		if !data.complete || len(data.entries) == 0 {
			all = false
			continue
		}
		for _, item := range data.entries {
			key := comparable(item.text)
			if keys[key] {
				all = false
				continue
			}
			keys[key] = true
			entries = append(entries, item)
			req.refs = append(req.refs, item.source)
		}
	}
	req.minimum = max(req.minimum, len(entries))
	req.exact = all && len(entries) > 0
	if !req.exact {
		req.pending = append(req.pending, "数据分类最小单元完整清单待核，表六总数尚不能确认")
	}
	return matchFilingDataSheets(inventory, entries, req)
}

// matchFilingDataSheets 用途 对照表六 01 的实际分类名称，避免以序号或同义推测抵销缺项。
// 参数 inventory、entries、req 为物理表、可证实报告分类和应有张数。
// 返回值 具有原件范围证明的明确缺分类项或名称归属待核项。
func matchFilingDataSheets(inventory filingTableInventory, entries []value,
	req filingTableRequirement,
) filingTableRequirement {
	sheets := inventory.sheets[6]
	if len(sheets) == 0 || len(entries) == 0 {
		return req
	}
	seen := make(map[string]bool, len(sheets))
	for _, sheet := range sheets {
		item, known := filingTableSixData(*sheet.doc, sheet.group)
		if !known {
			req.pending = append(req.pending, "部分表六的 01 数据名称无法唯一定位")
			return req
		}
		seen[comparable(item.text)] = true
	}
	expected := make(map[string]bool, len(entries))
	for _, item := range entries {
		expected[comparable(item.text)] = true
	}
	for key := range seen {
		if !expected[key] {
			req.pending = append(req.pending, "部分表六名称与已核分类的对应关系待核")
			return req
		}
	}
	if inventory.complete && !inventory.unrecognized[6] {
		for _, item := range entries {
			if !seen[comparable(item.text)] {
				req.issues = append(req.issues, "数据分类“"+item.text+"”缺少同名表六，需核对原件分类归属")
			}
		}
	}
	return req
}

// filingTableCoverageCheck 用途 将适用性、应有数量及可读范围转换为正式子项回执。
// 参数 inventory、number、req 为清点结果、表号和当前表的独立预期数量。
// 返回值 可定位的已核、缺失、待核或不适用回执。
func filingTableCoverageCheck(inventory filingTableInventory, number int,
	req filingTableRequirement,
) AuditSubcheck {
	name := filingTableNames[number]
	title := name + "适用性和张数"
	sheets := inventory.sheets[number]
	observed := len(sheets)
	complete := inventory.complete && !inventory.unrecognized[number]
	outcome := evaluation{Failed: slices.Clone(req.issues)}
	var caption Evidence
	if number == 6 {
		caption = filingTableSixCaption(inventory)
		outcome.addEvidence(caption)
	}
	outcome.addEvidence(inventory.cover)
	outcome.addEvidence(req.refs...)
	for _, sheet := range sheets {
		outcome.addEvidence(sheet.ref)
	}
	if complete && observed < req.minimum {
		gap := "缺少"
		if observed == 0 {
			gap = "缺整表，缺少"
		}
		outcome.Failed = append(outcome.Failed, fmt.Sprintf("%s%s%d张。%s", name, gap, req.minimum-observed, req.basis))
	}
	if complete && req.exact && req.minimum > 0 && observed > req.minimum {
		outcome.Failed = append(outcome.Failed,
			fmt.Sprintf("%s应有%d张，原件可定位%d张，超出%d张", name, req.minimum, observed, observed-req.minimum))
	}
	description := filingTableCoverageDescription(name, observed, req, complete)
	if len(outcome.Failed) > 0 {
		if len(req.pending) != 0 {
			outcome.Failed = append(outcome.Failed, strings.Join(req.pending, "，"))
		}
	} else if req.exact && req.minimum > 0 && len(req.pending) == 0 && complete {
		outcome.Notes = []string{description}
	} else {
		outcome.Manual = []string{description}
	}
	check := plannedFieldSubcheck(*inventory.primary, "object_number",
		fmt.Sprintf("%s%d_count", filingTableCountPrefix, number), title, outcome)
	check.partial = len(req.pending) != 0
	if location := filingTableCoverageLocation(inventory, sheets); location != "" {
		setFieldOccurrence(&check, *inventory.primary, location)
	}
	if caption.Location != "" {
		check.target = caption
	}
	if req.exact && req.minimum == 0 && len(outcome.Failed) == 0 && len(check.Evidence) != 0 {
		check.Status, check.Message = "not_applicable", name+"不适用。"+req.basis
	} else if len(check.Evidence) == 0 && len(outcome.Manual) != 0 {
		check.Message = description
	}
	return check
}

// filingTableSixCaption 用途 为表六清点选择主备案原件中的正式标题。
// 参数 inventory 为本批已定位的备案表及表六格位。
// 返回值 与已定位表体对应的原件题签；仅发现题签时保留该导航位置。
func filingTableSixCaption(inventory filingTableInventory) Evidence {
	doc := inventory.primary
	captions := filingFormCaptions(doc.Lines)
	for _, sheet := range inventory.sheets[6] {
		if sheet.doc != doc {
			continue
		}
		body := slices.IndexFunc(doc.Lines, func(line Line) bool {
			return line.Location == sheet.group.first
		})
		for _, caption := range slices.Backward(captions) {
			if caption.end >= body {
				continue
			}
			if caption.number == 6 {
				return anchoredFilingLine(*doc, doc.Lines[caption.end])
			}
			break
		}
	}
	for _, caption := range captions {
		if caption.number == 6 {
			return anchoredFilingLine(*doc, doc.Lines[caption.end])
		}
	}
	return Evidence{}
}

// anchoredFilingLine 用途 为真实原件段落保存可点击的结构坐标和摘录。
// 参数 doc、line 为同份原件及其中的已识别段落。
// 返回值 供定位使用的真实出处，保留可读段号及已有页框。
func anchoredFilingLine(doc Document, line Line) Evidence {
	ref := filingLineEvidence(doc, line, line.Text)
	ref.WordAnchor, ref.PDFAnchor = originalWordAnchor(line), line.PDFAnchor
	return ref
}

// filingTableCoverageLocation 用途 为整表回执在主备案原件内选择可打开的位置。
// 参数 inventory、sheets 为原件清点结果和当前类型可定位的物理表。
// 返回值 依次选正式封面、同原件表格或主备案原件可读行的位置。
func filingTableCoverageLocation(inventory filingTableInventory, sheets []filingTableSheet) string {
	if inventory.cover.Location != "" {
		return inventory.cover.Location
	}
	for _, sheet := range sheets {
		if sheet.doc == inventory.primary && sheet.ref.Location != "" {
			return sheet.ref.Location
		}
	}
	for _, line := range inventory.primary.Lines {
		if line.Location != "" && strings.TrimSpace(line.Text) != "" {
			return line.Location
		}
	}
	return ""
}

// filingTableCoverageDescription 用途 按可证实的数量口径说明已读范围及具体待核原因。
// 参数 name、observed、req、complete 为表名、可定位次数、应有数量和当前材料范围。
// 返回值 适合原件复查的数量说明。
func filingTableCoverageDescription(name string, observed int, req filingTableRequirement, complete bool) string {
	observedText := fmt.Sprintf("%s已定位%d张", name, observed)
	switch {
	case req.exact:
		observedText += fmt.Sprintf("，应有%d张", req.minimum)
	case req.minimum > 0:
		observedText += fmt.Sprintf("，已确认至少应有%d张，完整张数待核", req.minimum)
	default:
		observedText += "，适用性和应有张数待核"
	}
	notes := []string{observedText, req.basis}
	notes = append(notes, req.pending...)
	if !complete {
		notes = append(notes, "原件范围、版式或部分表格未能完整核验")
	}
	return strings.Join(notes, "。")
}
