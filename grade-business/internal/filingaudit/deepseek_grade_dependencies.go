package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
)

const gradeDependencyVersion = "final-grade-evidence-v1"
const gradeDependencyPrompt = "\n若有 gradeFacts，服务端已绑定同对象表三 03 与报告 R14 的实填最终等级。" +
	"直接复用列出的值、比较及原文编号，无需重新提取该字段或重复输出该条事实。" +
	"仍须返回 protection_level 的报告单件结果和跨材料比较，核对分项、客体、程度、矩阵、等级论证及其余语义关系。" +
	"如发现两侧原文或口径有冲突，引用对应原文说明。"

type finalGradeSource struct {
	grade   string
	value   Evidence
	context Evidence
}

type gradeDependencyScopeKey struct{}
type gradePairingKey struct{}

const gradePairingVersion = "grade-object-pairing-v1"

type gradeDependencyDecision struct {
	form, report finalGradeSource
	object       string
	status       string
}

type verifiedGradeFact struct {
	Field         string `json:"field"`
	Object        string `json:"object"`
	FormSource    string `json:"formSource"`
	FormContext   string `json:"formContext"`
	FormGrade     string `json:"formGrade"`
	ReportSource  string `json:"reportSource"`
	ReportContext string `json:"reportContext"`
	ReportGrade   string `json:"reportGrade"`
	Comparison    string `json:"comparison"`
}

// withGradePairing 用途 在同批所有主材料上预先确认逐报告的唯一等级对照对象。
// 参数 ctx、docs 为共享任务上下文和已经按原件身份解析的主材料。
// 返回值 仅供等级义务使用的对象配对。候选歧义时保持该对象待核。
func withGradePairing(ctx context.Context, docs []Document) context.Context {
	forms, reports := splitFormReports(docs)
	pairs := make(map[materialKey]materialKey, len(forms))
	for _, candidate := range forms {
		matched := identityReportForForm(candidate, forms, reports)
		if matched.Kind == report && sameDateComparisonObject(candidate, matched) &&
			separateMaterialSources(candidate.evidenceAt("", ""), matched.evidenceAt("", "")) {
			pairs[matched.materialKey()] = candidate.materialKey()
		}
	}
	return context.WithValue(ctx, gradePairingKey{}, pairs)
}

// gradeComparisonForms 用途 为当前等级比较取唯一的备案表前序核验结果。
// 参数 ctx、doc、forms 为批次配对、当前报告及实际可使用的备案表结果。
// 返回值 唯一可信来源或空。其他跨材料规则仍可读取其原有候选材料。
func gradeComparisonForms(ctx context.Context, doc Document, forms []reviewedDocument) []reviewedDocument {
	pairs, planned := ctx.Value(gradePairingKey{}).(map[materialKey]materialKey)
	if !planned {
		return forms
	}
	key, matched := pairs[doc.materialKey()]
	if !matched {
		return nil
	}
	for _, candidate := range forms {
		if candidate.doc.materialKey() == key {
			return []reviewedDocument{candidate}
		}
	}
	return nil
}

// attachGradeDependency 用途 为等级比较复用已经获证的同对象最终等级。
// 参数 ctx、input、file、forms、sources 为任务上下文、续审输入、双方单件及原出处。
// 返回值 保留复用判定的上下文及追加必要取证上下文后的原文表。
func (d *DeepSeek) attachGradeDependency(ctx context.Context, input *reviewFollowup, file reviewedDocument,
	forms []reviewedDocument, sources []preparedSource,
) (context.Context, []preparedSource) {
	if input.Stage != "cross_check" || !slices.ContainsFunc(input.Rules, func(rule Rule) bool {
		return rule.ID == "protection_level"
	}) {
		return ctx, sources
	}
	if slices.ContainsFunc(input.LocalChecks, func(check localAuditPromptCheck) bool {
		return check.Field == finalProtectionComparisonField && check.CrossMaterial
	}) {
		return withGradeDependencyTrace(ctx, "existing_local_receipt", ""), sources
	}
	scope, _ := ctx.Value(gradeDependencyScopeKey{}).(string)
	if !d.config.ReuseVerifiedGradeEvidence {
		scope = ""
	}
	decision, err := d.gradeWork.run(ctx, "final-grade-source", scope, func() (gradeDependencyDecision, error) {
		return crossGradeDependency(file, forms), nil
	})
	if err != nil {
		return ctx, sources
	}
	if decision.status != "eligible" {
		return withGradeDependencyTrace(ctx, decision.status, ""), sources
	}
	formSide, reportSide, object := decision.form, decision.report, decision.object
	digest, _ := fingerprint(gradeDependencyVersion, object, formSide.grade, formSide.value,
		formSide.context, reportSide.grade, reportSide.value, reportSide.context)
	if !d.config.ReuseVerifiedGradeEvidence {
		return withGradeDependencyTrace(ctx, decision.status, digest), sources
	}
	numbers := documentPlatformNumbers(forms[0].doc, file.doc)
	fact := verifiedGradeFact{Field: finalProtectionComparisonField,
		Object:    maskKnownPlatformNumbers(maskPersonalData(object), numbers),
		FormGrade: formSide.grade, ReportGrade: reportSide.grade, Comparison: "match"}
	initialSources := len(sources)
	sources, fact.FormSource = gradeEvidenceSource(sources, forms[0].doc, formSide.value, "FGV")
	sources, fact.FormContext = gradeEvidenceSource(sources, forms[0].doc, formSide.context, "FGC")
	sources, fact.ReportSource = gradeEvidenceSource(sources, file.doc, reportSide.value, "RGV")
	sources, fact.ReportContext = gradeEvidenceSource(sources, file.doc, reportSide.context, "RGC")
	maskProofSourceNumbers(sources[initialSources:], numbers)
	input.GradeFacts = []verifiedGradeFact{fact}
	input.Sources = sourcePrompts(sources)
	return withGradeDependencyTrace(ctx, "reused", digest), sources
}

// crossGradeDependency 用途 只接受独立审核确已引用并可核实口径的双边原文。
// 参数 file、forms 为当前跨材料任务已取得的报告和备案表单件结果。
// 返回值 两侧已核字段、唯一对象及可诊断的复用判定。
func crossGradeDependency(file reviewedDocument, forms []reviewedDocument) gradeDependencyDecision {
	if len(forms) != 1 || file.doc.Kind != report || forms[0].doc.Kind != form {
		return gradeDependencyDecision{status: "ambiguous_material"}
	}
	formDoc, reportDoc := forms[0].doc, file.doc
	object := dateComparisonObject(formDoc, reportDoc)
	if object == "" || !separateMaterialSources(formDoc.evidenceAt("", ""), reportDoc.evidenceAt("", "")) {
		return gradeDependencyDecision{status: "unpaired_object"}
	}
	formSide, reportSide := gradeSourceFromForm(formDoc), gradeSourceFromReport(reportDoc, object)
	if formSide.grade == "" || reportSide.grade == "" {
		return gradeDependencyDecision{status: "unverified_role"}
	}
	if !reviewSupportsGrade(forms[0], formSide.value) || !reviewSupportsGrade(file, reportSide.value) {
		return gradeDependencyDecision{status: "unverified_independent_evidence"}
	}
	if formSide.grade != reportSide.grade {
		return gradeDependencyDecision{status: "conflicting_values"}
	}
	return gradeDependencyDecision{form: formSide, report: reportSide, object: object, status: "eligible"}
}

// gradeSourceFromForm 用途 从唯一物理表三读取明确的最终等级实填与栏名。
// 参数 doc 为当前备案表原件。
// 返回值 可定位的最终等级，栏目不唯一或不可读时为空。
func gradeSourceFromForm(doc Document) finalGradeSource {
	return gradeSourceFromFormPart(doc, 2)
}

// gradeSourceFromFormPart 用途 读取表三某一明确等级栏的真实值格和角色标签。
// 参数 doc 为备案表，index 为业务信息、系统服务或最终等级的固定下标。
// 返回值 同一物理行的唯一可核值，空漏或歧义时为空。
func gradeSourceFromFormPart(doc Document, index int) finalGradeSource {
	objects := filingSubcheckTables(doc, 2)
	tables := filingSubcheckTables(doc, 3)
	if len(objects) != 1 || len(tables) != 1 {
		return finalGradeSource{}
	}
	object := filingBranchObjectAt(doc, objects[0])
	if len(object.evidence) == 0 || !gradeTableMatchesObject(doc, tables[0], object) {
		return finalGradeSource{}
	}
	var gradeRow *filingFormRow
	for _, row := range tables[0].rows {
		for _, cell := range row.Cells {
			if filingProtectionPartIndex(cell.Text) == index {
				if gradeRow != nil {
					return finalGradeSource{}
				}
				gradeRow = row
			}
		}
	}
	if gradeRow == nil {
		return finalGradeSource{}
	}
	part := filingTableProtectionParts(doc, filingSubcheckRows{rows: []*filingFormRow{gradeRow}})[index]
	grade, ref := part.grade()
	if !locatedFilingCountEvidence(ref) || !locatedFilingCountEvidence(part.label) {
		return finalGradeSource{}
	}
	if !gradeExplicitInOriginal(doc, ref) || !gradeExplicitInOriginal(doc, part.label) {
		return finalGradeSource{}
	}
	return finalGradeSource{grade: grade, value: ref, context: part.label}
}

// gradeTableMatchesObject 用途 区分表三未单列对象与表三对象实填无法确认的情况。
// 参数 doc、table、object 为当前备案表、表三和表二确认的对象。
// 返回值 已显示的对象标识都能核实，且表二与表三无冲突时为真。
func gradeTableMatchesObject(doc Document, table filingSubcheckRows, object filingBranchObject) bool {
	for _, field := range []string{strings.Join(labels["system"], "|"), strings.Join(labels["object"], "|")} {
		input := branchFieldInput(doc, table.rows, field)
		if input.label.Location != "" && (!input.known || !branchActualValue(input.text)) {
			return false
		}
	}
	actual := filingBranchObjectAt(doc, table)
	return (actual.name == "" || actual.name == object.name) &&
		(actual.number == "" || actual.number == object.number)
}

// gradeSourceFromReport 用途 从 R14 同一物理结果行取得同对象的最终等级和实际列头。
// 参数 doc、object 为当前报告原件及双方已核实的对象名称。
// 返回值 存在明确最终等级角色的原文，缺少唯一上下文时为空。
func gradeSourceFromReport(doc Document, object string) finalGradeSource {
	grade, ref := filingCurrentReportGrade(doc)
	if grade == "" || !gradeExplicitInOriginal(doc, ref) {
		return finalGradeSource{}
	}
	facts := readReportProtection(doc)
	tally := reportGradeFrequency(doc, facts, 2)
	canonical, _ := primaryReportGrade(doc, facts.grades["level"], tally)
	if facts.multipleObjects || tally.conflict || canonical != grade {
		return finalGradeSource{}
	}
	lines := filingCurrentReportConclusionLines(doc)
	index := slices.IndexFunc(lines, func(line Line) bool { return line.Location == ref.Location })
	if index < 0 {
		return finalGradeSource{}
	}
	if !reportGradeRowMatchesObject(doc, lines, index, object) {
		return finalGradeSource{}
	}
	label := reportGradeColumnLabel(doc, lines, index)
	if !locatedFilingCountEvidence(label) || !gradeExplicitInOriginal(doc, label) {
		return finalGradeSource{}
	}
	return finalGradeSource{grade: grade, value: ref, context: label}
}

// reportGradeRowMatchesObject 用途 绑定 R14 最终等级值格所在行的对象名称及其物理表头。
// 参数 doc、lines、index、object 为报告、R14 实际正文、等级锚点和待配对的对象名称。
// 返回值 同一行的唯一实填对象与备案对象相同时为真。
func reportGradeRowMatchesObject(doc Document, lines []Line, index int, object string) bool {
	cell := lines[index].Structure
	if cell == nil || cell.Table == 0 || cell.Row < 2 {
		return false
	}
	var names []value
	for headerIndex, line := range lines[:index] {
		pos := line.Structure
		if pos != nil && pos.Table == cell.Table && pos.Row == cell.Row-1 &&
			comparable(line.Text) == "定级对象名称" {
			if name, ok := reportConclusionNameBelow(doc, headerIndex); ok {
				names = append(names, name)
			}
		}
	}
	return len(names) == 1 && dateObjectName(names[0].text) == object
}

// reportGradeColumnLabel 用途 解析 R14 横排结论表中实填值正上方的最终等级列头。
// 参数 doc、lines、index 为当前报告、R14 实际正文及实填等级位置。
// 返回值 唯一列头的真实引文，没有可验证列头时为空。
func reportGradeColumnLabel(doc Document, lines []Line, index int) Evidence {
	return reportConclusionRoleLabel(doc, lines, index, "level")
}

// reportConclusionRoleLabel 用途 按表格物理列定位业务、服务或最终等级列头。
// 参数 doc、lines、index、role 为报告、R14 原文、实填值格和预期的等级角色。
// 返回值 唯一可查的列头，列坐标或角色不一致时为空。
func reportConclusionRoleLabel(doc Document, lines []Line, index int, role string) Evidence {
	cell := lines[index].Structure
	if cell == nil || cell.Table == 0 || cell.Row < 2 {
		return Evidence{}
	}
	var label Evidence
	for _, line := range lines[:index] {
		pos := line.Structure
		if pos == nil || pos.Table != cell.Table || pos.Row != cell.Row-1 || pos.Column != cell.Column ||
			protectionFieldKeys[comparable(line.Text)] != role {
			continue
		}
		if label.Location != "" {
			return Evidence{}
		}
		label = filingLineEvidence(doc, line, line.Text)
	}
	return label
}

// gradeExplicitInOriginal 用途 核实值和说明均为当前材料唯一定位的原文。
// 参数 doc 为原件，ref 为待复用的值格或栏名。
// 返回值 实际位置和连续原文均匹配时为真。
func gradeExplicitInOriginal(doc Document, ref Evidence) bool {
	if !locatedFilingCountEvidence(ref) || ref.Kind != "" || ref.materialKey() != doc.materialKey() {
		return false
	}
	count := 0
	for _, line := range doc.Lines {
		if line.Location == ref.Location {
			if !strings.Contains(evidenceQuote(line.Text), ref.Quote) {
				return false
			}
			count++
		}
	}
	return count == 1
}

// reviewSupportsGrade 用途 核对既有独立结果是否已引用这个准确值格。
// 参数 file 为当前原件及经验证的单件结果，ref 为重新核实的字段原文。
// 返回值 既有明确结果包含本原件、锚点与实际值时为真。
func reviewSupportsGrade(file reviewedDocument, ref Evidence) bool {
	for _, check := range file.checks {
		if check.RuleID != "protection_level" || check.CrossMaterial ||
			(check.Status != "pass" && check.Status != "fail") || !hasModelRuleDecision(check) {
			continue
		}
		if slices.ContainsFunc(check.Evidence, func(used Evidence) bool {
			return used.Kind == "" && used.materialKey() == ref.materialKey() && used.Location == ref.Location &&
				used.WordAnchor == ref.WordAnchor && strings.Contains(used.Quote, ref.Quote)
		}) {
			return true
		}
	}
	return false
}

// gradeEvidenceSource 用途 为经核实的字段补充实际发送的原文编号。
// 参数 sources 为已发送来源，doc、ref 为当前原件和原文，id 为本用途专用编号。
// 返回值 新的来源表及模型可引用编号，原有编号保持不变。
func gradeEvidenceSource(sources []preparedSource, doc Document, ref Evidence, id string) ([]preparedSource, string) {
	if index := slices.IndexFunc(sources, comparisonSourceContains(ref)); index >= 0 {
		found := sources[index].Prompt.ID
		if strings.HasPrefix(found, "F") == (doc.Kind == form) {
			return sources, found
		}
	}
	entry := filingReferenceSource(doc, filingSourceReference{"protection_level", ref})
	entry.Prompt.ID = id
	return slices.Concat(sources, []preparedSource{entry}), id
}

// gradeDependencyCheckpointInput 用途 为续审范围绑定当前已核验的上游等级证据。
// 参数 file、forms 为报告和当前参与配对的备案表。
// 返回值 仅包含当前复用契约使用的单件等级结论，随原件与续审指纹共同失效。
func gradeDependencyCheckpointInput(file reviewedDocument, forms []reviewedDocument) [][]Result {
	reviews := slices.Concat([]reviewedDocument{file}, forms)
	values := make([][]Result, 0, len(reviews))
	for _, review := range reviews {
		items := slices.DeleteFunc(slices.Clone(review.checks), func(result Result) bool {
			return result.RuleID != "protection_level"
		})
		values = append(values, items)
	}
	return values
}

// gradeResidualReply 用途 防止模型把复用的最终值格当作剩余等级义务的唯一证明。
// 参数 raw、sources、fact 为实际回包、来源清单及本轮已复用的最终等级事实。
// 返回值 保留独立有效条目的回包，以及是否要沿用未裁减的原文步骤补查。
func gradeResidualReply(raw []byte, sources []preparedSource, fact verifiedGradeFact) ([]byte, bool) {
	var response struct {
		Items       []json.RawMessage
		Comparisons []json.RawMessage
	}
	if json.Unmarshal(raw, &response) != nil || response.Items == nil || response.Comparisons == nil {
		return raw, false
	}
	initialItems, initialComparisons := len(response.Items), len(response.Comparisons)
	response.Items = slices.DeleteFunc(response.Items, func(item json.RawMessage) bool {
		return gradeOnlyConclusion(item, sources, fact, false)
	})
	response.Comparisons = slices.DeleteFunc(response.Comparisons, func(item json.RawMessage) bool {
		return gradeOnlyConclusion(item, sources, fact, true)
	})
	if len(response.Items) == initialItems && len(response.Comparisons) == initialComparisons {
		return raw, false
	}
	verified, err := json.Marshal(response)
	if err != nil {
		return raw, false
	}
	return verified, true
}

// gradeOnlyConclusion 用途 识别只重复已复用最终等级出处的确定结论。
// 参数 entry、sources、fact 为结论、原件索引及已复用证据，cross 表示需要核查双边。
// 返回值 缺少其余独立原文时为真，未确认状态继续由现有校验处理。
func gradeOnlyConclusion(entry json.RawMessage, sources []preparedSource, fact verifiedGradeFact, cross bool) bool {
	var item aiItem
	if json.Unmarshal(entry, &item) != nil || item.RuleID != "protection_level" ||
		(cross && item.Status != "match" && item.Status != "conflict") ||
		(!cross && item.Status != "pass" && item.Status != "fail") {
		return false
	}
	var residualForm, residualReport bool
	for _, cited := range item.Evidence {
		index := slices.IndexFunc(sources, func(source preparedSource) bool { return source.Prompt.ID == cited.SourceID })
		if index < 0 || cited.Quote == "" || !strings.Contains(sources[index].Prompt.Text, cited.Quote) {
			continue
		}
		ref := sources[index].Ref
		final := slices.ContainsFunc(sources, func(source preparedSource) bool {
			return slices.Contains([]string{fact.FormSource, fact.ReportSource, fact.FormContext, fact.ReportContext},
				source.Prompt.ID) && source.Ref.materialKey() == ref.materialKey() && source.Ref.Location == ref.Location
		})
		if !final {
			residualForm = residualForm || strings.HasPrefix(cited.SourceID, "F")
			residualReport = residualReport || !strings.HasPrefix(cited.SourceID, "F")
		}
	}
	return !residualReport || cross && !residualForm
}

// hasVerifiedGradePayload 用途 判定实际结构化输入是否携带已核最终等级。
// 参数 body 为本轮续审输入的 JSON。
// 返回值 本轮确有等级事实时为真。
func hasVerifiedGradePayload(body []byte) bool {
	return bytes.Contains(body, []byte(`"gradeFacts":[`))
}
