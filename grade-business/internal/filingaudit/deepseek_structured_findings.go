package filingaudit

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const structuredFindingsPrompt = `
逐条输出发现时，在所属审核项内附加 findings。每条包含 kind（defect、cross_defect、pending、compare 或 checked）、
type（mismatch、level_mismatch、typo、missing 或 inconsistent）、checkKey（稳定检查点）、field（稳定英文标识）、
code（适用的 R01 到 R14）、subject（实际定级对象）、expected/actual（不一致时的双方值）、wrong/correct（错别词）、
location（表栏或段落）、place（原件位置）、text（一句话问题）和本条自己的 evidence。关联同一问题时沿用原 field 和出处，多个对象或位置分开记录。明确缺陷需有本条引文，
跨材料结论引用同对象和同口径的双方原文。最终安全保护等级比对使用 form_report_final_level，与分项分别列出。
引用跨材料差异时保留实际字段和值，表格中有空白间隔时引用原有间隔，不添加原件里没有的冒号。
系统名称使用 system_name，归 system_information。单位名称用 filing_unit_name，统一社会信用代码用 filing_unit_credit_code，表一 05 行政区划代码用 district_code，表一 11 隶属关系用 filing_affiliation，均归 unit_information。表三两个日期是否同日使用 filing_form_dates，归 classification_date。
表二 02 定级对象编号使用 object_number，place 指向实际数字格。表一 14 本次备案数量使用 current_count，表一 15 累计数量使用 total_count，两栏合计关系使用 object_count_relation，均归 object_number。表六标题编号使用 filing_data_caption，归 carried_data。
表一 06、08、10 与 R05 直接负责主管人员姓名比对使用 responsibility_contact_name，归 responsible_person。
表二 05 地理服务范围及服务对象的填写状态分别使用 filing_service_scope、filing_service_audience；表二 07 网络互联实填使用 filing_interconnection，三项归 business_description。跨省、跨地市数量另用 filing_form_branch_cross_province_quantity、filing_form_branch_cross_city_quantity。保留可定位候选，原格或勾选无法确认时列待核。表二 05 与报告 R03、R10 的同对象服务对象或覆盖范围对照使用 business_service_scope_comparison。只有双方原文同一口径且明确互相排斥才提交 cross_defect，各方互补或分别描述子范围时保持通过或待核。
表六 04、05 的实填分别使用 filing_data_department、filing_data_officer。第 10 项本单位内部的数据来源及流出使用 filing_internal_data_flow，第 11 项与其他数据处理者的交互使用 filing_external_data_interaction，均归 carried_data。
表二 03、表四及 R02-08 的云计算和大数据采用情况分别用 ` + cloudAdoptionField + `、` + bigDataAdoptionField + `，只归 assets。filing_certificate 复用实际采用情况确定证明适用性。证明已提供用 cloud_certificate_presence 或 bigdata_certificate_presence；内容与平台核验用 cloud_certificate_content 或 bigdata_certificate_content。附图位置只支持已提供。
表六 12 与报告 R04 的数据存储对照用 ` + dataStorageField + `；报告 R03-06 数据调用和 R04 流转的一致性用 ` + dataCallFlowField + `，均只归 carried_data。business_description 仍核对 R03-06 的调用关系有无说明及该字段实际填报。共用原文可供各自取证，已核对的同一事实只发布一次。
R09 引用报告实填数据分类及业务等级。报告表一同一格底纹与正文论证矛盾时，用 report_business_matrix_selection，
列出该格实际等级和正文等级，引用确切交叉格及正文依据。其他坐标、固定文字及独立矛盾单列。
R04 排除存储的声明与同一数据实际存储相矛盾时，用 report_data_storage_scope，一条问题引用两处独立原文。
从同一声明导出的其他独立矛盾按不同实证分别记录。R13 引用表二实际选择，表题只用于定位。
R14 引用明确填写的最终等级及分项。
R14 结论表对象名称使用 report_conclusion_object_name，归 system_information，place 和引文定位到名称表头正下方的实填值。与表二 01 比对时引用双方的实填名称。
R02 图文资产名称使用 topology_asset_identity，数量使用 topology_asset_count，位置使用 topology_asset_location。图文的网络结构、互联和边界分别使用 topology_network_structure、topology_network_interconnection、topology_network_boundary。图文发现 subject 写双方对应的实际设备或网络区域，各自引用同一报告的图与正文。R02 正文的物理环境、网络结构、边界、安全措施、设备部署分别使用 report_physical_environment、report_network_structure、report_network_boundary、report_security_measures、report_equipment_deployment，只依据可读且可定位的报告原文。名称不一致时，在 subject 写图文都明确标注的同一资产标识，diagramAssetName 和 descriptionAssetName 分别填写两个出处的实际名称，两侧引文同时包含各自的实际名称与共同标识。缺少共同标识时记录待核。名称一致时 subject 使用实际名称。
`

type aiFinding struct {
	FindingID            string `json:"findingId,omitempty"`
	FindingType          string `json:"type,omitempty"`
	CheckKey             string `json:"checkKey,omitempty"`
	Expected             string `json:"expected,omitempty"`
	Actual               string `json:"actual,omitempty"`
	Wrong                string `json:"wrong,omitempty"`
	Correct              string `json:"correct,omitempty"`
	Location             string `json:"location,omitempty"`
	terminal             bool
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
	CheckKey             string     `json:"checkKey,omitempty"`
	FindingType          string     `json:"findingType,omitempty"`
	Expected             string     `json:"expected,omitempty"`
	Actual               string     `json:"actual,omitempty"`
	Wrong                string     `json:"wrong,omitempty"`
	Correct              string     `json:"correct,omitempty"`
	Location             string     `json:"location,omitempty"`
	AuditScope           string     `json:"auditScope,omitempty"`
	TerminalIdentity     string     `json:"terminalIdentity,omitempty"`
	Kind                 string     `json:"kind"`
	Field                string     `json:"field,omitempty"`
	Code                 string     `json:"code,omitempty"`
	Subject              string     `json:"subject,omitempty"`
	Place                string     `json:"place,omitempty"`
	Text                 string     `json:"text"`
	Source               string     `json:"source,omitempty"`
	ForRule              string     `json:"forRule,omitempty"`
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

// validCheckKeyPattern 是检查点标识的固定格式，避免每个模型条目重复编译正则。
var validCheckKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.:-]{0,80}$`)

// validCheckKey 用途 校验检查点标识只含小写字段式字符，便于稳定归并。
// 参数 key 为模型返回的检查点标识。
// 返回值 格式合法时为真。
func validCheckKey(key string) bool {
	return validCheckKeyPattern.MatchString(key)
}

// normalizeStructuredFinding 用途 校验结构化发现的类型和必填值，并生成确定性文字。
// 参数 raw 为模型返回的单条发现。
// 返回值 用于展示的固定文字及格式错误。
func normalizeStructuredFinding(raw *aiFinding) (string, error) {
	raw.FindingType = strings.ToLower(strings.TrimSpace(raw.FindingType))
	raw.CheckKey = strings.TrimSpace(raw.CheckKey)
	raw.Expected = findingText(raw.Expected, 300)
	raw.Actual = findingText(raw.Actual, 300)
	raw.Wrong = findingText(raw.Wrong, 300)
	raw.Correct = findingText(raw.Correct, 300)
	raw.Location = findingText(raw.Location, 200)
	if raw.CheckKey != "" && !validCheckKey(raw.CheckKey) {
		return "", errors.New("检查点标识格式不正确")
	}
	if raw.FindingType == "" {
		return "", nil
	}
	subject := raw.Subject
	if subject == "" {
		subject = raw.Field
	}
	switch raw.FindingType {
	case "mismatch", "level_mismatch", "inconsistent":
		if raw.Expected == "" || raw.Actual == "" || subject == "" {
			return "", errors.New("不一致发现缺少对象、期望值或实际值")
		}
	case "typo":
		if raw.Wrong == "" || raw.Correct == "" || raw.Location == "" {
			return "", errors.New("错别词发现缺少错误词、正确词或位置")
		}
	case "missing":
		if raw.Field == "" || subject == "" {
			return "", errors.New("缺失发现缺少字段或对象")
		}
	default:
		return "", errors.New("未知的结构化发现类型")
	}
	if raw.Text != "" {
		return raw.Text, nil
	}
	switch raw.FindingType {
	case "mismatch":
		return subject + "不一致：应为“" + raw.Expected + "”，实为“" + raw.Actual + "”", nil
	case "level_mismatch":
		return subject + "不一致：应为“" + raw.Expected + "”，实为“" + raw.Actual + "”", nil
	case "inconsistent":
		return subject + "前后不一致：“" + raw.Expected + "”与“" + raw.Actual + "”", nil
	case "typo":
		return "错别词：“" + raw.Wrong + "”应为“" + raw.Correct + "”", nil
	case "missing":
		return "缺少" + subject + (func() string {
			if raw.Location == "" {
				return ""
			}
			return "（" + raw.Location + "）"
		})(), nil
	}
	return "", errors.New("无法生成结构化发现文字")
}

// verifiedFinding 用途 按所属规则和实际提供的独立引文核验一条模型发现。
// 参数 rule、raw、index 为正式规则、模型发现和本轮可用来源。
// 返回值 脱敏且经现有证据门禁校验的发现，以及是否应保留。
func verifiedFinding(rule string, raw aiFinding, index map[string]preparedSource) (verified reviewFinding, ok bool) {
	if raw.terminal {
		defer func() {
			if ok {
				verified.TerminalIdentity = terminalFindingIdentity(rule, raw.FindingID, verified)
			}
		}()
	}
	if !slices.Contains([]string{"defect", "cross_defect", "pending", "compare", "checked", "advisory"}, raw.Kind) {
		return reviewFinding{}, false
	}
	structuredText, structuredErr := normalizeStructuredFinding(&raw)
	if structuredErr != nil {
		return reviewFinding{}, false
	}
	if raw.Location != "" && raw.Place == "" {
		raw.Place = raw.Location
	}
	finding := reviewFinding{CheckKey: raw.CheckKey, FindingType: raw.FindingType,
		Expected: raw.Expected, Actual: raw.Actual, Wrong: raw.Wrong, Correct: raw.Correct,
		Location: raw.Location, Kind: raw.Kind, Field: strings.ToLower(strings.TrimSpace(raw.Field)),
		Code: strings.ToUpper(strings.TrimSpace(raw.Code)), Subject: findingText(raw.Subject, 160),
		Place: findingText(raw.Place, 200), Text: findingText(raw.Text, 800)}
	if finding.Text == "" {
		finding.Text = findingText(structuredText, 800)
	}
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
	if finding.Kind == "defect" && IsAdvisoryText(finding.Text) {
		// 实际空栏（未填/未勾选）属于硬性缺失，不能因为措辞含“建议”而降级。
		if !hasBlankEvidence(raw.Evidence) {
			finding.Kind = "pending"
		}
	}
	if finding.Code == "" {
		finding.Code = issueCode.FindString(finding.Text)
	}
	if finding.Code != "" && reportFindingRules[finding.Code] != rule &&
		!(finding.Code == "R03" && rule == carriedDataRuleID && finding.Field == dataCallFlowField) &&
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
	citations, crossObject := filterReviewObjectCitations(finding.Subject, raw.Evidence, index)
	proof := verifyBaseAIItem(aiItem{RuleID: rule, Status: status, Message: message, Evidence: citations}, index)
	finding.Evidence = proof.Evidence
	if crossObject {
		// 任意越对象引用即判违约：丢弃证据并整体降为业务待核。
		finding.Kind = "pending"
		finding.Text = objectReviewMessage(finding.Text, crossObjectReviewNote)
		return finding, true
	}
	if filtered, dropped := scopeEvidenceByObject(finding.Subject, finding.Evidence, index); dropped {
		// 任意越对象引用即判违约：丢弃证据并降为业务待核。
		finding.Evidence = filtered
		finding.Kind = "pending"
		finding.Text = objectReviewMessage(finding.Text, crossObjectReviewNote)
		return finding, true
	}
	if kind := checkpointEvidenceKinds[finding.CheckKey]; kind != "" && kind != "causal" &&
		(finding.Kind == "cross_defect" || finding.Kind == "compare") &&
		(finding.Expected != "" || finding.Actual != "") &&
		!typedComparisonEvidence(kind, finding.Expected, finding.Actual, finding.Evidence) {
		finding.Kind, finding.Text = "pending", "请核对双方原件中可定位的实填值。"
		return finding, true
	}
	if rule == carriedDataRuleID && isCarriedDataPairField(finding.Field) {
		return verifyCarriedDataPairFinding(finding, index), true
	}
	if rule == "business_description" && isFilingServiceQuantityField(finding.Field) {
		// 已定位的实格由本地回执关闭，模型补查仍保留可定位的候选。
		finding.Kind = "pending"
		return finding, true
	}
	if _, applies := topologyScopeEvidence(finding); rule == "assets" && applies {
		finding.Evidence = topologyReportReferences(finding.Evidence, raw.Evidence, index)
	}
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
		if rule == "business_description" && finding.Field == businessServiceScopeField {
			return verifyBusinessServiceScope(finding, index), true
		}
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
// 返回值 保持原顺序及不同核验点或原件坐标的独立发现，重复待核合并原文引文。
func mergeReviewFindings(existing, incoming []reviewFinding) []reviewFinding {
	merged := slices.Clone(existing)
	for _, finding := range incoming {
		exactTopologyFinding := finding.Code == "R02" || strings.HasPrefix(finding.Field, "topology_")
		place := normalizeIssuePosition(finding.Place)
		hasLocatedDefect := place != "" && (finding.Kind == "defect" || finding.Kind == "cross_defect")
		position := slices.IndexFunc(merged, func(other reviewFinding) bool {
			if finding.TerminalIdentity != "" || other.TerminalIdentity != "" {
				return finding.TerminalIdentity == other.TerminalIdentity
			}
			sameItem := finding.AuditScope == other.AuditScope && finding.ForRule == other.ForRule &&
				finding.Kind == other.Kind && finding.Code == other.Code && finding.Field == other.Field &&
				finding.Subject == other.Subject && place == normalizeIssuePosition(other.Place) &&
				compatibleIssueLabel(finding.CheckKey, other.CheckKey)
			if !sameItem {
				return false
			}
			sameText := auditIssueTextKey(finding.Text) == auditIssueTextKey(other.Text)
			if finding.Kind == "pending" || finding.Kind == "compare" {
				return sameText && (!sameTypedIssueEvidence(finding.Evidence, other.Evidence, false) ||
					sameTypedIssueEvidence(finding.Evidence, other.Evidence, true))
			}
			if sameText && sameTypedIssueEvidence(finding.Evidence, other.Evidence, true) {
				return true
			}
			return !exactTopologyFinding && hasLocatedDefect && finding.Field != "" &&
				len(finding.Evidence) > 0 && len(finding.Evidence) == len(other.Evidence) &&
				!slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
					return !slices.Contains(other.Evidence, ref)
				})
		})
		if position < 0 {
			merged = append(merged, finding)
			continue
		}
		evidence := evaluation{Evidence: slices.Clone(merged[position].Evidence)}
		evidence.addEvidence(finding.Evidence...)
		merged[position].Evidence = evidence.Evidence
		if merged[position].CheckKey == "" {
			merged[position].CheckKey = finding.CheckKey
		}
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
			return field, filingCreditCodeValue(raw)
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
