package filingaudit

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"grade-business/internal/geoarea"
)

const (
	directoryAuditCreditField      = "filing_directory_credit"
	directoryAuditNameField        = "filing_directory_name"
	directoryAuditDistrictField    = "filing_directory_district"
	directoryAuditAffiliationField = "filing_directory_affiliation"
	directoryAuditDepartmentField  = "filing_directory_superior_department"
	directoryAuditHistoryField     = "filing_directory_approved_objects"
)

var directoryAuditCodeShape = regexp.MustCompile(`^[A-Z0-9]{18}$`)

// DirectoryAuditRecord 是当前案件范围内精确命中的名录及已核实的本地备案对象。
type DirectoryAuditRecord struct {
	Name, District, Affiliation, SuperiorDepartment string
	ApprovedObjects                                 []string
	HistoryComplete                                 bool
}

// FilingDirectoryCreditCodes 用途 提取可据以查询受信单位档案的表一 02 实填信用代码。
// 参数 docs 为已经分类的同批原件。
// 返回值 去除排版空格并统一大小写的独立代码，含歧义或无出处的字段不参与查询。
func FilingDirectoryCreditCodes(docs []Document) []string {
	codes := map[string]bool{}
	for _, doc := range docs {
		if code, _ := directoryAuditCredit(doc); code != "" {
			codes[code] = true
		}
	}
	return slices.Sorted(maps.Keys(codes))
}

// directoryAuditCredit 用途 只取已定位到表一的唯一可读代码。
// 参数 doc 为当前备案材料。
// 返回值 归一后的信用代码和该实填格的原件证据，无法定位时没有查询值。
func directoryAuditCredit(doc Document) (string, []Evidence) {
	if doc.Kind != form || doc.UnreadableReason != "" {
		return "", nil
	}
	readings := identityFieldReadings(directoryAuditTableOne(doc), filingUnitCreditSpec)
	if len(readings) != 1 {
		return "", nil
	}
	reading := readings[0]
	code := filingCreditCodeValue(reading.text)
	if !directoryAuditCodeShape.MatchString(code) || !slices.ContainsFunc(reading.evidence, func(ref Evidence) bool {
		return ref.AttachmentID != "" && ref.Location != "" && ref.Quote != ""
	}) {
		return "", reading.evidence
	}
	return code, reading.evidence
}

// directoryAuditTableOne 用途 保留能确认属于表一的文字和真实坐标。
// 参数 doc 为一份备案表，Word 的物理表格优先于文字题头。
// 返回值 物理表格原件或唯一表一题头内的文字视图，无法定位时正文为空。
func directoryAuditTableOne(doc Document) Document {
	if len(filingSubcheckTables(doc, 1)) != 0 {
		return doc
	}
	start, end := -1, len(doc.Lines)
	for i, line := range doc.Lines {
		caption := comparable(fieldText(line.Text))
		if strings.HasPrefix(caption, "表一") && (strings.Contains(caption, "单位基本情况") ||
			strings.Contains(caption, "单位基本信息")) {
			if start >= 0 {
				doc.Lines = nil
				return doc
			}
			start = i + 1
		}
		if start >= 0 && end == len(doc.Lines) && nextFilingTable.MatchString(caption) {
			end = i
		}
	}
	if start < 0 {
		doc.Lines = nil
	} else {
		doc.Lines = doc.Lines[start:end]
	}
	return doc
}

// PlanDirectoryAuditChecks 用途 核对原件与同案件范围内实际存在的单位档案和批准备案。
// 参数 docs 为本批原件，registry 按表一 02 精确匹配返回受信档案。
// 返回值 适合本机发布的已核、差异和待核记录。
func PlanDirectoryAuditChecks(docs []Document, registry map[string]DirectoryAuditRecord) []AuditSubcheck {
	var checks []AuditSubcheck
	for _, doc := range docs {
		if doc.Kind != form || filingFormIsEmptyTemplate(doc) {
			continue
		}
		code, refs := directoryAuditCredit(doc)
		record, matched := registry[code]
		lookup := evaluation{Evidence: refs}
		switch {
		case code == "":
			lookup.Manual = []string{"表一 02 缺少唯一可定位的实填信用代码，单位名录归属待核"}
		case !matched:
			lookup.Manual = []string{"本案件授权范围内未找到与表一 02 实填信用代码完全匹配的有效单位档案"}
		default:
			lookup.Notes = []string{"表一 02 信用代码与本案件授权范围内的有效单位档案一致"}
		}
		checks = append(checks, directoryAuditCheck(doc, UnitInformationRuleID, directoryAuditCreditField,
			"表一 02 按信用代码查询单位名录", lookup))
		if matched {
			checks = append(checks, directoryAuditIdentityChecks(doc, record)...)
		}
		checks = append(checks, directoryAuditHistoryCheck(doc, record))
	}
	return checks
}

// directoryAuditIdentityChecks 用途 在命中单位档案后核对同表的单位字段并登记权威数据缺项。
// 参数 doc 为当前备案表，record 为按实填信用代码和授权边界命中的档案。
// 返回值 名称、区划、隶属关系与上级行业主管部门的核验回执。
func directoryAuditIdentityChecks(doc Document, record DirectoryAuditRecord) []AuditSubcheck {
	table := directoryAuditTableOne(doc)
	name := directoryAuditComparison(table, filingUnitNameSpec, record.Name, comparable,
		"单位档案缺少可对照的登记名称", "表一 01 单位名称与本地单位名录")
	district := directoryAuditComparison(table, identityFieldSpecs[2],
		geoarea.RegulatorAreaCode(record.District), directoryAuditDistrictValue,
		"表一 05 实填代码与单位名录缺少同口径的六位区划编码，请核实实际属地", "表一 05 行政区划代码与本地单位名录")
	affiliation := directoryAuditAffiliation(table, record.Affiliation)
	checks := []AuditSubcheck{
		directoryAuditCheck(doc, UnitInformationRuleID, directoryAuditNameField, "表一 01 单位名称与登记档案", name),
		directoryAuditCheck(doc, UnitInformationRuleID, directoryAuditDistrictField, "表一 05 行政区划与登记档案", district),
		directoryAuditCheck(doc, UnitInformationRuleID, directoryAuditAffiliationField, "表一 11 隶属关系与登记档案", affiliation),
	}
	return append(checks, directoryAuditDepartmentChecks(doc, record.SuperiorDepartment)...)
}

// directoryAuditDistrictValue 用途 限制档案比对在具备同口径的六位行政区划代码之间。
// 参数 text 为原件实填代码或已从名录归一的标准代码。
// 返回值 保留前导零的六位代码；其他格式留人工核对。
func directoryAuditDistrictValue(text string) string {
	if code := objectNumberDigits(text); len(code) == 6 {
		return code
	}
	return ""
}

// directoryAuditComparison 用途 用实际实填值与档案的对应字段核对，并保留字段自己的出处。
// 参数 doc、spec、registered、normalize 为表一原件、字段、档案值及归一规则，unavailable、label 为结果文案。
// 返回值 有原件定位的比对结论，值不完整或不可比时保留待核。
func directoryAuditComparison(doc Document, spec identityFieldSpec, registered string,
	normalize func(string) string, unavailable, label string,
) evaluation {
	var outcome evaluation
	readings := identityFieldReadings(doc, spec)
	for _, reading := range readings {
		outcome.addEvidence(reading.evidence...)
	}
	if len(readings) != 1 || normalize(readings[0].text) == "" || normalize(registered) == "" {
		outcome.Manual = []string{unavailable}
		return outcome
	}
	if normalize(readings[0].text) == normalize(registered) {
		outcome.Notes = []string{label + "一致"}
	} else {
		outcome.Failed = []string{label + "不一致，名录登记值为 “" + evidenceQuote(registered) + "”"}
	}
	return outcome
}

// directoryAuditAffiliation 用途 将实际勾选的隶属选项与已核定的单位名录比对。
// 参数 doc 为限定在表一的原件，registered 为名录中已明确登记的标准隶属类别。
// 返回值 隶属关系的确定性比对及实际勾选格，缺少任一依据时待核。
func directoryAuditAffiliation(doc Document, registered string) evaluation {
	var outcome evaluation
	readings := identityFieldReadings(doc, identityFieldSpecs[3])
	for _, item := range readings {
		outcome.addEvidence(item.evidence...)
	}
	if registered == "" {
		outcome.Manual = []string{"本地单位名录未核定隶属关系，实际勾选的归属待核"}
		return outcome
	}
	if len(readings) != 1 {
		outcome.Manual = []string{"表一 11 隶属关系缺少唯一可定位的实填依据"}
		return outcome
	}
	chosen := directoryAuditAffiliationValue(readings[0].text)
	switch {
	case chosen == "":
		outcome.Manual = []string{"表一 11 的隶属选项无法确认唯一本次实际勾选"}
	case chosen != registered:
		outcome.Failed = []string{"表一 11 隶属关系与本地单位名录不一致，名录登记为“" + registered + "”"}
	default:
		outcome.Notes = []string{"表一 11 实际勾选的隶属关系与本地单位名录一致"}
	}
	return outcome
}

// directoryAuditAffiliationValue 用途 从五个状态可识别的隶属选项中读取唯一勾选值。
// 参数 text 为表一 11 原件文字和实际方框标记。
// 返回值 已勾选类别的标准名称，勾选有歧义时为空。
func directoryAuditAffiliationValue(text string) string {
	if known, checked := affiliationBoxCount(text); known != affiliationOptionCount || checked != 1 {
		return ""
	}
	for _, option := range filingAffiliationOption.FindAllStringSubmatch(text, -1) {
		if option[1] != "" && strings.Contains("☑☒✓✔√", option[1]) {
			return strings.TrimSpace(strings.TrimLeft(option[2], "12349"))
		}
	}
	return ""
}

// directoryAuditDepartmentChecks 用途 将表三中的实际声明及部门名称与已核定的名录比对。
// 参数 doc 为已匹配单位的备案表，registered 为名录的主管部门、明确无或未核定空值。
// 返回值 按物理表三独立核对的回执。
func directoryAuditDepartmentChecks(doc Document, registered string) []AuditSubcheck {
	var checks []AuditSubcheck
	const title = "表三 07、08 上级行业主管部门与登记档案"
	spec := filingBranchChecklist{"grading_07", "07",
		"上级行业主管部门|是否有上级行业主管部门|有无上级行业主管部门", "responsible_entity", "有|是", "无|否"}
	for _, group := range filingSubcheckTables(doc, 3) {
		if _, _, found := branchChecklistRow(group, spec); !found {
			continue
		}
		status, choice, _ := filingChecklistInputs(doc, group, spec)
		name := branchFieldInput(doc, group.rows, "上级行业主管部门名称|行业主管部门名称")
		outcome := evaluation{Evidence: status.Evidence}
		if choice == "yes" {
			outcome.addEvidence(name.evidence...)
		}
		checkDirectoryDepartment(&outcome, registered, choice, name.text)
		check := directoryAuditCheck(doc, UnitInformationRuleID, directoryAuditDepartmentField, title, outcome)
		setFieldOccurrence(&check, doc, group.first)
		checks = append(checks, check)
	}
	if len(checks) != 0 {
		return checks
	}
	outcome := evaluation{Manual: []string{"表三 07、08 缺少可定位或可用的部门填报原文"}}
	return []AuditSubcheck{directoryAuditCheck(doc, UnitInformationRuleID, directoryAuditDepartmentField, title, outcome)}
}

// checkDirectoryDepartment 用途 按权威部门数据比较表三的有无声明和实际填写名称。
// 参数 outcome、registered、choice、name 为回执、名录值、实际选项及实填部门名。
// 返回值 无，未核定的空值和明确没有上级部门分别处理。
func checkDirectoryDepartment(outcome *evaluation, registered, choice, name string) {
	switch {
	case registered == "":
		outcome.Manual = []string{"本地单位名录未核定上级行业主管部门，表三 07、08 的实际归属待核"}
	case choice == "":
		outcome.Manual = []string{"表三 07 未能确认上级行业主管部门的实际有无选项"}
	case (registered == "无") != (choice == "no"):
		outcome.Failed = []string{"表三 07 上级行业主管部门有无与本地单位名录不一致，名录登记为“" +
			evidenceQuote(registered) + "”"}
	case choice == "yes" && !branchActualValue(name):
		outcome.Manual = []string{"表三 08 缺少已勾选为有的上级行业主管部门实填名称"}
	case choice == "yes" && comparable(name) != comparable(registered):
		outcome.Failed = []string{"表三 08 上级行业主管部门名称与本地单位名录不一致，名录登记为“" +
			evidenceQuote(registered) + "”"}
	default:
		outcome.Notes = []string{"表三填报的上级行业主管部门与本地单位名录一致"}
	}
}

// directoryAuditCheck 用途 发布本地档案核验，并使缺项尽量指向实际检查的值格。
// 参数 doc、rule、key、title、outcome 为原件、审核规则、字段、标题和判断依据。
// 返回值 带原件锚点的独立核验回执。
func directoryAuditCheck(doc Document, rule, key, title string, outcome evaluation) AuditSubcheck {
	check := plannedFieldSubcheck(doc, rule, key, title, outcome)
	if len(check.Evidence) != 0 {
		setFieldOccurrence(&check, doc, check.Evidence[0].Location)
	}
	if len(outcome.Manual) != 0 && check.Status == "insufficient_evidence" {
		check.Message = strings.Join(outcome.Manual, "。")
	}
	return check
}
