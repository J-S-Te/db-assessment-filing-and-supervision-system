package filingaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var semanticMonthOnlyDate = regexp.MustCompile(`(?:19|20)\d{2}\s*[年./-]\s*\d{1,2}\s*月?`)

func semanticDateCheckpoint(checkpoint string) bool {
	return checkpoint == "report_classification_date" || checkpoint == "report_commission_date"
}

// semanticFact 仅传递模型读出的原件事实，最终判定由本机生成。
type semanticFact struct {
	Value        string `json:"extracted_value"`
	RoleVerified *bool  `json:"role_verified"`
	Quote        string `json:"exact_quote"`
	SourceID     string `json:"block_id"`
}

type semanticReply struct {
	Facts         map[string][]json.RawMessage `json:"facts"`
	Checks        map[string]semanticModelItem `json:"checks"`
	PassedCodes   []string                     `json:"passed_codes"`
	SubsystemRows [][]string                   `json:"subsystem_rows"`
}

// readSemanticReply 用途 独立解码各协议中的每个检查点，区分 JSON 语法错误和回执缺失。
// 参数 raw、compact 为模型正文和当前协议模式。
// 返回值 可独立核验的原子回执及正文是否为可读取的 JSON。
func readSemanticReply(raw []byte, compact bool) (semanticReply, bool) {
	var reply semanticReply
	if compact {
		raw = compactReplyJSON(raw)
	}
	var fields struct {
		Facts         json.RawMessage `json:"facts"`
		Checks        json.RawMessage `json:"checks"`
		PassedCodes   json.RawMessage `json:"passed_codes"`
		SubsystemRows json.RawMessage `json:"subsystem_rows"`
	}
	err := json.Unmarshal(raw, &fields)
	if _, malformed := err.(*json.SyntaxError); malformed && compact {
		err = json.Unmarshal(repairCompactStrings(raw), &fields)
	}
	if _, malformed := err.(*json.SyntaxError); malformed {
		return reply, false
	}
	// 合法 JSON 的外层类型不合时，fields 为空，各检查点按缺少回执处理。
	reply.Facts = semanticReplyItems[[]json.RawMessage](fields.Facts)
	reply.Checks = semanticReplyItems[semanticModelItem](fields.Checks)
	var codes []json.RawMessage
	if json.Unmarshal(fields.PassedCodes, &codes) == nil && codes != nil {
		reply.PassedCodes = make([]string, 0, len(codes))
		for _, part := range codes {
			var code string
			if json.Unmarshal(part, &code) == nil && code != "" {
				reply.PassedCodes = append(reply.PassedCodes, code)
			}
		}
	}
	var rows []json.RawMessage
	if json.Unmarshal(fields.SubsystemRows, &rows) == nil && rows != nil {
		reply.SubsystemRows = make([][]string, 0, len(rows))
		for _, part := range rows {
			var pair []string
			if json.Unmarshal(part, &pair) == nil && len(pair) == 2 {
				reply.SubsystemRows = append(reply.SubsystemRows, pair)
			}
		}
	}
	return reply, true
}

// readSemanticBundleReply 用途 验收语义回包并恢复已完整返回检查点的根对象封口。
// 参数 raw、job 为供应商正文和当前已登记语义包。
// 返回值 已解码回执及格式是否可核验，检查点内部截断时返回假。
func readSemanticBundleReply(raw []byte, job semanticJob) (semanticReply, bool) {
	reply, valid := readSemanticReply(raw, job.compact)
	if valid || !job.compact {
		return reply, valid
	}
	raw = compactReplyJSON(raw)
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' && raw[len(raw)-1] != ']' {
		return semanticReply{}, false
	}
	reply, valid = readSemanticReply(append(bytes.Clone(raw), '}'), true)
	if !valid {
		return semanticReply{}, false
	}
	if job.bundle == bundleC && reply.SubsystemRows != nil {
		return reply, true
	}
	for _, spec := range job.checks {
		id := spec.CheckpointID
		if reply.Checks[id].Status != "" || len(reply.Facts[id]) != 0 || slices.Contains(reply.PassedCodes, id) {
			return reply, true
		}
	}
	return semanticReply{}, false
}

// semanticReplyItems 用途 逐项解码同类检查点，格式无效时保留该项的零值作为待核记录。
// 参数 raw 为模型回包中单个检查点映射。
// 返回值 已解码的原子映射。外层类型不合时返回 nil。
func semanticReplyItems[T any](raw json.RawMessage) map[string]T {
	var input map[string]json.RawMessage
	if json.Unmarshal(raw, &input) != nil || input == nil {
		return nil
	}
	decoded := make(map[string]T, len(input))
	for id, part := range input {
		var item T
		if json.Unmarshal(part, &item) != nil {
			var zero T
			item = zero
		}
		decoded[id] = item
	}
	return decoded
}

type semanticQuote struct {
	BlockID    string `json:"block_id"`
	ExactQuote string `json:"exact_quote"`
	SourceID   string `json:"sourceId"`
	Quote      string `json:"quote"`
}

// citation 用途 接受严格协议和旧回包中的等价引文字段。
// 参数 无，接收者为一条模型引文。
// 返回值 供统一原文验证的引文；两套字段冲突时返回空引用。
func (ref semanticQuote) citation() aiCitation {
	if ref.BlockID != "" && ref.SourceID != "" && ref.BlockID != ref.SourceID ||
		ref.ExactQuote != "" && ref.Quote != "" && ref.ExactQuote != ref.Quote {
		return aiCitation{}
	}
	id, text := ref.BlockID, ref.ExactQuote
	if id == "" {
		id = ref.SourceID
	}
	if text == "" {
		text = ref.Quote
	}
	return aiCitation{SourceID: id, Quote: text}
}

type semanticModelFinding struct {
	aiFinding
	Evidence    []semanticQuote `json:"evidence"`
	Description json.RawMessage `json:"description"`
}

type semanticModelItem struct {
	aiItem
	Evidence []semanticQuote        `json:"evidence"`
	Findings []semanticModelFinding `json:"findings"`
}

// UnmarshalJSON 用途 逐条解码检查点的证据和发现，隔离坏条目。
// 参数 raw 为本检查点回包。
// 返回值 检查点外层格式错误，内部坏条目保留零值以阻止错误确认。
func (item *semanticModelItem) UnmarshalJSON(raw []byte) error {
	fields := struct {
		*aiItem
		Status   json.RawMessage `json:"status"`
		Evidence json.RawMessage `json:"evidence"`
		Findings json.RawMessage `json:"findings"`
		Causal   json.RawMessage `json:"causal"`
	}{aiItem: &item.aiItem}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	var status string
	_ = json.Unmarshal(fields.Status, &status)
	item.Status = status
	var causal *causalEvidenceSlots
	if json.Unmarshal(fields.Causal, &causal) == nil {
		item.Causal = causal
	}
	item.Evidence = semanticReplyList[semanticQuote](fields.Evidence)
	item.Findings = semanticReplyList[semanticModelFinding](fields.Findings)
	return nil
}

// UnmarshalJSON 用途 兼容两种发现类型字段并逐条解码引文。
// 参数 raw 为模型返回的一条发现。
// 返回值 发现外层格式错误，两种类型字段冲突时保留为待核候选。
func (finding *semanticModelFinding) UnmarshalJSON(raw []byte) error {
	fields := struct {
		*aiFinding
		Evidence    json.RawMessage `json:"evidence"`
		Description json.RawMessage `json:"description"`
		FindingType string          `json:"findingType"`
	}{aiFinding: &finding.aiFinding}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if fields.FindingType != "" {
		if finding.FindingType != "" && finding.FindingType != fields.FindingType {
			finding.FindingType = "unknown"
		} else {
			finding.FindingType = fields.FindingType
		}
	}
	finding.Description = fields.Description
	finding.Evidence = semanticReplyList[semanticQuote](fields.Evidence)
	return nil
}

// semanticReplyList 用途 在同一检查点内保留独立且可解码的子项。
// 参数 raw 为检查点的一组引文或发现。
// 返回值 按原顺序保留子项，坏条目返回零值，缺字段返回空。
func semanticReplyList[T any](raw json.RawMessage) []T {
	if len(raw) == 0 {
		return nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return make([]T, 1)
	}
	decoded := make([]T, len(entries))
	for i, entry := range entries {
		var item T
		if json.Unmarshal(entry, &item) == nil {
			decoded[i] = item
		}
	}
	return decoded
}

// legacyItem 用途 把新协议的原文引文交给现有结构化发现校验。
// 参数 无，接收者为模型返回的语义审核项。
// 返回值 同一审核项的内部表现，出处仍由本机核验。
func (item semanticModelItem) legacyItem() aiItem {
	result := item.aiItem
	for _, ref := range item.Evidence {
		result.Evidence = append(result.Evidence, ref.citation())
	}
	for _, candidate := range item.Findings {
		finding := candidate.aiFinding
		var description string
		if json.Unmarshal(candidate.Description, &description) == nil && description != "" {
			finding.Text = description
		}
		for _, ref := range candidate.Evidence {
			finding.Evidence = append(finding.Evidence, ref.citation())
		}
		result.Findings = append(result.Findings, finding)
	}
	return result
}

type semanticReceipt struct {
	spec   checkpointRegistration
	result Result
	absent bool
}

// semanticFindSource 用途 从服务端索引核验引文归属、文种和连续原文。
// 参数 owner、rule 为本轮对象及审核规则，citation、index 为声明的引文及实际发出的来源。
// 返回值 实际出处以及能否在本次检查中使用。
func semanticFindSource(owner, rule string, citation aiCitation, index map[string]preparedSource) (preparedSource, bool) {
	src, found := index[citation.SourceID]
	meta := src.Prompt.Metadata
	if !found || meta == nil || meta.DocType != src.Prompt.Category ||
		(meta.ObjectID != owner && !(isGlobalObjectID(meta.ObjectID) && rule == UnitInformationRuleID &&
			globalPublicEvidence(Evidence{Quote: citation.Quote}))) {
		return preparedSource{}, false
	}
	// 来源文本就是本轮已脱敏且冻结的原文块。新协议不接受去标点或近似匹配。
	exact := strings.TrimSpace(citation.Quote) != "" && strings.Contains(src.Prompt.Text, citation.Quote)
	return src, exact && modelCitationInRule(rule, citation, src)
}

// readSemanticFact 用途 只接受对象、角色、字段和原句均能回查的客观字段。
// 参数 raw 为单条模型事实，spec、job、index 为服务端预期的检查、语义包和来源。
// 返回值 保有原件坐标的值及核验标记。
func readSemanticFact(raw json.RawMessage, spec checkpointRegistration, job semanticJob,
	index map[string]preparedSource,
) (value, bool) {
	var fact semanticFact
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&fact) != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 4 ||
		fact.RoleVerified == nil || !*fact.RoleVerified || !filled(fact.Value) || fact.Quote == "" {
		return value{}, false
	}
	citation := aiCitation{SourceID: fact.SourceID, Quote: fact.Quote}
	src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
	if !ok || !semanticFactSection(spec, src, job.sources, job.compact) ||
		job.compact && !semanticEvidenceSupports(spec, src, quote) {
		return value{}, false
	}
	fact.Value = fieldText(fact.Value)
	if kind := checkpointEvidenceKinds[spec.CheckpointID]; job.compact && kind != "" {
		if normalized := typedEvidenceValue(kind, fact.Value); normalized == "" ||
			typedEvidenceValue(kind, quote) != normalized {
			return value{}, false
		}
	}
	if !strings.Contains(comparable(quote), comparable(fact.Value)) {
		return value{}, false
	}
	ref := src.Ref
	ref.Quote = evidenceQuote(quote)
	// 月精度日期是有效的“填写不完整”事实，先保留给跨表裁决器输出明确说明，
	// 不能因 typedEvidenceValue 无法归一成完整日期而退化为“未返回字段对应关系”。
	if semanticDateCheckpoint(spec.CheckpointID) && dateValue(fact.Value) == "" &&
		semanticMonthOnlyDate.MatchString(fact.Value) {
		return value{fact.Value, ref}, true
	}
	if !semanticFactRole(spec.CheckpointID, fact.Value, ref, src, job.compact) {
		return value{}, false
	}
	return value{fact.Value, ref}, true
}

// semanticFactSection 用途 锁定客观值的模板章节和材料方向。
// 参数 spec、src、sources 为字段、出处及本包原件，compact 表示允许已声明的跨节来源。
// 返回值 当前原件章节能提供该字段时为真。
func semanticFactSection(spec checkpointRegistration, src preparedSource, sources []preparedSource, compact bool) bool {
	meta := src.Prompt.Metadata
	if spec.CheckpointID == "filing_cover_seal" {
		return meta.DocType == form && meta.SectionCode == "COVER"
	}
	if spec.CheckpointID == "cloud_certificate_content" || spec.CheckpointID == "bigdata_certificate_content" {
		return meta.DocType == form && (meta.SectionCode == "F04" || meta.SectionCode == "F05") ||
			meta.DocType == report && meta.SectionCode == "R02"
	}
	if compact && spec.CheckpointID == "report_data_responsibility" {
		return semanticCrossSectionSource(spec, src)
	}
	return meta.SectionCode != "COVER" && !isTopologyOCRHint(src.Ref) &&
		(semanticTargetSource(spec, src, sources) || compact && semanticCrossSectionSource(spec, src))
}

// semanticFactRole 用途 验证角色关联及客观字段的实际填写口径。
// 参数 field、raw、ref、src 为字段、提取值、证据及其材料，useSignature 表示可采用报告落款。
// 返回值 该值可使用时为真，建议等级、错误角色、模板例句和未批准的视觉不成立。
func semanticFactRole(field, raw string, ref Evidence, src preparedSource, useSignature bool) bool {
	if src.proof == nil {
		return false
	}
	doc := src.proof.doc
	normalize := comparable
	var candidates []value
	switch field {
	case "report_direct_supervisor":
		candidates, normalize = reportSupervisorNames(doc), responsibilityNameKey
		if src.Prompt.Metadata.SectionCode == "R05" && hasPhysicalReviewLocation(ref) &&
			reportSupervisorQuoteMatches(raw, ref.Quote, src.Prompt.Text) {
			return true
		}
	case "report_classification_date", "report_commission_date":
		candidates, normalize = crossMaterialDateFields(doc)[strings.TrimPrefix(field, "report_")], crossComparableDate
		if field == "report_classification_date" && useSignature && len(candidates) == 0 {
			candidates = semanticReportSignatureDates(doc)
		}
	case "report_actual_final_grade", "business_report_grade", "service_report_grade":
		key := map[string]string{"report_actual_final_grade": "level", "business_report_grade": "business_level", "service_report_grade": "system_level"}[field]
		candidates, normalize = readReportProtection(doc).grades[key], levelValue
	case "report_unit_name":
		candidates, normalize = unitComparisonReadings(doc), unitComparisonNameKey
	case "report_system_name", "report_object_number":
		key := "system"
		normalize = dateObjectName
		if field == "report_object_number" {
			key, normalize = "object", objectNumberValue
		}
		candidates = reportedLevelFields(doc)[key]
	case "report_data_responsibility":
		return reportDataRoleQuoted(raw, ref.Quote)
	case "report_data_storage_location":
		if src.Prompt.Metadata.SectionCode == "R02" {
			return containsOne(raw, []string{"平台", "云", "机房", "中心", "园区", "机柜", "服务器区"})
		}
		return reportStoragePlace.MatchString(raw) &&
			(reportStorageClause(src.Prompt.Text) != "" || src.Prompt.Metadata.SubsectionCode == "R04-03")
	case "report_business_data_volume":
		return src.Prompt.Metadata.SectionCode == "R06" ||
			reportDataVolumeClause(ref.Quote) != "" && semanticScaleQuantity.MatchString(raw)
	case "filing_cover_seal", "report_seal", topologyAssetCountField, "cloud_certificate_content", "bigdata_certificate_content":
		return ref.Kind == "image" && src.VisualStatus == topologyObserved && src.Prompt.RuleID != ""
	default:
		// 其余事实是带原文的提取回执，不生成一致、缺失或冲突判定。
		return ref.Kind != "image_location" && filled(fieldText(ref.Quote))
	}
	normalized := normalize(raw)
	return normalized != "" && slices.ContainsFunc(candidates, func(candidate value) bool {
		return candidate.source.materialKey() == ref.materialKey() &&
			(candidate.source.Location == ref.Location || strings.Contains(comparable(ref.Quote), comparable(candidate.text))) &&
			normalize(candidate.text) == normalized
	})
}

// reportDataRoleQuoted 用途 确认被提取主体和数据责任出现在同一真实分句。
// 参数 name、quote 为实填部门和经回查的模型引文。
// 返回值 主体具备明确数据职责时为真。
func reportDataRoleQuoted(name, quote string) bool {
	name = comparable(name)
	if name == "" {
		return false
	}
	for _, clause := range strings.FieldsFunc(quote, func(r rune) bool {
		return strings.ContainsRune("，,；;。\n", r)
	}) {
		if strings.Contains(comparable(clause), name) &&
			containsOne(clause, []string{"数据安全", "数据管理", "数据保护", "数据处理"}) &&
			containsOne(clause, []string{"负责", "职责", "承担", "责任部门", "主管"}) {
			return true
		}
	}
	return false
}

// semanticFactReceipt 用途 对模型事实逐条取证，证据不足时保留待核且不构造单边冲突。
// 参数 spec、raw、job、index 为检查点、回包、该包所属对象和本轮出处。
// 返回值 Go 产生的单点核验结果和经校验的原件字面值。
func semanticFactReceipt(spec checkpointRegistration, raw []json.RawMessage, job semanticJob,
	index map[string]preparedSource,
) (semanticReceipt, []value) {
	result := Result{RuleID: spec.RuleID, Status: "manual", CheckKeys: []string{spec.CheckpointID},
		Message: "请核对原件中本项的实填内容；目前无法确认引用位置或字段对应关系。"}
	if job.compact {
		result.Message = compactReviewMessage(spec.CheckpointID, result.Message)
	}
	if len(raw) == 0 {
		return semanticReceipt{spec, result, true}, nil
	}
	var facts []value
	for _, part := range raw {
		fact, valid := readSemanticFact(part, spec, job, index)
		if !valid {
			continue
		}
		facts = append(facts, fact)
		result.Evidence = append(result.Evidence, fact.source)
	}
	if len(facts) == 0 {
		if ref := fallbackFieldEvidence(spec.CheckpointID, job.docs); ref.AttachmentID != "" {
			result.Evidence = []Evidence{ref}
			result.Message = "已定位原件候选位置，但模型未返回可核验的字段对应关系，请核对：" + ref.Location
		}
		return semanticReceipt{spec, result, false}, nil
	}
	for _, fact := range facts {
		if semanticDateCheckpoint(spec.CheckpointID) && dateValue(fact.text) == "" &&
			semanticMonthOnlyDate.MatchString(fact.text) {
			result.Status = "manual"
			result.Message = "日期填写不完整（仅填至年月，缺少具体日）：" + strings.TrimSpace(fact.text)
			result.Evidence = []Evidence{fact.source}
			return semanticReceipt{spec, result, false}, facts
		}
	}
	if refs := conflictingSemanticFacts(spec.CheckpointID, facts); len(refs) != 0 {
		result.Message = contradictoryEvidenceMessage
		result.findings = []reviewFinding{{
			Kind: "pending", FindingType: contradictoryEvidenceFinding,
			Field: spec.CheckpointID, CheckKey: spec.CheckpointID,
			Text: result.Message, Evidence: refs,
		}}
		return semanticReceipt{spec, result, false}, facts
	}
	result.Status, result.Message = "pass", "已从本对象的实际原文核对字段"
	if spec.CheckpointID == reportSubsystemRowField {
		result = semanticSubsystemReceipt(spec, result, facts, index)
	} else if len(job.docs) == 2 {
		result = compareSemanticFact(spec, result, facts, job.docs[0], job.docs[1])
	}
	return semanticReceipt{spec, result, false}, facts
}

// semanticSubsystemReceipt 用途 按物理行核对名称和功能，逐条保留可发布的 R03 回执。
// 参数 spec、result、facts、index 为检查声明、当前结果、实际值与本轮来源。
// 返回值 仅将同时核验实填名称和功能描述的行记录为已覆盖。
func semanticSubsystemReceipt(spec checkpointRegistration, result Result, facts []value,
	index map[string]preparedSource,
) Result {
	result.findings = nil
	rows := make(map[[2]int][]Evidence)
	for _, fact := range facts {
		for _, src := range index {
			cell := src.Prompt.Structure
			if src.Ref.materialKey() == fact.source.materialKey() && src.Ref.Location == fact.source.Location && cell != nil {
				key := [2]int{cell.Table, cell.Row}
				rows[key] = append(rows[key], fact.source)
				break
			}
		}
	}
	doc, found := subsystemSourceDocument(index, result.Evidence)
	if !found {
		result.Status, result.Message = "manual", "R03 子系统表尚无可核验的逐行回执"
		return result
	}
	_, expected := subsystemTableRows(doc.Lines)
	for _, row := range expected {
		finding := reviewFinding{Kind: "checked", Field: spec.CheckpointID,
			Text: "已核对本行实填子系统名称和功能描述", Evidence: rows[[2]int{row.table, row.number}]}
		if proof, ok := verifiedSubsystemRow(finding, index); ok {
			result.findings = append(result.findings, proof)
		}
	}
	if len(result.findings) != len(expected) || len(expected) == 0 {
		result.Status = "manual"
		result.Message = fmt.Sprintf("R03 子系统表有 %d 条实填记录，已双栏核验 %d 条", len(expected), len(result.findings))
	}
	return result
}

// compareSemanticFact 用途 把两侧实填日期、最终等级或主管角色交给现有 Go 裁决器。
// 参数 spec、result、facts、left、right 为检查点、当前结论、报告实填回执和安全配对原件。
// 返回值 具备双方证据的核对，单边或歧义时只保留待核。
func compareSemanticFact(spec checkpointRegistration, result Result, facts []value, left, right Document) Result {
	if spec.CheckpointID == "report_classification_date" || spec.CheckpointID == "report_commission_date" {
		for _, fact := range facts {
			if dateValue(fact.text) == "" && semanticMonthOnlyDate.MatchString(fact.text) {
				result.Status = "manual"
				result.Message = "日期填写不完整，缺少具体日：" + strings.TrimSpace(fact.text)
				result.Evidence = []Evidence{fact.source}
				return result
			}
		}
	}
	switch spec.CheckpointID {
	case "report_classification_date", "report_commission_date":
		for _, resolved := range localDateResolutions(left, right) {
			if resolved.finding.Field == crossDateFieldPrefix+strings.TrimPrefix(spec.CheckpointID, "report_") &&
				semanticHasFact(facts, resolved.finding.Evidence) {
				result.CrossMaterial = true
				result.Evidence = resolved.finding.Evidence
				result.Message = resolved.statement
				result.findings = []reviewFinding{resolved.finding}
				if resolved.finding.Kind == "cross_defect" {
					result.Status = "fail"
				}
				return result
			}
		}
	case "report_actual_final_grade", "report_direct_supervisor":
		var local AuditSubcheck
		var ok bool
		if spec.CheckpointID == "report_actual_final_grade" {
			local, ok = plannedFinalProtectionLevel(left, right, dateComparisonObject(left, right))
		} else {
			local, ok = plannedPersonnelContact(left, right, facts...)
		}
		if ok && !local.partial && semanticHasFact(facts, local.Evidence) &&
			(local.Status == "checked" || local.Status == "issue_found") &&
			slices.ContainsFunc(local.Evidence, func(ref Evidence) bool { return ref.materialKey() == left.materialKey() }) {
			result.CrossMaterial, result.Evidence, result.Message = true, local.Evidence, local.Message
			if local.Status == "issue_found" {
				result.Status = "fail"
			}
			if local.finding.Kind != "" {
				result.findings = []reviewFinding{local.finding}
			}
			return result
		}
	default:
		return result
	}
	result.Status, result.Message = "manual", "已取得本对象报告原文，备案表对应实填值仍需核对"
	return result
}

// semanticHasFact 用途 确认 Go 对照的报告位置是模型实际提交并验明的事实。
// 参数 facts、refs 为已核验模型实填值和本地裁决引用。
// 返回值 至少一个核验回执与本地裁决引用的物理位置和文字吻合。
func semanticHasFact(facts []value, refs []Evidence) bool {
	return slices.ContainsFunc(facts, func(fact value) bool {
		return slices.ContainsFunc(refs, func(ref Evidence) bool {
			return fact.source.materialKey() == ref.materialKey() &&
				(strings.Contains(comparable(ref.Quote), comparable(fact.text)) || fact.source.Location == ref.Location)
		})
	})
}

// semanticJudgment 用途 核验语义检查的原件引文与语义归属。
// 参数 spec、item、job、index 分别为预期检查点、模型判断、对象包与本轮原件。
// 返回值 保留独立缺陷及双边证据，越界、缺失和伪装的客观结论一律待核。
func semanticJudgment(spec checkpointRegistration, item aiItem, job semanticJob,
	index map[string]preparedSource,
) Result {
	manual := Result{RuleID: spec.RuleID, Status: "manual", Message: "请核对原件是否明确记载本检查项所需内容。",
		CheckKeys: []string{spec.CheckpointID}}
	if job.compact {
		manual.Message = compactReviewMessage(spec.CheckpointID, manual.Message)
	}
	if job.compact && spec.CheckpointID == "report_topology_scope" {
		manual.Message = "请查看拓扑原图，核对设备连线与网络边界。"
	}
	if item.RuleID != spec.RuleID || item.CheckKey != spec.CheckpointID {
		return manual
	}
	if spec.RuleID == "classification_date" || spec.RuleID == "responsible_person" ||
		spec.RuleID == "object_number" {
		return manual
	}
	item.Status = strings.ToLower(strings.TrimSpace(item.Status))
	if job.compact {
		switch item.Status {
		case "pass", "passed", "checked", "no_conflict", "通过", "无冲突", "一致":
			item.Status = "pass"
		}
	}
	if semanticJudgmentNeedsReview(item, job.compact) {
		return semanticManualJudgment(manual, spec, item, job, index)
	}
	if job.compact && item.Status == "pass" && !compatiblePositiveEvidence(spec, job, &item, index) {
		return manual
	}
	for _, finding := range item.Findings {
		if finding.Field != spec.CheckpointID || finding.CheckKey != spec.CheckpointID ||
			(finding.Kind != "defect" || finding.FindingType != "missing") ||
			(finding.Code != "" && !strings.HasPrefix(spec.ReportCheck, finding.Code)) {
			return manual
		}
		if !semanticCitationsAllowed(spec, job, finding.Evidence, index) {
			return manual
		}
	}
	causalPass := job.compact && item.Status == "pass" && checkpointEvidenceKinds[spec.CheckpointID] == "causal"
	if causalPass {
		if item.Causal == nil && len(item.Evidence) > 0 {
			if evidence := recoverLocalCausalReceipt(spec, job, item.Evidence, index); len(evidence) != 0 {
				return Result{RuleID: spec.RuleID, CheckKeys: []string{spec.CheckpointID},
					Status: "pass", Message: "已核对报告原文所载侵害客体、程度和具体后果", Evidence: evidence}
			}
		}
		roles, valid := causalEvidenceFor(spec, job, item, index)
		if !valid {
			return manual
		}
		item.Evidence = roles
	}
	if !semanticCitationsAllowed(spec, job, item.Evidence, index) {
		return manual
	}
	if job.compact && item.Status == "pass" && pairedSemanticBusinessSummary(spec, job) &&
		!completeBusinessSummaryCitations(item.Evidence, index) {
		return manual
	}
	if !causalPass && item.Status != "manual" && spec.ReportCheck != "" {
		citations := slices.Clone(item.Evidence)
		for _, finding := range item.Findings {
			citations = append(citations, finding.Evidence...)
		}
		if !slices.ContainsFunc(citations, func(citation aiCitation) bool {
			source := index[citation.SourceID]
			if job.compact && item.Status == "pass" && semanticLinkedProofRequired(spec.CheckpointID) {
				return semanticCrossSectionSource(spec, source)
			}
			return !isTopologyOCRHint(source.Ref) && (semanticTargetSource(spec, source, job.sources) ||
				job.compact && item.Status == "pass" && semanticCrossSectionSource(spec, source))
		}) {
			return manual
		}
	}
	// 模型消息不进入正式问题卡，只允许具有同一原件, 同一检查点的可复核原因。
	for i := range item.Findings {
		raw := &item.Findings[i]
		if !semanticEmptyField(raw.Evidence, index) {
			return manual
		}
		raw.Text = "已定位原件法定要素的实填空格"
	}
	item.Message = "已核对本检查点的原件依据"
	switch item.Status {
	case "fail":
		item.Message = "缺失法定要素，已定位实填空格"
	case "manual":
		item.Message = manual.Message
	}
	if job.compact {
		for i := range item.Evidence {
			_, item.Evidence[i].Quote, _ = semanticJobCitation(job, spec.RuleID, item.Evidence[i], index)
		}
		for i := range item.Findings {
			for j := range item.Findings[i].Evidence {
				ref := &item.Findings[i].Evidence[j]
				_, ref.Quote, _ = semanticJobCitation(job, spec.RuleID, *ref, index)
			}
		}
	}
	result := verifiedAIItem(item, index)
	if job.compact && result.Status == "manual" && result.Message == "已核对本检查点的原件依据" {
		result.Message = manual.Message
	}
	if result.Status == "fail" && !slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	}) {
		return manual
	}
	if spec.CheckpointID == "filing_industry_identity" && result.Status == "pass" {
		raw, err := json.Marshal(struct {
			Items []aiItem `json:"items"`
		}{[]aiItem{item}})
		if err == nil {
			if label := verifiedFilingIndustry(raw, job.sources); label != "" {
				result.Industry = &FilingIndustry{Status: "verified", Label: label}
			}
		}
	}
	return result
}

// semanticJudgmentNeedsReview 用途 隔离陌生枚举和不能与结论同时成立的发现。
// 参数 item、compact 为本检查回执及紧凑协议标记。
// 返回值 只能作为待核提示时为真。
func semanticJudgmentNeedsReview(item aiItem, compact bool) bool {
	switch item.Status {
	case "pass", "fail", "not_applicable":
	default:
		return true
	}
	return slices.ContainsFunc(item.Findings, func(finding aiFinding) bool {
		positive := compact && item.Status == "pass" && finding.Kind == "checked" && finding.FindingType == ""
		missing := item.Status == "fail" && finding.Kind == "defect" && finding.FindingType == "missing"
		return !positive && !missing
	})
}

// semanticManualJudgment 用途 将有真实原件支持的模型提示登记为当前检查点待核。
// 参数 result、spec、item、job、index 分别为待核结果、检查点、回执、语义包与已发送出处。
// 返回值 带来源的待核提示；缺少可核引文时使用本地提示。
func semanticManualJudgment(result Result, spec checkpointRegistration, item aiItem, job semanticJob,
	index map[string]preparedSource,
) Result {
	if item.RuleID != spec.RuleID || item.CheckKey != spec.CheckpointID {
		return result
	}
	for _, finding := range item.Findings[:min(64, len(item.Findings))] {
		if finding.Field != "" && finding.Field != spec.CheckpointID ||
			finding.CheckKey != "" && finding.CheckKey != spec.CheckpointID {
			continue
		}
		citations := finding.Evidence
		if len(citations) == 0 {
			citations = item.Evidence
		}
		var refs []Evidence
		for _, citation := range citations {
			if ref, ok := semanticManualEvidence(spec, job, citation, index); ok && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
				if len(refs) == 8 {
					break
				}
			}
		}
		if len(refs) == 0 {
			continue
		}
		text := strings.Map(func(char rune) rune {
			if unicode.Is(unicode.Cf, char) || unicode.IsControl(char) && !unicode.IsSpace(char) {
				return -1
			}
			return char
		}, finding.Text)
		text, _ = boundedModelCallText(text, "", 2048)
		if text = findingText(text, 200); text != "" {
			result.Message = "模型提示（待人工核对）：" + text
			result.Evidence = refs
			return result
		}
	}
	return result
}

// semanticManualEvidence 用途 将待核模型引文映射到所属检查点内的真实原件正文。
// 参数 spec、job、citation、index 为检查点、对象包、引文和已发送出处。
// 返回值 可直接定位的摘录，以及是否通过原文和职责范围核验。
func semanticManualEvidence(spec checkpointRegistration, job semanticJob, citation aiCitation,
	index map[string]preparedSource,
) (Evidence, bool) {
	src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
	if !ok || src.Ref.Kind != "" || !hasPhysicalReviewLocation(src.Ref) ||
		!semanticEvidenceSupports(spec, src, quote) {
		return Evidence{}, false
	}
	meta := src.Prompt.Metadata
	if meta.DocType == report && !semanticTargetSource(spec, src, job.sources) &&
		!semanticCrossSectionSource(spec, src) {
		_, causalSections := causalReportSections(spec)
		if checkpointEvidenceKinds[spec.CheckpointID] != "causal" ||
			!slices.Contains(causalSections, meta.SectionCode) {
			return Evidence{}, false
		}
	}
	ref := src.Ref
	ref.Quote = evidenceQuote(quote)
	return ref, true
}

// compatiblePositiveEvidence 用途 兼容旧通过回包把正面引文放在检查发现中。
// 参数 spec、job、item、index 为当前职责、原件范围、回包及已发送出处。
// 返回值 显式通过且未夹带负面发现时为真；原文、对象及文种由统一验证继续核验。
func compatiblePositiveEvidence(spec checkpointRegistration, job semanticJob, item *aiItem,
	index map[string]preparedSource,
) bool {
	for _, finding := range item.Findings {
		if finding.Kind != "checked" || (finding.Field != "" && finding.Field != spec.CheckpointID) ||
			(finding.CheckKey != "" && finding.CheckKey != spec.CheckpointID) ||
			!semanticCitationsAllowed(spec, job, finding.Evidence, index) {
			return false
		}
		item.Evidence = append(item.Evidence, finding.Evidence...)
	}
	item.Findings = nil
	if spec.CheckpointID == "report_topology_scope" {
		return slices.ContainsFunc(item.Evidence, func(cite aiCitation) bool {
			return topologyImageObservation(index[cite.SourceID].Ref)
		})
	}
	return true
}

// semanticEmptyField 用途 只允许完整原件结构中确有空值的候选形成缺项。
// 参数 citations、index 为模型提供的空栏位置和服务端原件来源。
// 返回值 物理表格存在明确缺失标记且没有实填时为真。
func semanticEmptyField(citations []aiCitation, index map[string]preparedSource) bool {
	return slices.ContainsFunc(citations, func(ref aiCitation) bool {
		src := index[ref.SourceID]
		cell := src.Prompt.Structure
		return cell != nil && cell.Row > 0 && cell.Column > 0 &&
			slices.Contains([]string{"未填写", "未提供", "未填报"}, strings.TrimSpace(src.Prompt.Text))
	})
}

// semanticCitationsAllowed 用途 核对检查点的原文归属及配对范围。
// 参数 spec、job、citations、index 为审核声明、当前对象、本轮引文及材料索引。
// 返回值 所有引用可用，且跨材料检查引用两个真实物理文种时为真。
func semanticCitationsAllowed(spec checkpointRegistration, job semanticJob, citations []aiCitation,
	index map[string]preparedSource,
) bool {
	kinds := make(map[string]bool)
	for _, citation := range citations {
		src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
		if !ok || job.compact && !semanticEvidenceSupports(spec, src, quote) {
			return false
		}
		if !isGlobalObjectID(src.Prompt.Metadata.ObjectID) {
			kinds[src.Prompt.Metadata.DocType] = true
		}
	}
	return spec.Trigger != onPairedObject || kinds[form] && kinds[report]
}

// completeBusinessSummaryCitations 用途 确认通过回执确实引用了业务摘要和两节报告正文。
// 参数 citations、index 为已验真且归属当前对象的回执引文及其原文索引。
// 返回值 三个不同职责的来源均被引用时为真。
func completeBusinessSummaryCitations(citations []aiCitation, index map[string]preparedSource) bool {
	var filing, business, service bool
	for _, citation := range citations {
		src := index[citation.SourceID]
		switch src.Prompt.Metadata.SectionCode {
		case "F02":
			filing = true
		case "R06":
			business = true
		case "R10":
			service = true
		}
	}
	return filing && business && service
}
