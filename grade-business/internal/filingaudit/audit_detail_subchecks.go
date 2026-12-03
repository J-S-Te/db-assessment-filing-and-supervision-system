package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const selectedFilingOptionPrefix = `^[☑☒✓✔√]\s*[0-9０-９]{1,2}\s*`

var filingNamedInterconnection = regexp.MustCompile(selectedFilingOptionPrefix +
	`(?:与[^（(：:]*?(?:连接|互联|联网)|其他(?:情形)?)`)
var filingInterconnectionNameLabel = regexp.MustCompile(
	`^(?:填写|填报)?(?:对方|系统|单位|机构)?名称\s*[：:]?`)

type filingSubcheckTable struct {
	number, page int
}

type filingSubcheckRows struct {
	table filingSubcheckTable
	first string
	rows  []*filingFormRow
}

// planFilingDetailSubchecks 用途 为表二和表六的每个可识别物理表单独登记必审实填项。
// 参数 docs 为本批备案原件。
// 返回值 带同表实填证据的各栏回执，缺证时保留可定位的待核项。
func planFilingDetailSubchecks(docs []Document) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		tables := filingSubcheckTables(doc, 2, 6)
		if !slices.ContainsFunc(tables, func(group filingSubcheckRows) bool { return group.table.number == 2 }) {
			plan = append(plan, planLegacyFilingServiceSubchecks(doc)...)
		}
		if len(tables) == 0 {
			continue
		}
		texts := make(map[string]string, len(doc.Lines))
		for _, line := range doc.Lines {
			texts[line.Location] = line.Text
		}
		for _, group := range tables {
			plan = append(plan, planDetailTableSubchecks(doc, group, texts)...)
		}
	}
	return plan
}

// planLegacyFilingServiceSubchecks 用途 为文字层可定位的旧版表二登记两项填写回执。
// 参数 doc 为没有可用表二格坐标的原件。
// 返回值 地理服务范围与服务对象的独立核验状态和原件出处。
func planLegacyFilingServiceSubchecks(doc Document) []AuditSubcheck {
	lines := legacyServiceTable(doc)
	if len(lines) == 0 {
		return nil
	}
	var plan []AuditSubcheck
	for _, spec := range filingDetailLabels {
		if spec.field != filingServiceScopeField && spec.field != filingServiceAudienceField {
			continue
		}
		outcome := legacyFilingServiceOutcome(doc, spec)
		check := plannedFieldSubcheck(doc, "business_description", spec.field, spec.name+"实填核对", outcome)
		setFieldOccurrence(&check, doc, lines[0].Location)
		plan = append(plan, check)
	}
	return plan
}

// filingSubcheckTables 用途 按原件顺序隔离重复的物理备案表。
// 参数 doc 为包含表格结构的备案表，numbers 为所需的表号。
// 返回值 每张已识别的物理表格及首段位置。
func filingSubcheckTables(doc Document, numbers ...int) []filingSubcheckRows {
	var tables []filingSubcheckRows
	indexes := make(map[filingSubcheckTable]int)
	for _, line := range doc.Lines {
		row := line.FormRow
		if row == nil || len(row.Cells) == 0 || !slices.Contains(numbers, row.Table) {
			continue
		}
		key := filingSubcheckTable{row.Table, row.Page}
		index, exists := indexes[key]
		if !exists {
			index = len(tables)
			indexes[key] = index
			tables = append(tables, filingSubcheckRows{table: key, first: line.Location})
		}
		tables[index].rows = append(tables[index].rows, row)
	}
	return tables
}

// planDetailTableSubchecks 用途 将一张表中的各实填栏对照自己的实际单元格。
// 参数 doc 为原件，group 为当前物理表，texts 为同原件的逐段脱敏文字。
// 返回值 当前表中应核对的各字段回执。
func planDetailTableSubchecks(doc Document, group filingSubcheckRows, texts map[string]string) []AuditSubcheck {
	facts := filingDetailFactsFromRows(doc, group.rows)
	rule := "business_description"
	if group.table.number == 6 {
		rule = "carried_data"
	}
	var checks []AuditSubcheck
	for _, spec := range filingDetailLabels {
		if spec.table != group.table.number {
			continue
		}
		var outcome evaluation
		switch spec.field {
		case filingServiceScopeField, filingServiceAudienceField:
			outcome = filingServicePresenceOutcome(doc, group.rows, spec.field)
		default:
			outcome = detailFieldOutcome(spec.field, facts[spec.field], texts)
		}
		check := plannedFieldSubcheck(doc, rule, spec.field, spec.name+"实填核对", outcome)
		check.ScopeKey = fieldSubcheckScope(doc, group.first)
		location := detailSubcheckLocation(doc, group, spec.labels)
		check.target = doc.evidenceAt(location, "")
		checks = append(checks, check)
	}
	return checks
}

// detailFieldOutcome 用途 从当前物理表的实际段落确认选项或填写内容。
// 参数 field 为已登记字段，facts 为本表提取值，texts 为同原件脱敏段落。
// 返回值 有直接引文的已核结果，或原文无法核对的说明。
func detailFieldOutcome(field string, facts []value, texts map[string]string) evaluation {
	var outcome evaluation
	hasSource, hasDestination := false, false
	for _, item := range facts {
		ref := item.source
		source := evidenceQuote(texts[ref.Location])
		if quote := evidenceQuote(item.text); quote != "" && strings.Contains(source, quote) {
			ref.Quote = quote
		} else if ref.Quote == "" || !strings.Contains(source, ref.Quote) {
			continue
		}
		outcome.addEvidence(ref)
		pending := detailSelectionPending(field, item.text)
		if pending != "" && !slices.Contains(outcome.Manual, pending) {
			outcome.Manual = append(outcome.Manual, pending)
		}
		hasSource = hasSource || strings.HasPrefix(item.text, "数据来源单位 ")
		hasDestination = hasDestination || strings.HasPrefix(item.text, "数据流出单位 ")
	}
	if len(outcome.Evidence) > 0 && field == filingInternalFlowField && !(hasSource && hasDestination) {
		direction := "数据流出单位"
		if !hasSource {
			direction = "数据来源单位"
		}
		outcome.Manual = append(outcome.Manual, "请核对同一表六的"+direction+"是否属于本单位以外的主体")
	}
	return outcome
}

// detailSelectionPending 用途 核对实际选中的网络互联选项是否填写实际名称。
// 参数 field 为备案表字段，selected 为当前值格中单个已勾选项的实填原文。
// 返回值 条件取证未齐时的复核说明，条件不适用或已有实际填报时为空。
func detailSelectionPending(field, selected string) string {
	if field != filingInterconnectionField {
		return ""
	}
	label := filingNamedInterconnection.FindStringIndex(selected)
	if label == nil {
		return ""
	}
	const separators = " \t　（）():：_＿—-"
	name := strings.Trim(selected[label[1]:], separators)
	name = strings.Trim(filingInterconnectionNameLabel.ReplaceAllString(name, ""), separators)
	if !filled(name) {
		return "请核对所选网络互联项的实际名称或其他情况说明"
	}
	return ""
}

// detailSubcheckLocation 用途 定位字段真实值格，整栏未定位时使用当前表首段。
// 参数 doc、group、labels 为原件、物理表和目标字段标签。
// 返回值 可在原件复查的段落位置。
func detailSubcheckLocation(doc Document, group filingSubcheckRows, labels []string) string {
	for _, row := range group.rows {
		for index, cell := range row.Cells {
			if slices.Contains(labels, comparable(cell.Text)) {
				target := row.Cells[min(index+1, len(row.Cells)-1)]
				if ref := filingCellEvidence(doc, target); ref.Location != "" {
					return ref.Location
				}
			}
		}
	}
	return group.first
}
