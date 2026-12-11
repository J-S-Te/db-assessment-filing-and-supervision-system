package filingaudit

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const filingBatchCountKey = "filing_batch_object_count"

type filingBatchObject struct {
	identity filingInventoryObject
	primary  filingTableSheet
	sheets   [7][]filingTableSheet
	reports  []Document
	data     []value
}

// bindFilingBatchObjects 用途 按表二对象身份归集表三、表四、表六和定级报告，表一仍保留在批次清单。
// 参数 inventory、docs 为同批物理表和报告原件。
// 返回值 实际归集的对象，即使声明数量不符也保留已确认对象。
func bindFilingBatchObjects(inventory filingTableInventory, docs []Document) []filingBatchObject {
	if inventory.multipleUnits {
		return nil
	}
	var objects []filingBatchObject
	var identities []filingInventoryObject
	for _, sheet := range inventory.sheets[2] {
		id := sheet.object
		if id.name == "" || len(id.evidence) == 0 || !locatedFilingCountEvidence(sheet.ref) {
			continue
		}
		if index := inventoryObjectIndex(identities, id); index >= 0 {
			objects[index].sheets[2] = append(objects[index].sheets[2], sheet)
			continue
		}
		identity := filingInventoryObject{id: id, label: id.name}
		identities = append(identities, identity)
		object := filingBatchObject{identity: identity, primary: sheet}
		object.sheets[2] = []filingTableSheet{sheet}
		objects = append(objects, object)
	}
	bindBatchReports(objects, identities, docs)
	bindBatchSheets(objects, identities, inventory)
	return objects
}

// bindBatchReports 用途 将可读报告关联到唯一且身份无冲突的表二。
// 参数 objects、identities、docs 为当前对象及其身份清单和原件。
// 返回值 无，重复识别的同一报告只登记一次。
func bindBatchReports(objects []filingBatchObject, identities []filingInventoryObject, docs []Document) {
	seen := make(map[materialKey]bool)
	for _, doc := range docs {
		if doc.Kind != report || doc.UnreadableReason != "" || seen[doc.materialKey()] {
			continue
		}
		seen[doc.materialKey()] = true
		id := filingInventoryReportObject(doc)
		index := inventoryObjectIndex(identities, id)
		if index < 0 || len(id.evidence) == 0 ||
			!separateMaterialSources(objects[index].primary.ref, id.evidence[0]) {
			continue
		}
		objects[index].reports = append(objects[index].reports, doc)
	}
	// 单对象兜底：表二唯一、报告唯一且单位一致时，允许核心名称达到 2-Gram 门槛。
	if len(objects) == 1 && len(objects[0].reports) == 0 && objects[0].primary.doc != nil {
		for _, doc := range docs {
			if doc.Kind != report || doc.UnreadableReason != "" {
				continue
			}
			id := filingInventoryReportObject(doc)
			if id.name == "" || len(id.evidence) == 0 ||
				!semanticSameUnit(*objects[0].primary.doc, doc) ||
				ObjectNameSimilarity(objects[0].identity.id.name, id.name) < 0.65 {
				continue
			}
			if separateMaterialSources(objects[0].primary.ref, id.evidence[0]) {
				objects[0].reports = append(objects[0].reports, doc)
				break
			}
		}
	}
	for i := range objects {
		if len(objects[i].reports) == 1 {
			objects[i].data = batchReportCategories(objects[i].reports[0])
		}
	}
}

// bindBatchSheets 用途 按已核身份、题签及可证明的物理范围归属同批候选表。
// 参数 objects、identities、inventory 为已读对象、身份索引和批次原件清单。
// 返回值 无，歧义表不进入任何对象的规则证据。
func bindBatchSheets(objects []filingBatchObject, identities []filingInventoryObject, inventory filingTableInventory) {
	for _, number := range []int{3, 4, 6} {
		for _, sheet := range inventory.sheets[number] {
			index := batchSheetOwner(objects, identities, inventory, sheet)
			if index >= 0 {
				objects[index].sheets[number] = append(objects[index].sheets[number], sheet)
			}
		}
	}
}

// batchSheetOwner 用途 解析表格所属对象，禁止将表六分类序号当作对象序号。
// 参数 objects、identities、inventory、sheet 为对象、身份、表二原件及待绑定表。
// 返回值 能确证的唯一对象下标，含冲突或歧义时返回负数。
func batchSheetOwner(objects []filingBatchObject, identities []filingInventoryObject,
	inventory filingTableInventory, sheet filingTableSheet,
) int {
	if len(sheet.object.evidence) != 0 {
		return inventoryObjectIndex(identities, sheet.object)
	}
	sameDoc := func(primary filingTableSheet) bool { return primary.doc == sheet.doc }
	local := slices.DeleteFunc(slices.Clone(inventory.sheets[2]), func(primary filingTableSheet) bool { return !sameDoc(primary) })
	if sheet.group.table.number != 6 {
		if serial := batchSheetSerial(sheet); serial != "" {
			matching := slices.DeleteFunc(slices.Clone(local), func(primary filingTableSheet) bool {
				return batchSheetSerial(primary) != serial
			})
			if len(matching) == 1 {
				return inventoryObjectIndex(identities, matching[0].object)
			}
			if len(matching) > 1 || slices.ContainsFunc(local, func(primary filingTableSheet) bool {
				return batchSheetSerial(primary) != ""
			}) {
				return -1
			}
		}
	}
	if len(local) == 1 {
		return inventoryObjectIndex(identities, local[0].object)
	}
	region := batchPrimaryRegion(identities, local, inventory.sheets[3], sheet)
	if sheet.group.table.number != 6 {
		return region
	}
	return batchDataSheetOwner(objects, region, sheet)
}

// batchSheetSerial 用途 读取当前物理表二、三或四前的实际题签序号。
// 参数 sheet 为单份可定位的物理表。
// 返回值 校验并归一的分子和分母，无有效实填题签时为空。
func batchSheetSerial(sheet filingTableSheet) string {
	first := slices.IndexFunc(sheet.doc.Lines, func(line Line) bool { return line.Location == sheet.group.first })
	captions := filingFormCaptions(sheet.doc.Lines)
	for i := len(captions) - 1; i >= 0; i-- {
		caption := captions[i]
		if caption.end >= first {
			continue
		}
		if caption.number != sheet.group.table.number {
			return ""
		}
		parts := filingCaptionPage.FindStringSubmatch(caption.text)
		if len(parts) != 3 {
			return ""
		}
		index, errIndex := strconv.Atoi(plainFilingDigits(parts[1]))
		total, errTotal := strconv.Atoi(plainFilingDigits(parts[2]))
		if errIndex != nil || errTotal != nil || index < 1 || index > total {
			return ""
		}
		return fmt.Sprintf("%d/%d", index, total)
	}
	return ""
}

// batchPrimaryRegion 用途 在每个表二都确有紧随后续表三的同一原件内定位对象区间。
// 参数 identities、primaries、grades、sheet 为身份、同件表二、批次表三和待绑定的物理表。
// 返回值 当前物理表所在已核区间的对象，表按类型集中排列或当前区间缺表三时返回负数。
func batchPrimaryRegion(identities []filingInventoryObject, primaries, grades []filingTableSheet,
	sheet filingTableSheet,
) int {
	if len(primaries) < 2 {
		return -1
	}
	earlierRegion := false
	for i, primary := range primaries {
		index := inventoryObjectIndex(identities, primary.object)
		if index < 0 {
			return -1
		}
		page := primary.group.table.page
		end := math.MaxInt
		if i+1 < len(primaries) {
			end = primaries[i+1].group.table.page
		}
		matching := slices.ContainsFunc(grades, func(grade filingTableSheet) bool {
			return grade.doc == primary.doc && page < grade.group.table.page && grade.group.table.page < end &&
				compatibleFilingBranchObjects(grade.object, primary.object) &&
				(batchSheetSerial(grade) == "" || batchSheetSerial(primary) == "" || batchSheetSerial(grade) == batchSheetSerial(primary))
		})
		if page < sheet.group.table.page && sheet.group.table.page < end {
			if matching && (i+1 < len(primaries) || earlierRegion) {
				return index
			}
			return -1
		}
		earlierRegion = earlierRegion || matching
	}
	return -1
}

// batchDataSheetOwner 用途 用已证明的对象区间或唯一的报告分类归属没有对象字段的表六。
// 参数 objects、region、sheet 为对象资料、实际物理区间和当前表六。
// 返回值 对象索引。表六题签序号只是分类序号。
func batchDataSheetOwner(objects []filingBatchObject, region int, sheet filingTableSheet) int {
	match := -1
	categories := batchFilingDataCategories(sheet)
	for i, object := range objects {
		if !slices.ContainsFunc(object.data, func(item value) bool {
			return slices.ContainsFunc(categories, func(category value) bool {
				return comparable(item.text) == comparable(category.text)
			})
		}) {
			continue
		}
		if match >= 0 {
			return region
		}
		match = i
	}
	if region >= 0 {
		if match >= 0 && match != region {
			return -1
		}
		return region
	}
	return match
}

// plainFilingDigits 用途 将印刷全角数字归一为十进制字符并保留其他内容供解析校验。
// 参数 raw 为题签或实填计量原文。
// 返回值 仅归一数字及小数点的文字。
func plainFilingDigits(raw string) string {
	return strings.Map(func(ch rune) rune {
		switch {
		case ch >= '０' && ch <= '９':
			return ch - '０' + '0'
		case ch == '．':
			return '.'
		default:
			return ch
		}
	}, raw)
}

// filingBatchCountReceipt 用途 将表一声明与实际提交的物理表及报告数量做独立批次核对。
// 参数 inventory、population、docs 为正式备案清点、表一实填数量和案件当前材料。
// 返回值 声明可定位时生成含实际计数的批次回执。
func filingBatchCountReceipt(inventory filingTableInventory, population filingDeclaredPopulation,
	docs []Document,
) (AuditSubcheck, bool) {
	if !population.known || inventory.primary == nil {
		return AuditSubcheck{}, false
	}
	reports := make(map[materialKey]bool)
	for _, doc := range docs {
		if doc.Kind == report {
			reports[doc.materialKey()] = true
		}
	}
	two, three := len(inventory.sheets[2]), len(inventory.sheets[3])
	message := fmt.Sprintf("本批表一声明%d个定级对象，实际定位表二%d张、表三%d张、定级报告%d份",
		population.total, two, three, len(reports))
	out := evaluation{Evidence: population.refs}
	mismatch := two != population.total || three != population.total || len(reports) != population.total
	switch {
	case !inventory.complete || inventory.unrecognized[2] || inventory.unrecognized[3]:
		out.Manual = []string{message + "，部分物理表或原件范围待核"}
	case mismatch:
		out.Failed = []string{message + "，实际数量和本次声明不符"}
	default:
		out.Notes = []string{message + "，实际数量和本次声明一致"}
	}
	check := plannedFieldSubcheck(*inventory.primary, "object_number", filingBatchCountKey, "本批定级对象材料数量", out)
	setFieldOccurrence(&check, *inventory.primary, population.refs[0].Location)
	return check, true
}

var batchCategoryList = regexp.MustCompile(`^(?:(?:本|该)(?:定级对象|系统)(?:实际)?(?:承载的|处理的)?)?` +
	`(?:承载数据|数据)?(?:数据分类最小单元(?:清单)?|数据类别|数据类型|类别|类型)\s*[:：]\s*(.+)$|` +
	`^(?:(?:本|该)(?:定级对象|系统)(?:实际)?(?:承载的|处理的)?)?(?:承载的)?数据(?:主要)?(?:包括|包含|分为)\s*[:：]?\s*(.+)$`)

// batchReportCategories 用途 只聚合 R04 实际原文中的最小分类单元和可确认类别名称。
// 参数 doc 为同对象定级报告。
// 返回值 去重并保留真实原文的报告数据类别，不借用 R06 或模板示例。
func batchReportCategories(doc Document) []value {
	var items []value
	for _, section := range reportFilingDataSections(doc) {
		if code, _ := reportDataHeading(section.heading.Quote); code != reportCarriedData {
			continue
		}
		items = appendFilingDataNames(items, section.explicit...)
		items = appendFilingDataNames(items, section.structured...)
		items = appendFilingDataNames(items, section.named...)
	}
	for _, clause := range batchReportClauses(doc) {
		if clause.section != "R04" {
			continue
		}
		match := batchCategoryList.FindStringSubmatch(clause.text)
		if len(match) != 3 {
			continue
		}
		for _, raw := range strings.FieldsFunc(match[1]+match[2], func(ch rune) bool { return strings.ContainsRune("、，,", ch) }) {
			name := strings.Trim(strings.TrimSpace(raw), "“”\"")
			if filingInventoryName(name) && strings.Contains(clause.ref.Quote, name) {
				items = appendFilingDataNames(items, value{name, clause.ref})
			}
		}
	}
	return items
}

// batchFilingDataCategories 用途 读取同一表六 01 名称与 03 具体分类候选。
// 参数 sheet 为当前物理表六。
// 返回值 有对应实填格引用的分类或最小单元名称。
func batchFilingDataCategories(sheet filingTableSheet) []value {
	var names []value
	if name, ok := filingTableSixData(*sheet.doc, sheet.group); ok {
		names = append(names, name)
	}
	if c, ok := findFilingConditionCell(sheet.group, "数据类别", "数据分类", "数据类型"); ok {
		ref := filingCellEvidence(*sheet.doc, c.value)
		for _, raw := range strings.FieldsFunc(c.value.Text, func(ch rune) bool { return strings.ContainsRune("、，,；;", ch) }) {
			if name := strings.TrimSpace(raw); filingInventoryName(name) && strings.Contains(ref.Quote, name) {
				names = appendFilingDataNames(names, value{name, ref})
			}
		}
	}
	return names
}
