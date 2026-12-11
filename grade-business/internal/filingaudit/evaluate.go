package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type evaluation struct {
	Evidence        []Evidence
	Failed          []string
	Manual          []string
	Notes           []string
	objectAmbiguous bool
	findings        []reviewFinding
}

type auditInput struct {
	entries
	unit Unit
	date time.Time
	docs []Document
}

// ruleEvaluators 按稳定规则标识登记本地确定性实现。
// 目录顺序不再与实现顺序耦合，新增规则时未登记实现会显式降为待核，而不是错配到下一条规则。
var ruleEvaluators = map[string]func(*evaluation, auditInput){}

// Evaluate 根据正文和可信名录按规则目录顺序返回确定性结论。
// 参数 docs 为实际备案材料，unit 为关联名录，asOf 为本次执行日期。
// 返回值 每项的状态、理由及真实原文依据。
func Evaluate(docs []Document, unit Unit, asOf time.Time) []Result {
	return EnforceEvidenceBoundResults(evaluateSelectedRules(docs, unit, asOf, catalog))
}

// evaluateSelectedRules 用途 按正式目录顺序运行指定的本地正文规则。
// 参数 docs 为备案原件，unit 为名录，asOf 为核对日期，rules 为本轮待核规则。
// 返回值 每项的状态、理由及原件依据。
func evaluateSelectedRules(docs []Document, unit Unit, asOf time.Time, rules []Rule) []Result {
	original := FilingReviewMaterials(docs)
	docs = slices.DeleteFunc(suppressIndustryRemarksForModel(original), filingFormIsEmptyTemplate)
	data := auditInput{collect(docs), unit, asOf, docs}
	emptyTemplateOnly := len(original) > 0 && len(docs) == 0
	results := make([]Result, 0, len(rules))
	ambiguous := hasAmbiguousObjectNumbers(docs)
	for _, rule := range catalog {
		if !slices.ContainsFunc(rules, func(selected Rule) bool { return selected.ID == rule.ID }) {
			continue
		}
		if emptyTemplateOnly {
			results = append(results, Result{RuleID: rule.ID, Status: "manual", Message: filingEmptyTemplateMessage})
			continue
		}
		evaluate, registered := ruleEvaluators[rule.ID]
		if !registered {
			results = append(results, Result{RuleID: rule.ID, Status: "manual",
				Message: "规则未登记本地核验实现，请人工核实。"})
			continue
		}
		outcome := evaluation{objectAmbiguous: ambiguous}
		evaluate(&outcome, data)
		result := Result{RuleID: rule.ID, Status: "pass", Message: "已核对规则所需字段，未发现不一致。", Evidence: outcome.Evidence}
		switch {
		case len(outcome.Failed) > 0:
			result.Status, result.Message = "fail", strings.Join(outcome.Failed, "；")+"。"
		case len(outcome.Manual) > 0:
			result.Status, result.Message = "manual", strings.Join(outcome.Manual, "；")+"。"
		case rule.ID == "filing_certificate" && unusedTechnologies(data):
			result.Status, result.Message = "not_applicable", "备案表明确填写未采用云计算及大数据场景。"
		}
		if len(outcome.Notes) != 0 {
			result.Message += strings.Join(outcome.Notes, "。") + "。"
		}
		result.findings = outcome.findings
		result.CrossMaterial = slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
			return finding.Kind == "cross_defect"
		})
		results = append(results, result)
	}
	preserveFilingFormFindings(results, docs)
	applyIndustrySelectionFindings(results, original)
	preserveUnsentTopologies(results, docs)
	return results
}

// hasAmbiguousObjectNumbers 用途 识别批次内实际填报的不同对象编号。
// 参数 docs 为同一批次中实际读取的原件。
// 返回值 发现多个编号时为真，字段差异进入人工识别对象后再比对。
func hasAmbiguousObjectNumbers(docs []Document) bool {
	var first string
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		values, _ := valuesFor(reportedLevelFields(doc)["object"], codeValue)
		for _, number := range values {
			if first != "" && first != number {
				return true
			}
			first = number
		}
	}
	return false
}

// read 读取实际命中的值并附上有限数量的不重复原文。
// 参数 values、normalize 为候选字段及规范化方法。
// 返回值 可参与比对的不同值。
func (out *evaluation) read(values []value, normalize func(string) string) []string {
	keys, evidence := valuesFor(values, normalize)
	out.addEvidence(evidence...)
	return keys
}

// addEvidence 用途 追加可定位的真实依据，避免重复和证据过多。
// 参数 evidence 为各材料已经核实的原文位置。
// 返回值 无。
func (out *evaluation) addEvidence(evidence ...Evidence) {
	for _, item := range evidence {
		if len(out.Evidence) >= 18 {
			break
		}
		if !slices.Contains(out.Evidence, item) {
			out.Evidence = append(out.Evidence, item)
		}
	}
}

// compare 检查所需材料的字段是否齐全且可比对。
// 参数 label 为业务字段，strict 表示差异能直接判定异常，normalize 和 groups 为比较方法和字段组。
// 返回值 无，比较情况写入本项结论。
func (out *evaluation) compare(label string, strict bool, normalize func(string) string, groups ...[]value) {
	var keys []string
	missing := false
	for _, group := range groups {
		values := out.read(group, normalize)
		missing = missing || len(values) == 0
		for _, key := range values {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	switch {
	case len(keys) > 1 && strict && !out.objectAmbiguous:
		out.Failed = append(out.Failed, label+"存在明确差异")
	case len(keys) > 1:
		out.Manual = append(out.Manual, label+"表述不同，请核对原文")
	case missing:
		out.Manual = append(out.Manual, label+"缺少可比对字段")
	}
}

// require 至少要求一个明确填写的字段存在。
// 参数 label、values 为业务提示和候选原文。
// 返回值 无，缺项写入人工核实理由。
func (out *evaluation) require(label string, values []value) {
	if len(out.read(values, comparable)) == 0 {
		out.Manual = append(out.Manual, "未提取到"+label)
	}
}

// evaluateObjectNumber 用途 分别核对五位定级对象编号、本次数量和含本次的累计数。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateObjectNumber(out *evaluation, in auditInput) {
	formFields := in.entries[form]
	for _, doc := range in.docs {
		if doc.Kind == form {
			evaluateFilingNumber(out, doc)
		}
	}
	if formFields == nil {
		out.Manual = append(out.Manual, filingObjectSerialPending)
	}
	ids, _ := valuesFor(formFields["object"], objectNumberValue)
	reportIDs := out.read(in.entries[report]["object"], objectNumberValue)
	current := out.read(formFields["current_count"], objectCountValue)
	total := out.read(formFields["total_count"], objectCountValue)
	switch {
	case len(current) > 1:
		out.Failed = append(out.Failed, "表一 14 出现多个不同的本次备案对象数量")
	case len(current) == 0:
		out.Manual = append(out.Manual, "未提取到表一 14 本次备案的定级对象数量")
	case current[0] != strconv.Itoa(len(ids)):
		out.Manual = append(out.Manual, "表一 14 与可读取的不同对象编号数量有差异，请核对本次表二及表三")
	default:
		for _, id := range reportIDs {
			if !slices.Contains(ids, id) {
				out.Failed = append(out.Failed, "定级报告中出现备案表未列明的定级对象编号")
				break
			}
		}
	}
	// 有原件物理表一时，表内数量关系由 preserveFilingFormFindings 按同一物理表复算。
	if slices.ContainsFunc(in.docs, func(doc Document) bool {
		return doc.Kind == form && slices.ContainsFunc(doc.Lines, func(line Line) bool {
			return line.FormRow != nil && line.FormRow.Table == 1
		})
	}) {
		current = nil
	}
	checkCumulativeObjectCount(out, current, total)
}

// checkCumulativeObjectCount 用途 比较备案表两项合计，保留累计实际值的人工核验。
// 参数 out、current、total 为结论，以及表一 14 和 15 的可读数量。
// 返回值 无。
func checkCumulativeObjectCount(out *evaluation, current, total []string) {
	switch {
	case len(total) > 1:
		out.Failed = append(out.Failed, "表一 15 出现多个不同的累计总数")
	case len(total) == 0:
		out.Manual = append(out.Manual, "未提取到表一 15 定级对象总数（含本次备案）")
	default:
		if len(current) == 1 {
			currentCount, _ := strconv.Atoi(current[0])
			totalCount, _ := strconv.Atoi(total[0])
			if totalCount < currentCount {
				out.Failed = append(out.Failed, "表一 15 累计总数小于本次备案的定级对象数量")
				return
			}
		}
		out.Manual = append(out.Manual, "累计总数待人工核实，请核对本单位已备案通过的历史对象及本次对象")
	}
}

// evaluateSystemInformation 用途 核对系统名称及定级结论表的名称实填值。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateSystemInformation(out *evaluation, in auditInput) {
	out.compare("系统名称", true, dateObjectName, in.entries[form]["system"], in.entries[report]["system"])
	for _, doc := range in.docs {
		if doc.Kind != report {
			continue
		}
		if anchor := identityReportAnchor(doc); anchor.Location != "" && len(reportConclusionNames(doc)) == 0 {
			out.Manual = append(out.Manual, "定级报告 R14 结论表的定级对象名称实填格空白或不可读")
			out.addEvidence(anchor)
		}
	}
}

// evaluateUnitInformation 用途 核对同一角色的单位名称、名录信息及表一格式和勾选。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateUnitInformation(out *evaluation, in auditInput) {
	a, b := in.entries[form], in.entries[report]
	out.compare("单位名称", true, comparable, a["unit"], b["unit"])
	var names []value
	for _, doc := range in.docs {
		if doc.Kind == form {
			names = append(names, unitComparisonReadings(doc)...)
		}
	}
	if len(names) == 0 {
		names = a["unit"]
	}
	out.matchDirectory("单位名称", names, in.unit.directoryName(), comparable)
	compareFilingCreditCode(out, a["credit"], in.unit)
	districtCodeCheck(out, a["district_code"])
	affiliationCheck(out, a["relation"])
}

// matchDirectory 用途 将材料明确值和同一备案所绑定的名录值比较。
// 参数 label、values、registered、normalize 分别为提示、原文、名录值和归一化方法。
// 返回值 无。原文缺失与名录未绑定分别说明，两者都有且一致时记录已核对事实。
func (out *evaluation) matchDirectory(label string, values []value, registered string, normalize func(string) string) {
	candidates := out.read(values, normalize)
	known := normalize(registered)
	switch {
	case len(candidates) == 0:
		out.Manual = append(out.Manual, label+"缺少可定位的实填原文")
	case known == "":
		out.Manual = append(out.Manual, "备案表"+label+"已填写，本备案未绑定单位名录，提示：本地名录暂未收录该单位（待核实）")
	case len(candidates) > 1 || candidates[0] != known:
		message := label + "与本地单位名录不一致"
		out.Failed = append(out.Failed, message)
		_, refs := valuesFor(values, normalize)
		out.findings = append(out.findings, reviewFinding{Kind: "defect", Text: message,
			Source: "local_rules", Evidence: refs})
	default:
		out.Notes = append(out.Notes, "备案表"+label+"与本地单位名录一致")
	}
}

// evaluateDates 用途 核对备案表同一对象的两个填报日期，以及可完整配对的双边日期。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateDates(out *evaluation, in auditInput) {
	a, b := in.entries[form], in.entries[report]
	evaluateFilingFormDates(out, in.docs)
	if len(out.read(a["classification_date"], dateValue)) == 0 {
		out.Manual = append(out.Manual, "备案表表三 04 定级时间无法确认")
	}
	operation := out.read(a["commission_date"], dateValue)
	if len(operation) == 0 {
		out.Manual = append(out.Manual, "备案表投入运行时间无法确认")
	}
	compareMaterialDates(out, in.docs, b)
	for _, date := range operation {
		if date > in.date.Format("2006-01-02") {
			out.Manual = append(out.Manual, "填写的投入运行时间晚于预审日期，请确认是否为计划日期")
			break
		}
	}
}

// compareMaterialDates 用途 按已确认的同一定级对象核对两份主材料的同口径日期。
// 参数 out、docs、classification 为结论、原件及报告已定位的日期字段。
// 返回值 无，无法可靠配对或日期值不唯一时记录待核实。
func compareMaterialDates(out *evaluation, docs []Document, classification map[string][]value) {
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	reportHasDates := len(classification["classification_date"])+len(classification["commission_date"]) != 0
	if reportDoc == nil || formDoc == nil {
		if reportHasDates {
			out.Manual = append(out.Manual, dateComparisonPending)
		}
		return
	}
	right := crossMaterialDateFields(*reportDoc)
	if !reportHasDates && len(right) == 0 {
		return
	}
	if out.objectAmbiguous || !sameDateComparisonObject(*formDoc, *reportDoc) {
		out.addEvidence(dateFieldEvidence(right)...)
		out.Manual = append(out.Manual, dateComparisonPending)
		return
	}
	resolved := localDateResolutions(*formDoc, *reportDoc)
	for _, field := range comparedDateFields {
		if len(classification[field.id])+len(right[field.id]) == 0 {
			continue
		}
		index := slices.IndexFunc(resolved, func(item crossDateResolution) bool {
			return item.finding.Field == crossDateFieldPrefix+field.id
		})
		if index < 0 {
			out.addEvidence(dateFieldEvidence(right)...)
			out.Manual = append(out.Manual, "请核对备案表与定级报告的"+field.label+"实填值")
			continue
		}
		item := resolved[index]
		out.addEvidence(item.finding.Evidence...)
		out.findings = append(out.findings, item.finding)
		if item.finding.Kind == "cross_defect" {
			out.Failed = append(out.Failed, item.statement)
		}
	}
}

// dateFieldEvidence 用途 汇总已定位的双边可比日期作为人工核对线索。
// 参数 fields 为按同口径识别的实填日期。
// 返回值 按规则顺序排列的原件日期出处。
func dateFieldEvidence(fields map[string][]value) []Evidence {
	var refs []Evidence
	for _, field := range comparedDateFields {
		_, found := valuesFor(fields[field.id], strings.TrimSpace)
		refs = append(refs, found...)
	}
	return refs
}

// evaluateSeals 捕获写明的缺章结论，纸质或图片章印交由人工。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateSeals(out *evaluation, in auditInput) {
	for _, kind := range []string{form, report} {
		values := in.entries[kind]["seal"]
		out.read(values, comparable)
		_, missing := valuesFor(values, func(text string) string {
			switch key := comparable(text); key {
			case "未盖章", "未用章", "缺章":
				return key
			default:
				return ""
			}
		})
		if len(missing) != 0 {
			field := "filing_cover_seal"
			if kind == report {
				field = "report_seal"
			}
			message := "原件明确记载存在未盖章材料"
			out.Failed = append(out.Failed, message)
			out.findings = append(out.findings, reviewFinding{
				Kind: "defect", Field: field, Text: message, Source: "local_rules", Evidence: missing,
			})
			return
		}
	}
	out.Manual = append(out.Manual, "请按保护等级核对适用的用章要求并查验原件章印")
}

// evaluateResponsiblePerson 用途 核对备案表第 08 栏和定级报告 R05 的真实姓名。
// 参数 out、in 为结论及材料事实。
// 返回值 无，专家签字由相应辅助材料审核。
func evaluateResponsiblePerson(out *evaluation, in auditInput) {
	evaluateResponsibilityContact(out, in.docs)
}

// evaluateLevels 用途 核对两份材料的保护等级、报告矩阵选中格及备案表实际勾选。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateLevels(out *evaluation, in auditInput) {
	formGrades, reportGrades := make(map[string][]value), make(map[string][]value)
	var forms, reports []Document
	for _, defect := range carriedFinalGradeFindings(in.docs) {
		out.Failed = append(out.Failed, defect.Text)
		out.findings = append(out.findings, defect)
		out.addEvidence(defect.Evidence...)
	}
	for _, doc := range in.docs {
		switch doc.Kind {
		case form:
			forms = append(forms, doc)
			for key, values := range inspectFilingProtectionLevels(out, doc) {
				formGrades[key] = append(formGrades[key], values...)
			}
		case report:
			reports = append(reports, doc)
			for key, values := range checkReportProtection(out, doc) {
				reportGrades[key] = append(reportGrades[key], values...)
			}
		}
	}
	var object string
	if len(forms) == 1 && len(reports) == 1 &&
		separateMaterialSources(forms[0].evidenceAt("", ""), reports[0].evidenceAt("", "")) {
		object = dateComparisonObject(forms[0], reports[0])
		if protectionMatrixAlignmentApplicable(forms[0], reports[0]) {
			for _, outcome := range protectionMatrixPairOutcomes(forms[0], reports[0], object) {
				out.addEvidence(outcome.Evidence...)
				out.Failed = append(out.Failed, outcome.Failed...)
				out.Manual = append(out.Manual, outcome.Manual...)
				out.Notes = append(out.Notes, outcome.Notes...)
				out.findings = append(out.findings, outcome.findings...)
			}
		}
	}
	comparablePair := object != ""
	if !comparablePair && len(forms) > 0 && len(reports) > 0 {
		out.Manual = append(out.Manual, "请按同一定级对象配对备案表与定级报告后核对各项等级")
	}
	for _, field := range []struct{ key, label, formField, reportField string }{
		{"level", "最终安全保护等级", "表三 03", "R14"},
		{"business_level", "业务信息安全保护等级", "表三 01", "R09"},
		{"system_level", "系统服务安全保护等级", "表三 02", "R13"},
	} {
		formValues, reportValues := out.read(formGrades[field.key], levelValue), out.read(reportGrades[field.key], levelValue)
		if len(formValues) == 0 {
			out.Manual = append(out.Manual, "备案表"+field.formField+"未提取到"+field.label)
		} else if len(formValues) > 1 {
			out.Manual = append(out.Manual, "备案表"+field.formField+"有多个"+field.label+"，请按对象核对")
		}
		if len(reportValues) == 0 {
			out.Manual = append(out.Manual, "定级报告 "+field.reportField+" 未提取到"+field.label)
		} else if len(reportValues) > 1 {
			out.Manual = append(out.Manual, "定级报告 "+field.reportField+" 有多个"+field.label+"，请按对象核对")
		}
		if comparablePair && len(formValues) == 1 && len(reportValues) == 1 && formValues[0] != reportValues[0] {
			out.Failed = append(out.Failed, "备案表"+field.formField+"与定级报告 "+field.reportField+" 的"+field.label+"不一致")
		}
	}
}

// evaluateAssets 用途 保留拓扑资产和网络拓扑描述的候选证据，未经原图观察时等待图文核验。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateAssets(out *evaluation, in auditInput) {
	for _, doc := range in.docs {
		if doc.Kind != report {
			continue
		}
		for _, item := range topologyAssetTextSources(doc, 0) {
			out.addEvidence(item.Ref)
		}
	}
	out.Manual = append(out.Manual, "请核对网络拓扑图与同对象的网络拓扑描述中的资产名称和数量")
}

// evaluateCarriedData 用途 对照实填数据级别与类型，并分别核对表六单位间流转及处理者交互。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateCarriedData(out *evaluation, in auditInput) {
	for _, defect := range localCarriedGradeConflicts(in.docs) {
		out.Failed = append(out.Failed, defect.Text)
		out.findings = append(out.findings, defect)
		out.addEvidence(defect.Evidence...)
	}
	a, b := in.entries[report], in.entries[form]
	out.require("定级报告承载数据", a["data"])
	var formDetails []map[string][]value
	for _, doc := range in.docs {
		if doc.Kind == form {
			formDetails = append(formDetails, filingDetailFacts(doc))
		}
	}
	if len(b["data"])+len(b["sharing"])+len(b["recipient"]) == 0 &&
		!slices.ContainsFunc(formDetails, func(fields map[string][]value) bool { return len(fields) > 0 }) {
		out.Manual = append(out.Manual, "请确认备案表表六是否适用及是否有可比对的数据")
		return
	}
	out.compare("定级报告与备案表表六的承载数据", false, listValue, a["data"], b["data"])
	var hasInternalFlow bool
	for _, fields := range formDetails {
		hasInternalFlow = hasInternalFlow || len(fields[filingInternalFlowField]) > 0
		for _, key := range []string{
			filingInternalFlowField, filingExternalInteractionField, filingDataDepartmentField, filingDataOfficerField,
		} {
			out.read(fields[key], strings.TrimSpace)
		}
	}
	if !hasInternalFlow && len(b["sharing"])+len(b["recipient"]) > 0 {
		out.Manual = append(out.Manual, "请核对表六第 10 项数据流转对象的内部归属")
	}
}

// evaluateResponsibleEntity 校对责任主体、可证实的自运维关系和投入运行时间。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateResponsibleEntity(out *evaluation, in auditInput) {
	a, b := in.entries[form], in.entries[report]
	responsible := responsibleEntityValues(b["responsible"])
	out.compare("责任主体与备案单位", true, comparable, a["unit"], responsible)
	if len(b["commission_date"]) != 0 {
		out.compare("投入运行时间", true, dateValue, a["commission_date"], b["commission_date"])
	}
	// 运维主体可以与定级责任单位不同（委托运维），这里只核对是否唯一、明确。
	maintenance := maintenanceEntityValues(b["maintenance"], b["responsible"])
	switch keys := out.read(maintenance, comparable); {
	case len(keys) == 0:
		out.Manual = append(out.Manual, "未提取到可核对的运维主体")
	case len(keys) > 1:
		out.Manual = append(out.Manual, "运维主体存在多个不同表述，请核对原文")
	default:
		out.Notes = append(out.Notes, "已识别运行维护主体")
	}
}

// responsibleClauses 按责任主体章节的明确句式取实际单位，不把整段叙述当成单位名称。
var responsibleClauses = []*regexp.Regexp{
	regexp.MustCompile(`([^，。；;]{2,60}?)(?:为|是)该?定级对象的?定级责任单位`),
	regexp.MustCompile(`定级责任单位[：:为]?([^，。；;]{2,60})`),
	regexp.MustCompile(`系统由([^，。；;]{2,60}?)(?:建设|承建)`),
}

// responsibleEntityValues 用途 从明确句式提取责任主体，无法提取时保留待核而不是比较整段叙述。
// 参数 values 为责任主体章节的原文值。
// 返回值 可比较的单位名称；长段落未命中明确句式时不返回。
func responsibleEntityValues(values []value) []value {
	result := make([]value, 0, len(values))
	for _, item := range values {
		text := strings.TrimSpace(item.text)
		if text == "" {
			continue
		}
		if utf8.RuneCountInString(text) <= 40 && !strings.ContainsAny(text, "。；;，,") {
			result = append(result, item)
			continue
		}
		if entity := responsibleEntityFrom(text); entity != "" {
			item.text = entity
			result = append(result, item)
		}
	}
	return result
}

// maintenanceClauses 按“目前由X负责运行维护”等明确句式取实际运维主体。
var maintenanceClauses = []*regexp.Regexp{
	regexp.MustCompile(`目前由([^，。；;]{2,60}?)(?:负责)?(?:运行维护|运维)`),
	regexp.MustCompile(`(?:运维|运行维护)(?:主体|单位)[：:为]?([^，。；;]{2,60})`),
}

// maintenanceEntityValues 用途 从明确句式提取运维主体，不把整段叙述当成单位名称。
// 参数 registered 为已按运维主体登记的短值，paragraphs 为责任主体章节原文。
// 返回值 可比较的运维主体名称；未命中明确句式时不返回。
func maintenanceEntityValues(registered, paragraphs []value) []value {
	var result []value
	appendValue := func(item value, allowShort bool) {
		text := strings.TrimSpace(item.text)
		if text == "" {
			return
		}
		if allowShort && utf8.RuneCountInString(text) <= 40 && !strings.ContainsAny(text, "。；;，,") {
			result = append(result, item)
			return
		}
		for _, pattern := range maintenanceClauses {
			match := pattern.FindStringSubmatch(text)
			if match == nil {
				continue
			}
			entity := strings.TrimSpace(match[1])
			if filled(entity) {
				item.text = entity
				result = append(result, item)
				break
			}
		}
	}
	for _, item := range registered {
		appendValue(item, true)
	}
	for _, item := range paragraphs {
		appendValue(item, false)
	}
	return result
}

// responsibleEntityFrom 用途 按“X为该定级对象的定级责任单位”等明确句式取单位名称。
// 参数 text 为责任主体章节原文。
// 返回值 明确写出的责任单位，未命中时为空。
func responsibleEntityFrom(text string) string {
	for _, pattern := range responsibleClauses {
		if match := pattern.FindStringSubmatch(text); match != nil {
			entity := strings.TrimSpace(strings.TrimPrefix(match[1], "由"))
			if filled(entity) {
				return entity
			}
		}
	}
	return ""
}

// evaluateCertificate 用途 逐份核对表四采用选项及同栏已附证明的情况。
// 参数 out、in 为结论及材料事实。
// 返回值 无。
func evaluateCertificate(out *evaluation, in auditInput) {
	found := false
	for _, doc := range in.docs {
		if doc.Kind != form {
			continue
		}
		found = true
		fields := collect([]Document{doc})[form]
		checkTechnologyCertificate(out, doc, fields, "cloud", "云计算")
		checkTechnologyCertificate(out, doc, fields, "bigdata", "大数据")
	}
	if !found {
		out.Manual = append(out.Manual, "请确认备案表是否采用云计算和大数据")
	}
}

// checkTechnologyCertificate 用途 分别核对技术选项、证明存在及平台归属。
// 参数 out、doc、fields 为结论、备案表原件及其字段，key、label 为技术标识和名称。
// 返回值 无，图像内容或平台归属不清时保留待核结论。
func checkTechnologyCertificate(out *evaluation, doc Document, fields map[string][]value, key, label string) {
	values := out.read(fields[key], technologyChoice)
	pictures := certificateImageEvidence(doc, key)
	out.addEvidence(pictures...)
	switch {
	case len(values) != 1:
		out.Manual = append(out.Manual, "请确认备案表是否采用"+label)
	case values[0] == "yes":
		out.require("备案表"+label+"平台名称", fields[key+"_name"])
		if len(pictures) != 0 {
			out.Manual = append(out.Manual, label+"平台备案证明栏已附内嵌图片，请核对图片内容及平台归属")
		} else {
			out.read(fields[key+"_proof"], comparable)
			out.Manual = append(out.Manual, "请核对备案表内的"+label+"备案证明字段和可对应的证明材料")
		}
	}
}

// unusedTechnologies 判断备案表是否明确声明两类证明均不适用。
// 参数 in 为当前备案事实。
// 返回值 两项场景均填未采用时为真。
func unusedTechnologies(in auditInput) bool {
	cloud, _ := valuesFor(in.entries[form]["cloud"], technologyChoice)
	bigData, _ := valuesFor(in.entries[form]["bigdata"], technologyChoice)
	return slices.Equal(cloud, []string{"no"}) && slices.Equal(bigData, []string{"no"})
}

var knownDate = regexp.MustCompile(`^([0-9]{4})\s*[年./-]\s*([0-9]{1,2})\s*[月./-]\s*([0-9]{1,2})\s*日?$`)
var knownLevel = regexp.MustCompile(`^(?:第)?([一二三四五1-5])(?:级|等)?$`)
var checkedLevelOption = regexp.MustCompile(`[√☑■▣●◉✓]\s*(?:第)?([一二三四五1-5])(?:级|等)?`)

// dateValue 用途 将的确存在的日期和原件版式空白统一为年月日格式。
// 参数 text 为日期字段原文。
// 返回值 年月日格式，无法确认时为空。
func dateValue(text string) string {
	match := knownDate.FindStringSubmatch(strings.Join(strings.Fields(text), " "))
	if match == nil {
		return ""
	}
	date, err := time.Parse("2006-1-2", strings.Join(match[1:], "-"))
	if err != nil {
		return ""
	}
	return date.Format("2006-01-02")
}

// levelValue 统一五级保护等级表示。
// 参数 text 为原始等级字段。
// 返回值 数字等级，不能解析时为空。
func levelValue(text string) string {
	// 备案表旧版文字层把五个等级写成一行勾选项，只接受唯一勾选的等级。
	if level := checkedLevelValue(text); level != "" {
		return level
	}
	match := knownLevel.FindStringSubmatch(comparable(text))
	if match == nil {
		return ""
	}
	level, _ := levelNumber(match[1])
	return level
}

// checkedLevelValue 用途 从一行勾选项中取唯一勾选的等级。
// 参数 text 为原件中的一行选项。
// 返回值 唯一勾选的等级数字；没有勾选或多个勾选时为空。
func checkedLevelValue(text string) string {
	matches := checkedLevelOption.FindAllStringSubmatch(text, -1)
	if len(matches) != 1 {
		return ""
	}
	level, ok := levelNumber(matches[0][1])
	if !ok {
		return ""
	}
	return level
}

// levelNumber 用途 把一二三四五或半角数字等级归一为 1-5。
// 参数 token 为单个等级字符。
// 返回值 等级数字及能否识别。
func levelNumber(token string) (string, bool) {
	if level := strings.Index("一二三四五", token); level >= 0 {
		return strconv.Itoa(level/3 + 1), true
	}
	if len(token) == 1 && token[0] >= '1' && token[0] <= '5' {
		return token, true
	}
	return "", false
}

// codeValue 保留编号内部符号，避免将不同编号合并。
// 参数 text 为材料中的对象编号或信用代码。
// 返回值 忽略大小写和首尾空白后的值。
func codeValue(text string) string { return strings.ToUpper(strings.TrimSpace(text)) }

// objectNumberValue 用途 归一当前五位及历史六位编号，供对象关联使用。
// 参数 text 为定位到编号字段的实际原文。
// 返回值 保留前导零并区分两种长度的实际编号。本栏格式是否合规由表二规则判定。
func objectNumberValue(text string) string {
	digits := objectNumberDigits(text)
	if len(digits) != objectNumberLength && len(digits) != legacyObjectNumberLength {
		return ""
	}
	if strings.Trim(digits[objectNumberYearDigits:], "0") == "" {
		return ""
	}
	return digits
}

// objectNumberDigits 用途 将编号栏内的半角及全角数字归一为半角，忽略排版空白。
// 参数 text 为编号或顺序号的实际文字。
// 返回值 保留前导零的数字串，出现其他内容时为空。
func objectNumberDigits(text string) string {
	digits := strings.Join(strings.Fields(text), "")
	digits = strings.Map(func(ch rune) rune {
		if ch >= '０' && ch <= '９' {
			return ch - '０' + '0'
		}
		return ch
	}, digits)
	if strings.IndexFunc(digits, func(ch rune) bool {
		return ch < '0' || ch > '9'
	}) >= 0 {
		return ""
	}
	return digits
}

// objectCountValue 用途 读取带单位或空白的非负整数量。
// 参数 text 为表一数量字段原文。
// 返回值 十进制数量，无法确定时为空。
func objectCountValue(text string) string {
	count := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "个"))
	n, err := strconv.Atoi(count)
	if err != nil || n < 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// yesNo 只匹配文本里明确填写的采用或存在状态。
// 参数 text 为原始是非字段。
// 返回值 yes、no 或未知时的空值。
func yesNo(text string) string {
	switch comparable(text) {
	case "是", "有", "采用", "已采用", "存在", "有单位间数据流转":
		return "yes"
	case "否", "无", "未采用", "不采用", "不存在", "不涉及", "无单位间数据流转":
		return "no"
	default:
		return ""
	}
}

// listValue 比较列表时消除顺序和常见分隔符差异。
// 参数 text 为原文中的列表或简要描述。
// 返回值 排序后的标准值，简称的图片引用返回为空。
func listValue(text string) string {
	if strings.HasPrefix(comparable(text), "见附图") || strings.HasPrefix(comparable(text), "见图") {
		return ""
	}
	values := strings.FieldsFunc(text, func(ch rune) bool { return strings.ContainsRune("、，,；;\n", ch) })
	flat := make([]string, 0, len(values))
	for _, item := range values {
		if item := comparable(item); item != "" {
			flat = append(flat, item)
		}
	}
	slices.Sort(flat)
	return strings.Join(slices.Compact(flat), "|")
}
