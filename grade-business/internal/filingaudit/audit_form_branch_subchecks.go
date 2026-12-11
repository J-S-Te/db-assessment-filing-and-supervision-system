package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const filingBranchPrefix = "filing_form_branch_"
const filingCloudAdoptionLabels = "是否采用云计算技术|是否采用云计算|是否采用云计算场景"
const filingMobileAdoptionLabels = "是否采用移动互联技术|是否采用移动互联|是否采用移动互联网技术"
const filingMobileApplicationLabels = "移动应用软件或小程序名称|移动应用软件名称|移动应用名称|小程序名称|移动应用软件名称、小程序名称等"

var filingBranchBox = regexp.MustCompile(`[☑☒✓✔√□☐]\s*(?:[0-9０-９]{1,2}[\s.．、]*)?`)
var filingBranchOrdinal = regexp.MustCompile(`^[0０][1-9１-９][\s.．、]*`)
var filingBranchAttachment = regexp.MustCompile(`(?:^|\s)附件(?:文件)?名称(?:\s*[：:]|\s+|$)`)

var filingBranchTechnology = []struct{ key, labels string }{
	{"cloud", filingCloudAdoptionLabels},
	{"mobile", filingMobileAdoptionLabels},
	{"iot", "是否采用物联网技术|是否采用物联网|是否为物联网系统"},
	{"industrial", "是否采用工业控制技术|是否采用工业控制|是否采用工控技术|是否为工业控制系统"},
	{"bigdata", "是否采用大数据技术|是否采用大数据|是否采用大数据场景"},
}

type filingBranchField struct {
	key, labels, options string
}

var filingCloudDeploymentField = filingBranchField{
	"cloud_deployment_mode", "部署模式|云部署模式|云计算部署模式", "公有|私有|混合|公有云|私有云|混合云|其他",
}

var filingBranchCommonFields = map[string][]filingBranchField{
	"cloud": {
		{"cloud_role", "责任主体类型|云计算责任主体类型|云服务角色", "云服务商|云服务客户|服务商|客户"},
		{"cloud_service_mode", "服务模式|云服务模式|云计算服务模式", "IaaS|PaaS|SaaS|其他"},
		filingCloudDeploymentField,
	},
	"mobile": {
		{"mobile_application", filingMobileApplicationLabels, ""},
		{"mobile_wireless_channel", "无线通道|无线通道类型|无线通道情况", "*"},
		{"mobile_terminal", "终端类型|移动终端类型|移动终端情况", "*"},
	},
	"iot": {
		{"iot_perception", "系统感知层|感知层", "*"},
		{"iot_transmission", "网络传输层|传输层|系统网络传输层", "*"},
	},
	"industrial": {
		{"industrial_function", "系统功能层次|功能层次", "*"},
		{"industrial_components", "实际系统组成|系统组成|工业控制系统组成", "*"},
	},
	"bigdata": {
		{"bigdata_components", "系统组成|大数据系统组成", "大数据平台|大数据应用|大数据资源|大数据应用或资源|平台|应用|资源"},
		{"bigdata_export", "出境需求|数据出境需求|是否有出境需求|是否有数据出境需求|大数据出境情况", "是|否|有|无|无出境需求|有出境需求"},
	},
}

var filingBranchRoleFields = []struct {
	control string
	choices []string
	fields  []filingBranchField
}{
	{"cloud_role", []string{"云服务商", "服务商"}, []filingBranchField{
		{"cloud_provider_customer_count", "客户数量|云服务客户数量", ""},
		{"cloud_provider_infrastructure", "基础设施地点|云平台基础设施地点", ""},
		{"cloud_provider_location", "平台运维地点|云平台运维地点", ""},
	}},
	{"cloud_role", []string{"云服务客户", "客户"}, []filingBranchField{
		{"cloud_customer_provider", "云服务商名称|云服务提供商名称|云平台服务商", ""},
		{"cloud_customer_platform", "云平台名称|平台名称", ""},
		{"cloud_customer_level", "云平台安全等级|云平台等级|平台安全等级", ""},
		{"cloud_customer_number", "云平台备案编号|云平台备案号|平台备案编号", ""},
		{"cloud_customer_location", "云服务客户运维地点|客户运维地点", ""},
	}},
	{"bigdata_components", []string{"大数据平台", "平台"}, []filingBranchField{
		{"bigdata_platform_application_count", "应用数量|大数据应用数量", ""},
		{"bigdata_platform_infrastructure", "基础设施地点|大数据平台基础设施地点", ""},
		{"bigdata_platform_location", "平台运维地点|大数据平台运维地点", ""},
	}},
	{"bigdata_components", []string{"大数据应用", "大数据资源", "大数据应用或资源", "应用", "资源"}, []filingBranchField{
		{"bigdata_application_provider", "大数据平台服务商|大数据平台服务商名称|平台服务商", ""},
		{"bigdata_application_platform", "大数据平台名称|平台名称", ""},
		{"bigdata_application_level", "大数据平台安全等级|大数据平台等级|平台安全等级", ""},
		{"bigdata_application_number", "大数据平台备案编号|大数据平台备案号|平台备案编号", ""},
	}},
}

type filingBranchInput struct {
	text     string
	known    bool
	label    Evidence
	target   Evidence
	evidence []Evidence
}

type filingBranchChecklist struct {
	key, code, labels, rule, yes, no string
}

var filingBranchMaterialRows = []filingBranchChecklist{
	{"materials_01", "01", "拓扑及说明|网络拓扑及说明|网络拓扑图及说明|网络拓扑结构及说明", "assets", "有", "无"},
	{"materials_02", "02", "安全组织架构及制度清单|网络安全组织架构及制度清单|安全组织架构及安全管理制度清单|网络安全组织架构及管理制度清单", "responsible_entity", "有", "无"},
	{"materials_03", "03", "建设或整改方案|安全建设或整改方案|安全建设整改方案|网络安全建设设计方案或整改设计方案", "assets", "有", "无"},
	{"materials_04", "04", "专用产品清单及适用证书或许可|专用产品清单|网络安全专用产品清单|网络安全专用产品清单及相应的安全检测证书、安全认证证书或销售许可证明", "assets", "有", "无"},
	{"materials_05", "05", "安全服务清单|网络安全服务清单|使用的安全服务清单", "responsible_entity", "有", "无"},
	{"materials_06", "06", "行业主管部门指导定级文件|上级行业主管部门指导定级文件", "responsible_entity", "有", "无"},
}

// planFilingBranchSubchecks 用途 在原件各物理表中核对明确启用的表内填写项。
// 参数 docs 为当前批次的材料和可读 Word 行列。
// 返回值 有独立范围与依据的前置核验回执。
func planFilingBranchSubchecks(docs []Document) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != form {
			continue
		}
		tables := filingSubcheckTables(doc, 2, 3, 4, 5)
		for _, group := range tables {
			switch group.table.number {
			case 3:
				plan = append(plan, planFilingGradingBranches(doc, group)...)
			case 4:
				plan = append(plan, planFilingTechnologyBranches(doc, group)...)
			case 5:
				plan = append(plan, planFilingMaterialsBranch(doc, group, tables)...)
			}
		}
	}
	return plan
}

// planFilingTechnologyBranches 用途 按各技术的采用位置划分本表物理行并启用已选分支。
// 参数 doc、group 为原件和当前物理表四。
// 返回值 每段可识别技术的表内回执。
func planFilingTechnologyBranches(doc Document, group filingSubcheckRows) []AuditSubcheck {
	sections := make([][]*filingFormRow, len(filingBranchTechnology))
	current := -1
	for _, row := range group.rows {
		if index := slices.IndexFunc(filingBranchTechnology, func(spec struct{ key, labels string }) bool {
			return slices.ContainsFunc(row.Cells, func(cell filingFormCell) bool {
				matched, _, _ := branchLabel(cell.Text, spec.labels)
				return matched
			})
		}); index >= 0 {
			current = index
		}
		if current >= 0 {
			sections[current] = append(sections[current], row)
		}
	}
	var plan []AuditSubcheck
	for index, rows := range sections {
		if len(rows) > 0 {
			spec := filingBranchTechnology[index]
			plan = append(plan, planFilingTechnologyBranch(doc, group, rows,
				filingBranchField{spec.key + "_adoption", spec.labels, "是|否"}, spec.key)...)
		}
	}
	return plan
}

// planFilingTechnologyBranch 用途 仅用当前技术段的明确勾选核对通用字段与已选角色。
// 参数 doc、group、rows、adoption、tech 为原件、表四、当前段、采用字段及技术标识。
// 返回值 可独立定位的技术回执及已启用的分支回执。
func planFilingTechnologyBranch(doc Document, group filingSubcheckRows, rows []*filingFormRow,
	adoption filingBranchField, tech string,
) []AuditSubcheck {
	check, selected := planFilingTechnologyField(doc, group, rows, adoption, nil)
	plan := []AuditSubcheck{check}
	if !slices.Contains(selected, "是") {
		return plan
	}
	for _, field := range filingBranchCommonFields[tech] {
		check, selected := planFilingTechnologyField(doc, group, rows, field, plan[0].Evidence)
		plan = append(plan, check)
		for _, branch := range filingBranchRoleFields {
			if branch.control != field.key || !slices.ContainsFunc(branch.choices, func(choice string) bool {
				return slices.Contains(selected, choice)
			}) {
				continue
			}
			for _, requirement := range branch.fields {
				check, _ := planFilingTechnologyField(doc, group, rows, requirement, check.Evidence)
				plan = append(plan, check)
			}
		}
	}
	return plan
}

// planFilingTechnologyField 用途 按唯一可定位的实际字段及选择证据核对一项表四要求。
// 参数 doc、group、rows、field、refs 为原件、表四、本技术段物理行、检查项及触发依据。
// 返回值 字段回执和可确认的已选选项。
func planFilingTechnologyField(doc Document, group filingSubcheckRows, rows []*filingFormRow,
	field filingBranchField, refs []Evidence,
) (AuditSubcheck, []string) {
	input := branchFieldInput(doc, rows, field.labels)
	if input.target.Location == "" {
		input = filingCompositeTechnologyInput(doc, rows, field.key)
	}
	outcome := evaluation{Evidence: slices.Clone(refs)}
	outcome.addEvidence(input.label)
	outcome.addEvidence(input.evidence...)
	title := "表四 " + branchTitle(field.labels)
	var selected []string
	if input.known && field.options != "" {
		selected = branchSelectedOptions(input.text, field.options)
		if field.key != "cloud_role" && field.key != "cloud_service_mode" && field.key != "bigdata_components" &&
			field.options != "*" && len(selected) != 1 {
			selected = nil
		}
	}
	if field.options == "是|否" && len(selected) == 0 && input.target.Location != "" {
		selected = branchMarkedTechnologyOption(input.evidence)
	}
	switch {
	case input.known && field.options == "" && branchBlank(input.text):
		outcome.Failed = []string{title + "未填写，应在表四本场景的对应栏补填"}
	case len(selected) != 0:
		checkTechnologyOtherExplanation(&outcome, selected, input.text, title)
	case input.known && field.options == "" && branchActualValue(input.text):
		outcome.Notes = []string{title + "已填写"}
	default:
		outcome.Manual = []string{title + "的实填位置、选项或适用说明待核"}
	}
	return filingBranchCheck(doc, group, "assets", field.key, title, input, outcome), selected
}

// branchMarkedTechnologyOption 用途 识别值格中唯一勾选的是或否，兼容空框未进入文本层的表四。
// 参数 refs 为已绑定该采用栏格位的原始出处。
// 返回值 一项明确勾选值，同时出现两种选择或没有实际勾选时为空。
func branchMarkedTechnologyOption(refs []Evidence) []string {
	var choice string
	for _, ref := range refs {
		if !hasPhysicalReviewLocation(ref) || !HasDirectQuote([]Evidence{ref}) {
			continue
		}
		marks := checkedTechnologyOption.FindAllStringSubmatch(ref.Quote, 2)
		if len(marks) == 0 {
			continue
		}
		if len(marks) != 1 || choice != "" && choice != marks[0][1] {
			return nil
		}
		choice = marks[0][1]
	}
	if choice == "" {
		return nil
	}
	return []string{choice}
}

// planFilingGradingBranches 用途 核对表三的报告与评审栏，以及明确存在上级部门后的栏目。
// 参数 doc、group 为原件和当前物理表三。
// 返回值 本表报告、评审、上级部门及审核状态的独立回执。
func planFilingGradingBranches(doc Document, group filingSubcheckRows) []AuditSubcheck {
	report := filingBranchChecklist{"grading_05", "05", "定级报告|定级报告状态", "protection_level", "有", "无"}
	plan := planFilingChecklistBranch(doc, group, report)
	review := filingBranchChecklist{"grading_06", "06", "评审状态|专家评审|专家评审状态|专家评审情况", "protection_level", "有|已评审|通过", "无|未评审"}
	if _, _, found := branchChecklistRow(group, review); found {
		plan = append(plan, planFilingChecklistBranch(doc, group, review)...)
	}
	department := filingBranchChecklist{"grading_07", "07", "上级行业主管部门|是否有上级行业主管部门|有无上级行业主管部门", "responsible_entity", "有|是", "无|否"}
	if _, _, found := branchChecklistRow(group, department); !found {
		return plan
	}
	status, choice, _ := filingChecklistInputs(doc, group, department)
	plan = append(plan, status)
	if choice != "yes" {
		return plan
	}
	field := filingBranchField{"grading_08_name", "上级行业主管部门名称|行业主管部门名称", ""}
	input := branchFieldInput(doc, group.rows, field.labels)
	title := "表三 08 " + branchTitle(field.labels)
	outcome := branchAttachmentOutcome(input, status.Evidence, "yes", title, false)
	plan = append(plan, filingBranchCheck(doc, group, department.rule, field.key, title, input, outcome))
	audit := filingBranchChecklist{"grading_09", "09", "审核状态|上级行业主管部门审核|上级行业主管部门审核状态|上级行业主管部门审核情况|上级行业主管部门审核定级情况", "responsible_entity", "有|已审核|通过", "无|未审核"}
	auditStatus, reviewed, attachment := filingChecklistInputs(doc, group, audit)
	if reviewed == "no" && attachment.known && branchBlank(attachment.text) && branchActualValue(input.text) {
		auditStatus.Status = "insufficient_evidence"
		auditStatus.Message = "备案表声明有上级行业主管部门（" + maskPersonalData(strings.TrimSpace(input.text)) +
			"），但审核定级情况勾选为‘未审核’且无附件，请核实是否需补充主管部门审核意见。"
		auditStatus.Evidence = slices.Concat(plan[len(plan)-1].Evidence, auditStatus.Evidence)
		return append(plan, auditStatus)
	}
	return append(plan, planFilingChecklistBranch(doc, group, audit)...)
}

// planFilingChecklistBranch 用途 分别记录本行实际状态与条件附件名称。
// 参数 doc、group、spec 为原件、当前物理表和对应清单规格。
// 返回值 分开记录的状态与附件回执。
func planFilingChecklistBranch(doc Document, group filingSubcheckRows, spec filingBranchChecklist) []AuditSubcheck {
	status, choice, input := filingChecklistInputs(doc, group, spec)
	title := branchChecklistTitle(group, spec) + "附件名称"
	outcome := branchAttachmentOutcome(input, status.Evidence, choice, title, group.table.number == 5)
	check := filingBranchCheck(doc, group, spec.rule, spec.key+"_attachment", title, input, outcome)
	if choice == "no" && len(outcome.Failed)+len(outcome.Manual) == 0 && check.Status == "checked" {
		check.Status = "not_applicable"
	}
	return []AuditSubcheck{status, check}
}

// filingChecklistInputs 用途 从唯一匹配的清单行读取状态值和实际附件格。
// 参数 doc、group、spec 为原件、当前表及对应清单规格。
// 返回值 状态回执、可确认的状态值、附件栏的实际位置及原文。
func filingChecklistInputs(doc Document, group filingSubcheckRows, spec filingBranchChecklist) (AuditSubcheck, string, filingBranchInput) {
	row, cells, _ := branchChecklistRow(group, spec)
	var status, attachment filingBranchInput
	if len(cells) > 0 {
		status.label = branchLabelEvidence(doc, cells[0])
		status.target = status.label
	}
	if len(cells) > 1 {
		status = branchCellInput(doc, cells[1], status.label)
		attachment = branchChecklistAttachment(doc, group, row, cells, status)
		if loc := filingBranchAttachment.FindStringIndex(status.text); loc != nil {
			status.text = status.text[:loc[0]]
		}
	}
	choice := branchChecklistChoice(status, spec)
	title := branchChecklistTitle(group, spec)
	if !strings.HasSuffix(title, "状态") {
		title += "状态"
	}
	outcome := evaluation{}
	outcome.addEvidence(status.label)
	outcome.addEvidence(status.evidence...)
	if choice == "" {
		outcome.Manual = []string{title + "未能确认实际选中情况"}
	} else {
		outcome.Notes = []string{title + "已明确勾选，仅核对本表声明"}
	}
	return filingBranchCheck(doc, group, spec.rule, spec.key+"_status", title, status, outcome), choice, attachment
}

// branchChecklistRow 用途 限定清单核验到同一编号和名称的唯一物理行。
// 参数 group、spec 为物理表及清单栏规格。
// 返回值 当前物理行、从标签起的单元格及存在匹配的标志。重号时不提供可核物理行。
func branchChecklistRow(group filingSubcheckRows,
	spec filingBranchChecklist,
) (*filingFormRow, []filingFormCell, bool) {
	var row *filingFormRow
	var cells []filingFormCell
	for _, candidate := range group.rows {
		current := filingLabeledCells(candidate.Cells, spec.code, strings.Split(spec.labels, "|"))
		if len(current) == 0 {
			continue
		}
		if row != nil {
			return nil, nil, true
		}
		row, cells = candidate, current
	}
	return row, cells, row != nil
}

// branchChecklistChoice 用途 仅接受唯一明确勾选的已知状态。
// 参数 input、spec 为状态实填格与该行允许的状态名称。
// 返回值 yes、no 或不确定时的空文本。
func branchChecklistChoice(input filingBranchInput, spec filingBranchChecklist) string {
	if !input.known {
		return ""
	}
	selected := branchSelectedOptions(input.text, spec.yes+"|"+spec.no)
	if len(selected) != 1 {
		return ""
	}
	if slices.Contains(strings.Split(spec.yes, "|"), selected[0]) {
		return "yes"
	}
	return "no"
}

// branchChecklistAttachment 用途 在同行标签或附件名称列内定位附件名称。
// 参数 doc、group、row、cells、status 为原件、当前表、清单所在行、标签起始各格及状态值。
// 返回值 可读附件位置，列不明确时保留待核的回执定位。
func branchChecklistAttachment(doc Document, group filingSubcheckRows, row *filingFormRow,
	cells []filingFormCell, status filingBranchInput,
) filingBranchInput {
	input := filingBranchInput{label: status.label, target: status.target}
	if loc := filingBranchAttachment.FindStringIndex(status.text); loc != nil && len(cells) == 2 {
		status.text = strings.TrimSpace(status.text[loc[1]:])
		return status
	}
	if len(cells) < 3 {
		return input
	}
	attachment := branchCellInput(doc, cells[2], status.label)
	if loc := filingBranchAttachment.FindStringIndex(attachment.text); loc != nil && len(cells) == 3 {
		attachment.text = strings.TrimSpace(attachment.text[loc[1]:])
		return attachment
	}
	if len(cells) == 4 && comparable(cells[2].Text) == "附件名称" {
		return branchCellInput(doc, cells[3], branchLabelEvidence(doc, cells[2]))
	}
	if len(cells) == 3 {
		if header := branchAttachmentColumn(doc, group, row, cells[2]); header.Location != "" {
			attachment.label = header
			return attachment
		}
	}
	return input
}

// branchAttachmentColumn 用途 用位于清单行之前的表头确认实际附件列。
// 参数 doc、group、row、cell 为原件、当前表、清单物理行及候选附件值格。
// 返回值 列号和跨列宽度一致的实际附件表头出处。
func branchAttachmentColumn(doc Document, group filingSubcheckRows, row *filingFormRow, cell filingFormCell) Evidence {
	position := branchCellPosition(doc, cell)
	if position == nil {
		return Evidence{}
	}
	for _, header := range group.rows {
		if header == row {
			break
		}
		if !slices.ContainsFunc(header.Cells, func(label filingFormCell) bool {
			return slices.Contains([]string{"序号", "材料名称", "材料类别", "材料项目", "有无"}, comparable(label.Text))
		}) {
			continue
		}
		for _, label := range header.Cells {
			if comparable(label.Text) != "附件名称" {
				continue
			}
			anchor := branchCellPosition(doc, label)
			if anchor != nil && anchor.Table == position.Table && anchor.Column == position.Column &&
				anchor.ColumnSpan == position.ColumnSpan {
				return branchLabelEvidence(doc, label)
			}
		}
	}
	return Evidence{}
}

// branchAttachmentOutcome 用途 用本行的条件和读得到的原件附件格判断填写状态。
// 参数 input、refs、choice、title、checkConflict 为附件格、触发依据、实际状态、栏名及是否检查反向冲突。
// 返回值 有原文定位的已核、明确缺项或待核状态。
func branchAttachmentOutcome(input filingBranchInput, refs []Evidence, choice, title string,
	checkConflict bool,
) evaluation {
	outcome := evaluation{Evidence: slices.Clone(refs)}
	outcome.addEvidence(input.label)
	outcome.addEvidence(input.evidence...)
	switch {
	case choice == "yes" && input.known && branchBlank(input.text):
		outcome.Failed = []string{title + "未填写，应在本表该行补填实际名称"}
	case choice == "yes" && input.known && branchActualValue(input.text):
		outcome.Notes = []string{title + "已填写"}
	case choice == "no" && checkConflict && input.known && branchActualValue(input.text):
		outcome.Failed = []string{title + "已有填写，与同栏选择的“无”冲突，请核对后修正"}
	case choice == "no" && (!checkConflict || input.known):
		outcome.Notes = []string{title + "随该行声明不适用"}
	default:
		outcome.Manual = []string{title + "的适用状态或实际填写格待核"}
	}
	return outcome
}

// branchFieldInput 用途 在当前物理范围内读取唯一明确的字段与值格。
// 参数 doc、rows、labels 为原件、限定行和允许的精确字段标签。
// 返回值 字段位置、仅供本地判断的实填原文及可发布证据。重复标签或未知列关系保持待核。
func branchFieldInput(doc Document, rows []*filingFormRow, labels string) filingBranchInput {
	if labels == filingMobileApplicationLabels {
		return mobileApplicationField(doc, rows)
	}
	var input filingBranchInput
	found := false
	for _, row := range rows {
		for index, cell := range row.Cells {
			matched, inline, _ := branchLabel(cell.Text, labels)
			if !matched {
				continue
			}
			label := branchLabelEvidence(doc, cell)
			if found {
				return filingBranchInput{label: input.label, target: input.target}
			}
			found = true
			input = filingBranchInput{label: label, target: label}
			if inline {
				input = branchCellInput(doc, cell, label)
				_, _, input.text = branchLabel(input.text, labels)
			} else if next := index + 1; next < len(row.Cells) &&
				!branchKnownTechnologyLabel(row.Cells[next].Text) &&
				(next == len(row.Cells)-1 || branchKnownTechnologyLabel(row.Cells[next+1].Text)) {
				input = branchCellInput(doc, row.Cells[next], label)
			}
		}
	}
	return input
}

// branchLabel 用途 比较实格的纯标签或其冒号以前的标签。
// 参数 raw、labels 为原格文字和竖线分隔的名称。
// 返回值 是否命中、是否为同格标签和值、及同格的实际填报内容。
func branchLabel(raw, labels string) (bool, bool, string) {
	heading, value, inline := strings.Cut(strings.ReplaceAll(raw, "：", ":"), ":")
	heading = filingSelectionHeading(filingBranchOrdinal.ReplaceAllString(strings.TrimSpace(heading), ""))
	for _, label := range strings.Split(labels, "|") {
		if heading == filingSelectionHeading(label) {
			return true, inline, strings.TrimSpace(value)
		}
	}
	return false, false, ""
}

// branchKnownTechnologyLabel 用途 确认同行某格是另一技术要求的标签。
// 参数 raw 为待识别的相邻格原文。
// 返回值 精确命中已知标签时为真。
func branchKnownTechnologyLabel(raw string) bool {
	for _, fields := range filingBranchCommonFields {
		for _, field := range fields {
			if matched, _, _ := branchLabel(raw, field.labels); matched {
				return true
			}
		}
	}
	for _, branch := range filingBranchRoleFields {
		for _, field := range branch.fields {
			if matched, _, _ := branchLabel(raw, field.labels); matched {
				return true
			}
		}
	}
	return false
}

// branchChecklistTitle 用途 以实际表号、栏号和核对对象描述清单字段位置。
// 参数 group、spec 为当前物理表及对应清单要求。
// 返回值 可用于核对或修改指引的字段位置。
func branchChecklistTitle(group filingSubcheckRows, spec filingBranchChecklist) string {
	table := "表三"
	if group.table.number == 5 {
		table = "表五"
	}
	return table + " " + spec.code + " " + branchTitle(spec.labels)
}

// branchLabelEvidence 用途 引用物理栏标签的实际首个原文段落。
// 参数 doc、cell 为原件和标签所在物理格。
// 返回值 可定位的实际原文，格坐标丢失时为空。
func branchLabelEvidence(doc Document, cell filingFormCell) Evidence {
	if branchCellPosition(doc, cell) == nil {
		return Evidence{}
	}
	line := doc.Lines[cell.Line]
	return filingLineEvidence(doc, line, fieldText(line.Text))
}

// branchTitle 用途 取业务字段的主名称。
// 参数 labels 为从主名称起的可识别同义字段名。
// 返回值 用于回执显示的主名称。
func branchTitle(labels string) string {
	first, _, _ := strings.Cut(labels, "|")
	return first
}

// branchCellInput 用途 从已定位的 Word 物理格或旧版逻辑行的值格读取真实段落及是否完整可取证。
// 参数 doc、cell、label 为原件、值格和可作为插入依据的字段标签。
// 返回值 可读取实格，或仅保留其定位供复核。
func branchCellInput(doc Document, cell filingFormCell, label Evidence) filingBranchInput {
	input := filingBranchInput{label: label, target: doc.evidenceAt(cell.Location, "")}
	if legacyFormCell(doc, cell) {
		return legacyFormCellInput(doc, cell, input)
	}
	position := branchCellPosition(doc, cell)
	if position == nil || position.VerticalMerge == "continue" || cell.End <= cell.Line || cell.End > len(doc.Lines) {
		return input
	}
	var texts []string
	for _, line := range doc.Lines[cell.Line:cell.End] {
		current := line.Structure
		if current == nil || current.Table != position.Table || current.Row != position.Row ||
			current.Column != position.Column || len(line.WordImages)+len(line.CertificateImages) > 0 ||
			strings.ContainsRune(line.Text, '�') || strings.Contains(line.Text, "〔Word 符号") {
			return input
		}
		if raw := fieldText(line.Text); raw != "" {
			texts = append(texts, raw)
			input.evidence = append(input.evidence, filingLineEvidence(doc, line, raw))
		}
	}
	input.text, input.known = strings.Join(texts, " "), true
	return input
}

// legacyFormCellInput 用途 读取旧版文字层补出的逻辑行值格。
// 参数 doc、cell 为备案表及其逻辑行值格，input 为已带标签和位置的结果。
// 返回值 值格各段的原文及逐段证据；逻辑行的值格范围由栏名划定，
// 不依赖 Word 单元格坐标，遇到图片承载或不可读字符时保持未知。
func legacyFormCellInput(doc Document, cell filingFormCell, input filingBranchInput) filingBranchInput {
	if cell.End <= cell.Line || cell.End > len(doc.Lines) ||
		doc.Lines[cell.Line].Location != cell.Location {
		return input
	}
	var texts []string
	for _, line := range doc.Lines[cell.Line:cell.End] {
		if len(line.WordImages)+len(line.CertificateImages) > 0 ||
			strings.ContainsRune(line.Text, '�') || strings.Contains(line.Text, "〔Word 符号") {
			return input
		}
		if raw := fieldText(line.Text); raw != "" {
			texts = append(texts, raw)
			input.evidence = append(input.evidence, filingLineEvidence(doc, line, raw))
		}
	}
	if len(texts) == 0 {
		return input
	}
	input.text, input.known = strings.Join(texts, " "), true
	return input
}

// branchCellPosition 用途 查找值格首段可靠的物理行列信息。
// 参数 doc、cell 为原件及当前物理格。
// 返回值 可验证的格坐标，段号丢失时为空。
func branchCellPosition(doc Document, cell filingFormCell) *wordLocation {
	if cell.Line < 0 || cell.Line >= len(doc.Lines) || cell.Location == "" ||
		doc.Lines[cell.Line].Location != cell.Location {
		return nil
	}
	position := doc.Lines[cell.Line].Structure
	if position == nil || position.Table == 0 || position.Row == 0 || position.Column == 0 {
		return nil
	}
	return position
}

// branchSelectedOptions 用途 解析由实际勾选标记引导的完整选项文本。
// 参数 text、options 为选项所在值格和允许的枚举，星号表示只核对可辨认的选项。
// 返回值 明确选中的归一选项名称。未选、枚举缺失、重复或混杂文字时为空。
func branchSelectedOptions(text, options string) []string {
	text = strings.TrimSpace(text)
	marks := filingBranchBox.FindAllStringIndex(text, -1)
	if len(marks) == 0 || marks[0][0] != 0 {
		return nil
	}
	seen := make(map[string]bool, len(marks))
	var selected []string
	for index, mark := range marks {
		end := len(text)
		if index+1 < len(marks) {
			end = marks[index+1][0]
		}
		raw := text[mark[1]:end]
		option := normalizedBranchChoice(raw)
		if strings.HasPrefix(option, "其他") &&
			(options == "*" || slices.Contains(strings.Split(options, "|"), "其他")) {
			option = "其他"
		}
		if seen[option] || option == "" || options != "*" && !strings.Contains("|"+comparable(options)+"|", "|"+option+"|") {
			return nil
		}
		seen[option] = true
		if strings.HasPrefix(text[mark[0]:], "□") || strings.HasPrefix(text[mark[0]:], "☐") {
			continue
		}
		selected = append(selected, option)
	}
	return selected
}

// normalizedBranchChoice 用途 识别原模板选项长名及紧邻选项的固定填表说明。
// 参数 text 为两个勾选符号之间的选项原文。
// 返回值 不含可识别的模板印刷说明、适合精确比对的选项名称。
func normalizedBranchChoice(text string) string {
	choice := comparable(text)
	if choice == "无如选择有请填下两项" {
		return "无"
	}
	if option, suffix, found := strings.Cut(choice, "若为否则以下"); found && option == "否" &&
		strings.HasSuffix(suffix, "无需填写") {
		return option
	}
	choice = strings.TrimSuffix(choice, "采用私有云部署且仅自用的场景下则二者均勾选")
	switch choice {
	case "基础设施即服务iaas", "基础设施即服务iaas\uf030":
		// 原表在 IaaS 后保留旧版 Word 字形，实际选择仍以明确的勾选标记为准。
		return "iaas"
	case "平台即服务paas":
		return "paas"
	case "软件即服务saas":
		return "saas"
	}
	return choice
}

// branchBlank 用途 只识别可读且物理格内明确保留空白或横线的情形。
// 参数 text 为已从值格读出的原文。
// 返回值 整格没有值或只有模板横线时为真。
func branchBlank(text string) bool {
	return strings.TrimFunc(text, func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune("_＿—－-", ch)
	}) == ""
}

// branchActualValue 用途 区分实填值和不能证明已填的提示、无值声明或预印选项。
// 参数 text 为可从指定格核验的内容。
// 返回值 存在可确认为填写内容的文本时为真。
func branchActualValue(text string) bool {
	value := comparable(text)
	return !branchBlank(text) && filled(text) && !filingBranchBox.MatchString(text) &&
		!strings.HasPrefix(value, "待填写") &&
		!slices.Contains([]string{"无", "不涉及", "不适用", "未知", "待核实", "附件名称", "xx"}, value)
}

// filingBranchCheck 用途 登记仅限本表本栏的独立回执及缺项结构。
// 参数 doc、group、rule、key、title、input、outcome 为原件、物理表、规则、字段、名称、位置及结果。
// 返回值 独立结果及实际相应填报位置，缺乏字段位置时指向该表首段供复核。
func filingBranchCheck(doc Document, group filingSubcheckRows, rule, key, title string,
	input filingBranchInput, outcome evaluation,
) AuditSubcheck {
	key = filingBranchPrefix + key
	if len(outcome.Failed) == 1 {
		outcome.findings = []reviewFinding{{Kind: "defect", Field: key, Place: title,
			Text: outcome.Failed[0], Source: "local_rules", Evidence: outcome.Evidence}}
	}
	check := plannedFieldSubcheck(doc, rule, key, title, outcome)
	check.ScopeKey = fieldSubcheckScope(doc, group.first)
	check.target = input.target
	if check.target.Location == "" {
		check.target = doc.evidenceAt(group.first, "")
	}
	return check
}
