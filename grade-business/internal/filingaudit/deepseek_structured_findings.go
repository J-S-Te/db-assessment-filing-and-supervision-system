package filingaudit

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const structuredFindingsPrompt = `
逐条输出发现时，在所属审核项内附加 findings。每条包含 kind（defect、cross_defect、pending、compare 或 checked）、
field（稳定英文标识）、code（适用的 R01 到 R14）、subject（实际定级对象）、place（原件位置）、text（具体问题）和
本条自己的 evidence。关联同一问题时沿用原 field 和出处，多个对象或位置分开记录。明确缺陷需有本条引文，
跨材料结论引用同对象和同口径的双方原文。最终安全保护等级比对使用 form_report_final_level，与分项分别列出。
引用跨材料差异时保留实际字段和值，表格中有空白间隔时引用原有间隔，不添加原件里没有的冒号。
系统名称使用 system_name，归 system_information。单位名称用 filing_unit_name，统一社会信用代码用 filing_unit_credit_code，表一 05 行政区划代码用 district_code，表一 11 隶属关系用 filing_affiliation，均归 unit_information。表三两个日期是否同日使用 filing_form_dates，归 classification_date。
表二 02 四位顺序号使用 object_number，place 指向实际数字格。表一 14 本次备案数量使用 current_count，表一 15 累计数量使用 total_count，两栏合计关系使用 object_count_relation，均归 object_number。表六标题编号使用 filing_data_caption，归 carried_data。
表一 08 与 R05 直接负责主管人员姓名使用 responsibility_contact_name，归 responsible_person。
表二 05 地理服务范围及服务对象的填写状态分别使用 filing_service_scope、filing_service_audience；表二 07 网络互联实填使用 filing_interconnection，三项归 business_description。
表六 04、05 的实填分别使用 filing_data_department、filing_data_officer。第 10 项外部单位的数据来源及流出使用 filing_internal_data_flow，第 11 项与其他数据处理者的交互使用 filing_external_data_interaction，均归 carried_data。
云计算和大数据的勾选分别使用 cloud_adoption、bigdata_adoption；证明已提供用 cloud_certificate_presence 或 bigdata_certificate_presence；内容与平台核验用 cloud_certificate_content 或 bigdata_certificate_content。附图位置只支持已提供。
R09 引用报告实填数据分类及业务等级。R13 引用表二实际选择，表题只用于定位。R14 引用明确填写的最终等级及分项。
R14 结论表对象名称使用 report_conclusion_object_name，归 system_information，place 和引文定位到名称表头正下方的实填值。与表二 01 比对时引用双方的实填名称。
R02 图文资产名称使用 topology_asset_identity，数量使用 topology_asset_count。名称不一致时，在 subject 写图文都明确标注的同一资产标识，diagramAssetName 和 descriptionAssetName 分别填写两个出处的实际名称，两侧引文同时包含各自的实际名称与共同标识。缺少共同标识时记录待核。名称一致时 subject 使用实际名称。
`

type aiFinding struct {
	Kind                 string       `json:"kind"`
	Field                string       `json:"field"`
	Code                 string       `json:"code,omitempty"`
	Subject              string       `json:"subject,omitempty"`
	Place                string       `json:"place,omitempty"`
	Text                 string       `json:"text"`
	DiagramAssetName     string       `json:"diagramAssetName,omitempty"`
	DescriptionAssetName string       `json:"descriptionAssetName,omitempty"`
	Evidence             []aiCitation `json:"evidence,omitempty"`
}

type reviewFinding struct {
	Kind                 string     `json:"kind"`
	Field                string     `json:"field,omitempty"`
	Code                 string     `json:"code,omitempty"`
	Subject              string     `json:"subject,omitempty"`
	Place                string     `json:"place,omitempty"`
	Text                 string     `json:"text"`
	Source               string     `json:"source,omitempty"`
	DiagramAssetName     string     `json:"diagramAssetName,omitempty"`
	DescriptionAssetName string     `json:"descriptionAssetName,omitempty"`
	Evidence             []Evidence `json:"evidence,omitempty"`
}

var structuredField = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
var reportFindingRules = map[string]string{
	"R01": "responsible_entity", "R02": "assets", "R03": "business_description",
	"R04": "carried_data", "R05": "responsible_entity", "R06": "carried_data",
	"R07": "protection_level", "R08": "protection_level", "R09": "protection_level",
	"R10": "business_description", "R11": "protection_level", "R12": "protection_level",
	"R13": "protection_level", "R14": "protection_level",
}

// verifiedFinding 用途 按所属规则和实际提供的独立引文核验一条模型发现。
// 参数 rule、raw、index 为正式规则、模型发现和本轮可用来源。
// 返回值 脱敏且经现有证据门禁校验的发现，以及是否应保留。
func verifiedFinding(rule string, raw aiFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if !slices.Contains([]string{"defect", "cross_defect", "pending", "compare", "checked"}, raw.Kind) {
		return reviewFinding{}, false
	}
	finding := reviewFinding{Kind: raw.Kind, Field: strings.ToLower(strings.TrimSpace(raw.Field)),
		Code: strings.ToUpper(strings.TrimSpace(raw.Code)), Subject: findingText(raw.Subject, 160),
		Place: findingText(raw.Place, 200), Text: findingText(raw.Text, 800)}
	if finding.Text == "" {
		return finding, false
	}
	if !structuredField.MatchString(finding.Field) {
		finding.Field = ""
	}
	if rule == "assets" && finding.Field == topologyAssetIdentityField {
		finding.DiagramAssetName = findingText(raw.DiagramAssetName, 160)
		finding.DescriptionAssetName = findingText(raw.DescriptionAssetName, 160)
	}
	if outdatedAuditReviewClaim(rule, finding.Field, finding.Code+" "+finding.Text,
		finding.Kind == "cross_defect" || finding.Kind == "compare") {
		return reviewFinding{}, false
	}
	if rule == SystemInformationRuleID || rule == UnitInformationRuleID || rule == "classification_date" {
		if owner := identityFindingRule(finding.Field); owner != "" && owner != rule {
			return reviewFinding{}, false
		}
		text, removed, hasFailure := scopeIdentityText(rule, finding.Text)
		if removed && (text == "" || !hasFailure && (finding.Kind == "defect" || finding.Kind == "cross_defect")) {
			return reviewFinding{}, false
		}
		finding.Text = text
	}
	if rule == "classification_date" && !reportDateFindingInScope(finding.Field, index) {
		return reviewFinding{}, false
	}
	if finding.Code == "" {
		finding.Code = issueCode.FindString(finding.Text)
	}
	if finding.Code != "" && reportFindingRules[finding.Code] != rule &&
		!(finding.Code == "R05" && rule == "responsible_person") &&
		!((finding.Code == "R14" || finding.Code == "R02") && rule == SystemInformationRuleID &&
			(finding.Field == reportConclusionNameField || finding.Field == "system_name" || claimsReportConclusionName(finding.Text))) &&
		!(finding.Code == "R01" && rule == UnitInformationRuleID && identityFindingRule(finding.Field) == rule) {
		finding.Kind, finding.Code = "pending", ""
	}
	status := "manual"
	message := finding.Text
	if finding.Kind == "defect" || finding.Kind == "cross_defect" {
		status = "fail"
		if finding.Code != "" && !strings.Contains(message, finding.Code) {
			message = finding.Code + " " + message
		}
	}
	proof := verifyBaseAIItem(aiItem{RuleID: rule, Status: status, Message: message, Evidence: raw.Evidence}, index)
	finding.Evidence = proof.Evidence
	if verified, ok := scopedFilingFinding(rule, finding, index); ok {
		return verified, true
	}
	if status == "fail" && finding.Code == "R13" && finding.Field == "service_matrix_visibility" &&
		!hasServiceMatrixSelection(citedProtectionSources(proof.Evidence, raw.Evidence, index)) {
		proof.Status = "manual"
	}
	if status == "fail" && proof.Status != "fail" {
		finding.Kind = "pending"
	}
	if finding.Kind == "cross_defect" {
		if rule == "classification_date" {
			message, evidence := verifiedDateComparison(finding.Evidence, index, true)
			if message == "" {
				finding.Kind, finding.Text, finding.Evidence = "pending", dateComparisonPending, nil
			} else {
				finding.Text, finding.Evidence = message, evidence
			}
			return finding, true
		}
		if !crossFindingHasDifferentValues(rule, finding.Evidence) &&
			(rule != UnitInformationRuleID || !filingUnitAliasesConflict(finding.Evidence, index)) {
			finding.Kind = "pending"
		}
	}
	if status == "fail" && proof.Status == "fail" && proof.Message != message {
		finding.Text = proof.Message
	}
	return finding, true
}

// identityFindingRule 用途 指定明确的系统名称及单位信息发现所属的规则。
// 参数 field 为模型给出的交叉核验字段标识。
// 返回值 字段有明确归属时返回对应规则，其他字段留给原有核验流程。
func identityFindingRule(field string) string {
	switch field {
	case "system_name", "system", "object_name", reportConclusionNameField:
		return SystemInformationRuleID
	case "filing_unit_name", "unit_name", "filing_unit_credit_code", "credit_code", "district_code", "filing_affiliation",
		"unit_location", "unit_type", "filing_industry", "industry_type":
		return UnitInformationRuleID
	default:
		return ""
	}
}

// reportDateFindingInScope 用途 阻止只送审备案表时生成关于定级报告日期的事项。
// 参数 field 为结构化字段，index 为该次请求实际送出的原文来源。
// 返回值 未送报告且已确认送审的是备案表时，仅排除报告日期与双边日期字段。
func reportDateFindingInScope(field string, index map[string]preparedSource) bool {
	switch field {
	case "report_dates", crossDateFieldPrefix + "classification_date", crossDateFieldPrefix + "commission_date":
	default:
		return true
	}
	formIncluded := false
	for _, source := range index {
		switch source.Prompt.Category {
		case report:
			return true
		case form:
			formIncluded = true
		}
	}
	return !formIncluded
}

// findingText 用途 清理并限制模型发现中的单行字段。
// 参数 text、limit 为原始可见内容和最大字符数。
// 返回值 脱敏后的单行字段。
func findingText(text string, limit int) string {
	text = strings.Join(strings.Fields(maskPersonalData(text)), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit])
}

// mergeReviewFindings 用途 在有共同事项和证据时归并同一发现。
// 参数 existing、incoming 为此前及本阶段已经核验的发现。
// 返回值 保持原顺序并保留不同原件范围的独立发现。
func mergeReviewFindings(existing, incoming []reviewFinding) []reviewFinding {
	merged := slices.Clone(existing)
	for _, finding := range incoming {
		exactTopologyFinding := finding.Code == "R02" || strings.HasPrefix(finding.Field, "topology_")
		place := normalizeIssuePosition(finding.Place)
		hasLocatedDefect := place != "" && (finding.Kind == "defect" || finding.Kind == "cross_defect")
		position := slices.IndexFunc(merged, func(other reviewFinding) bool {
			return finding.Kind == other.Kind && finding.Code == other.Code && finding.Field == other.Field &&
				finding.Subject == other.Subject && place == normalizeIssuePosition(other.Place) &&
				((auditIssueTextKey(finding.Text) == auditIssueTextKey(other.Text) &&
					sameTypedIssueEvidence(finding.Evidence, other.Evidence)) ||
					(!exactTopologyFinding && hasLocatedDefect && finding.Field != "" && len(finding.Evidence) > 0 &&
						len(finding.Evidence) == len(other.Evidence) &&
						!slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
							return !slices.Contains(other.Evidence, ref)
						})))
		})
		if position < 0 {
			merged = append(merged, finding)
			continue
		}
		evidence := evaluation{Evidence: slices.Clone(merged[position].Evidence)}
		evidence.addEvidence(finding.Evidence...)
		merged[position].Evidence = evidence.Evidence
		if len([]rune(finding.Text)) < len([]rune(merged[position].Text)) {
			merged[position].Text = finding.Text
		}
	}
	return merged
}

// sameIssueEvidenceLocations 用途 判断两组证据是否引用同一批原件位置。
// 参数 first、second 为两条问题的核验依据。
// 返回值 即使引用顺序或同位置的摘录不同，实际位置相同也为真。
func sameIssueEvidenceLocations(first, second []Evidence) bool {
	type sourceLocation struct {
		material materialKey
		location string
		region   string
	}
	locations := func(refs []Evidence) map[sourceLocation]bool {
		result := make(map[sourceLocation]bool)
		for _, ref := range refs {
			result[sourceLocation{ref.materialKey(), ref.Location, ref.VisualRegionID}] = true
		}
		return result
	}
	return maps.Equal(locations(first), locations(second))
}

// crossFindingHasDifferentValues 用途 排除不同字段、同值或单件证据形成跨材料差异。
// 参数 rule、refs 为当前规则和该发现独立引用的出处。
// 返回值 两份不同原件提供同口径的不同实填值时为真。
func crossFindingHasDifferentValues(rule string, refs []Evidence) bool {
	for i, ref := range refs {
		label, value := comparableReviewField(rule, ref.Quote)
		if label == "" || value == "" {
			continue
		}
		for _, prior := range refs[:i] {
			if !separateMaterialSources(prior, ref) {
				continue
			}
			otherLabel, otherValue := comparableReviewField(rule, prior.Quote)
			if label == otherLabel && otherValue != "" && value != otherValue {
				return true
			}
		}
	}
	return false
}

// filingUnitAliasesConflict 用途 对照备案单位和同一对象报告中的定级责任单位。
// 参数 refs 为已经逐字校验的引文，index 为用于核实对象归属的原件来源。
// 返回值 双方原件属于同一对象，且各自仅有一个明确而不同的单位名称时为真。
func filingUnitAliasesConflict(refs []Evidence, index map[string]preparedSource) bool {
	formDoc, reportDoc := uniqueFilingReportPair(citedFilingDocuments(index, refs))
	if formDoc == nil || reportDoc == nil || !sameDateComparisonObject(*formDoc, *reportDoc) {
		return false
	}
	formNames, reportNames := make(map[string]bool), make(map[string]bool)
	for _, ref := range refs {
		field, name := comparableReviewField(UnitInformationRuleID, ref.Quote)
		switch {
		case field == "filing_unit" && ref.materialKey() == formDoc.materialKey():
			formNames[name] = true
		case field == "classification_responsibility_unit" && ref.materialKey() == reportDoc.materialKey():
			reportNames[name] = true
		}
	}
	return len(formNames) == 1 && len(reportNames) == 1 && !maps.Equal(formNames, reportNames)
}

// comparableReviewField 用途 将跨材料引文的实际字段和值归一到可比较口径。
// 参数 rule、quote 为正式规则及模型已核验的原文引文。
// 返回值 字段和归一值，口径不明确时为空。
func comparableReviewField(rule, quote string) (string, string) {
	label, raw, hasColon := labeledCitation(quote)
	if !filled(raw) {
		return "", ""
	}
	switch rule {
	case SystemInformationRuleID, UnitInformationRuleID:
		owner, field := identityCitationField(label)
		if owner != rule {
			return "", ""
		}
		if field == "credit" {
			return field, codeValue(raw)
		}
		return field, comparable(raw)
	case "classification_date":
		for _, field := range []string{"classification_date", "commission_date"} {
			if slices.Contains(labels[field], label) {
				return field, dateValue(raw)
			}
		}
		return "", ""
	case "protection_level":
		if label == "最终安全保护等级" || label == "最终等级" {
			return "level", levelValue(raw)
		}
		for _, field := range []string{"level", "business_level", "system_level"} {
			if slices.Contains(labels[field], label) {
				return field, levelValue(raw)
			}
		}
		return "", ""
	case "object_number":
		if slices.Contains(labels["object"], label) {
			return "object", objectNumberValue(raw)
		}
	}
	if hasColon {
		return comparable(label), comparable(raw)
	}
	return "", ""
}

// labeledCitation 用途 从有字段标题的原文引文中分出标题和实填文本。
// 参数 quote 为本次模型返回的连续原文。
// 返回值 字段标题、实填内容及是否有明确冒号分隔。
func labeledCitation(quote string) (string, string, bool) {
	quote = headingPrefix.ReplaceAllString(strings.TrimSpace(quote), "")
	label, raw, hasColon := strings.Cut(strings.ReplaceAll(quote, "：", ":"), ":")
	if !hasColon {
		if boundary := strings.IndexFunc(quote, unicode.IsSpace); boundary >= 0 {
			label, raw = quote[:boundary], quote[boundary:]
		}
	}
	return strings.TrimSpace(label), strings.TrimSpace(raw), hasColon
}

// identityCitationField 用途 由原件的明确字段标题识别系统或单位取证归属。
// 参数 label 为保留角色称谓的字段标题。
// 返回值 本字段所属规则及可比较的口径，单位角色单独保留。
func identityCitationField(label string) (string, string) {
	switch {
	case slices.Contains(labels["system"], label):
		return SystemInformationRuleID, "system"
	case slices.Contains(labels["credit"], label):
		return UnitInformationRuleID, "credit"
	case label == "备案单位" || label == "备案单位名称":
		return UnitInformationRuleID, "filing_unit"
	case label == "定级责任单位" || label == "定级责任单位名称":
		return UnitInformationRuleID, "classification_responsibility_unit"
	case slices.Contains(labels["unit"], label) || slices.Contains(labels["district_code"], label) ||
		slices.Contains(labels["relation"], label) || slices.Contains([]string{
		"单位属地", "单位所在地", "单位类型", "行业类别",
	}, label):
		return UnitInformationRuleID, comparable(label)
	default:
		return "", ""
	}
}
