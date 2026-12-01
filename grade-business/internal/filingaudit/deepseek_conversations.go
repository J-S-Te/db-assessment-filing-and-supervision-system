package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const ComparingMaterials = "deepseek_compare"

const followupPrompt = `
继续同一材料的审核会话。上一轮 assistant 是服务端核验并整理过的本材料结论。
第二轮 sources 只含本材料依据、已批准的视觉观察和备案表已核验的依据。图像观察只说明可见状态，真实性须人工确认。
items 仍按 11 项给出本材料结论。另输出 comparisons 数组，记录不同材料之间的逐规则比较。非跨材料阶段输出空数组。
JSON 示例：{"items":[{"ruleId":"protection_level","status":"manual","message":"待核实","evidence":[]}],"comparisons":[{"ruleId":"protection_level","status":"conflict","message":"定级报告 R14 的第三级与备案表表三 03 的第二级不一致","evidence":[{"sourceId":"S2","quote":"报告原文"},{"sourceId":"FS1","quote":"备案表原文"}]}]}。
comparisons 的 status 只能是 match、conflict 或 unresolved。match 和 conflict 必须引用双方原文并说明对象和口径。
不可把近似名称、不同角色、分项与最终等级或不同时间当成矛盾。关联不清用 unresolved。
日期按同一对象和同一时间含义核对，仅对照双方明确记载的定级或实际投运日期。报告仅载建设年月、落款日期或未写本就无需在报告重复的日期时，保留备案表内日期核对结论。投入运行可早于定级。表三 04 定级时间和填表日期必须为同一公历日期，不同日期是 classification_date 的表内问题，并引用同一表三的两处实填日期。
` + filingCoverDatesRule + `
已证实的同口径等级冲突归为“前后不一致”。message 以“【前后不一致】”开头，直接指出具体材料、冲突位置及实际等级，紧接写明同一分项各处的实际值及依据。证据不足以确定应改哪一处时，并列有矛盾的各处。矩阵错标和正文、结论表、备案表的同一处矛盾合为一条。
` + protectionGradeFrequencyRule + `
按表二对象名称、表四云服务商或客户字段、报告 R02 定级范围及 R10 服务对象关联本次对象和角色。仅比较同一对象和同一职责。平台等级与业务系统等级分别对应各自对象。
资产比较先区分部署范围、网络性质、云部署模式和数据存储平台。局域网、业务专网与公有云可并存。按表六 12 与 R04 核对同一数据的主库、备份等实际存储范围及用途。
拓扑可读时按适用场景核对 R02 正文、图中的实际区域和平台名称、设备位置、跨界链路及边界控制点。图文矛盾逐处定位。没有可用图像依据时写“拓扑图无法核验，需人工进行图文对照”，不推定图未送检或原件缺图。
业务描述优先读 businessSection 标记的三处正文字段。备案表是可能较简短的功能摘要，逐项确认 R03 承载业务支持的功能，再看 R10 系统服务是否概括对应的用途、服务对象和范围。表二 05 勾选 03 表明同时面向单位内部人员与社会公众。R03 与 R10 分别提及两类人群的内容可以互补。详略不同、合理同义和功能次序变化可为 match。明确相互排除才是 conflict，缺乏相应出处为 unresolved，并指出具体事项。
` + filingServiceSelectionRule + filingDataCaptionRule + filingDataExchangeRule + filingDataResponsibilityRule + `
备案表表一 08 联系人和报告 R05 直接负责的主管人员仅比对实际姓名，姓名相同时不因职务、部门称谓或证件号差异认定冲突。已定位到相应的表四证明栏附图时认定已附，另外核对内容。
保留单件已确认的缺陷。需要修正上一轮时，说明新依据。只在有可定位观察且无需真实性确认的情况下使用视觉证据。`

type reviewedFact struct {
	Field    string `json:"field"`
	Value    string `json:"value"`
	SourceID string `json:"sourceId"`
}

type reviewFollowup struct {
	RuleGroup   string         `json:"ruleGroup,omitempty"`
	Rules       []Rule         `json:"rules,omitempty"`
	Stage       string         `json:"stage"`
	FormReviews []summaryFile  `json:"formReviews,omitempty"`
	FormFacts   []reviewedFact `json:"formFacts,omitempty"`
	Sources     []promptSource `json:"sources"`
}

// followupDocuments 用途为在备案表结果发布后进行报告续审，并回填可获取的图像证据。
// 参数 ctx、files、unit 为批次与已核验单件，progress 和 batch 用于显示续审，store 为检查点存储。
// 返回值 模型、取消或进度存储错误。
func (d *DeepSeek) followupDocuments(ctx context.Context, files []reviewedDocument, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints,
) error {
	for _, kind := range []string{form, report} {
		for index, file := range files {
			if file.doc.Kind != kind {
				continue
			}
			forms := slices.DeleteFunc(slices.Clone(files), func(item reviewedDocument) bool { return item.doc.Kind != form })
			if kind == form {
				forms = nil
			}
			checks, err := d.followupDocument(ctx, file, forms, unit, store, func(stage string) error {
				return progress(stage, batch.Materials, len(files))
			})
			if kind == report && len(forms) != 0 {
				guardReportedLevelComparison(checks, append(forms, file))
			}
			if err != nil {
				files[index].checks = retainFollowupChecks(file, checks)
				return err
			}
			files[index].checks = checks
			previous := batch.Materials[index]
			outcome := materialOutcome(file.doc, checks, nil)
			outcome.CompletedRules, outcome.TotalRules = previous.CompletedRules, previous.TotalRules
			batch.Materials[index] = outcome
		}
	}
	return d.observeSupplementalMaterials(ctx, files, progress, batch, store)
}

// retainFollowupChecks 用途 补跑中断时保留已核验结果和未参与续审的单件结论。
// 参数 file 为首轮材料及审核结果，updates 为本轮已取得的续审结果。
// 返回值 用于不完整批次汇总的规则结论。
func retainFollowupChecks(file reviewedDocument, updates []Result) []Result {
	if len(updates) == 0 {
		return file.checks
	}
	retained := make(map[string]Result, len(file.checks))
	for _, check := range file.checks {
		retained[check.RuleID] = check
	}
	putRuleResults(retained, preserveInitialChecks(file.checks, updates))
	return orderedRules(retained, documentRules(file.doc.Kind))
}

// observeSupplementalMaterials 给终审补充辅助原件中已获授权的签章等可见依据。
// 参数 ctx、files、progress、batch、store 为任务、已读原件、进度与检查点。
// 返回值 观察中断或进度错误，不读超出授权区域的原件图像。
func (d *DeepSeek) observeSupplementalMaterials(ctx context.Context, files []reviewedDocument,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints,
) error {
	for _, file := range files {
		if !IsSupplementalMaterial(file.doc.Kind) {
			continue
		}
		observations, _, err := d.observeImages(ctx, file.doc, pendingVisualImages(file), store, func(stage string) error {
			return progress(stage, batch.Materials, len(files))
		})
		if err != nil {
			return err
		}
		for _, observation := range observations {
			index := slices.IndexFunc(file.checks, func(check Result) bool { return check.RuleID == observation.Prompt.RuleID })
			if index >= 0 && !slices.Contains(file.checks[index].Evidence, observation.Ref) {
				file.checks[index].Evidence = append(file.checks[index].Evidence, observation.Ref)
			}
		}
	}
	return nil
}

// followupDocument 用途为从已保存的单件结论继续定级报告或视觉核验会话。
// 参数 ctx、file、forms、unit 为上下文、当前材料、备案表证据和名录，store 和 progress 为运行状态。
// 返回值 已验证的续审结果，或模型及任务错误。
func (d *DeepSeek) followupDocument(ctx context.Context, file reviewedDocument, forms []reviewedDocument, unit Unit,
	store ReviewCheckpoints, progress func(string) error,
) ([]Result, error) {
	images := pendingVisualImages(file)
	if len(forms) == 0 && len(images) == 0 {
		return attachTopologyReview(file.doc, file.checks, nil, ""), nil
	}
	formInputs := make([]Document, 0, len(forms))
	for _, upstream := range forms {
		formInputs = append(formInputs, upstream.doc)
	}
	formReviews, formSources := summarySources(forms)
	key, err := fingerprint(checkpointProtocol, "followup", d.Profile(), followupPrompt, file.doc, file.checks,
		formInputs, formReviews, formSources, unit)
	if err != nil {
		return nil, err
	}
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil {
			return nil, err
		}
		if hit && reusableChecks(cached.Checks) {
			return cached.Checks, nil
		}
	}
	observations, topology, err := d.observeImages(ctx, file.doc, images, store, progress)
	if err != nil {
		return nil, err
	}
	if len(forms) == 0 && len(observations) == 0 {
		return attachTopologyReview(file.doc, file.checks, nil, topology), nil
	}
	checks, err := d.continueDocument(ctx, file, forms, unit, observations, store, key, progress)
	checks = attachTopologyReview(file.doc, checks, observations, topology)
	if err == nil && store != nil && len(observations) == len(images) && reusableChecks(checks) {
		err = store.Save(ctx, key, BatchResult{Checks: checks})
	}
	return checks, err
}

// continueDocument 用途为构造可重放的 DeepSeek 多轮请求并校验跨材料结论。
// 参数 ctx、file、forms、unit、observations 为本轮依据，store、key 和 progress 用于续租、区分本轮及进度。
// 返回值 保留已证实单件问题的最终单件结论或执行错误。
func (d *DeepSeek) continueDocument(ctx context.Context, file reviewedDocument, forms []reviewedDocument,
	unit Unit, observations []preparedSource, store ReviewCheckpoints, key string, progress func(string) error,
) ([]Result, error) {
	stage := ObservingImages
	if len(forms) > 0 {
		stage = ComparingMaterials
	}
	if err := progress(stage); err != nil {
		return nil, err
	}
	legacyScope, err := fingerprint(checkpointProtocol, "continuation", key, observations)
	if err != nil {
		return nil, err
	}
	scope := legacyScope
	if len(forms) > 0 {
		// 新增可核验的原文或图像证据需要重新审核，单纯的批注变化可继续复用。
		formDocs := make([]Document, 0, len(forms))
		for _, upstream := range forms {
			formDocs = append(formDocs, upstream.doc)
		}
		_, formSources := summarySources(forms)
		scope, err = fingerprint(checkpointProtocol, "cross-material", d.Profile(), followupPrompt,
			Rules(), file.doc, formDocs, observations, formSources, unit)
	}
	if err != nil {
		return nil, err
	}
	var partial BatchResult
	var resumed bool
	if len(forms) > 0 && store != nil {
		partial, resumed, err = store.Load(ctx, scope)
		if err != nil {
			return nil, err
		}
		if !resumed {
			partial, resumed, err = restoreLegacyComparison(ctx, legacyScope, scope, store)
			if err != nil {
				return nil, err
			}
		}
	}
	legacyComparison := len(forms) > 0 && (strings.EqualFold(path.Ext(file.doc.FileName), ".doc") ||
		slices.ContainsFunc(forms, func(form reviewedDocument) bool {
			return strings.EqualFold(path.Ext(form.doc.FileName), ".doc")
		}))
	useGroups, err := useGroupedReview(ctx, store, scope, resumed || legacyComparison || groupInitialReview(file.doc))
	if err != nil {
		return nil, err
	}
	if useGroups {
		return d.continueGroups(ctx, file, forms, unit, observations, stage, scope, store, partial.Checks)
	}
	own, truncated := prepareAISources(file.doc)
	inputs, sources := comparisonInput(own, observations, forms)
	inputs.Rules = catalog
	body, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	if len(forms) > 0 && len(body) > 24<<10 {
		return d.continueGroups(ctx, file, forms, unit, observations, stage, scope, store, nil)
	}
	wire, err := d.followupWire(file, nil, catalog, unit, own, truncated, body, stage)
	if err != nil {
		return nil, err
	}
	var checks []Result
	err = d.runConversationRequest(ctx, stage, wire, store, func(raw []byte) (bool, error) {
		var validationErr error
		checks, validationErr = validateFollowup(raw, sources, len(forms) > 0)
		return hasInvalidReviewEvidence(checks), validationErr
	})
	if len(forms) > 0 && (err == nil || recoverableGroupError(err) || IsReviewTimeout(err)) {
		accepted := make(map[string]Result, len(checks))
		putRuleResults(accepted, checks)
		partial.Checks = orderedRules(accepted, catalog)
		partial.Coverage = &Coverage{Status: "partial", RuleExecutions: ruleExecutions(catalog, checks)}
		if len(accepted) == len(catalog) {
			partial.Coverage.Status = "complete"
		}
		if store != nil {
			if saveErr := store.Save(ctx, scope, partial); saveErr != nil {
				return nil, saveErr
			}
		}
		if ctx.Err() == nil && (err != nil || len(accepted) != len(catalog)) {
			return d.continueGroups(ctx, file, forms, unit, observations, stage, scope, store, partial.Checks)
		}
	}
	if len(forms) == 0 && ctx.Err() == nil && (errors.Is(err, modelOutputLimit) || errors.Is(err, modelTimeout)) {
		return d.continueGroups(ctx, file, forms, unit, observations, stage, scope, store, nil)
	}
	if err != nil {
		return checks, err
	}
	return preserveInitialChecks(file.checks, checks), nil
}

// restoreLegacyComparison 用途 旧版按完整续审输入保存的规则组在同一证据范围下继续复用。
// 参数 ctx 为任务上下文，legacyScope、scope 为新旧比对指纹，store 为当前备案批次的检查点。
// 返回值 已核验的规则组结果、是否曾执行分组及读取或持久化错误。
func restoreLegacyComparison(ctx context.Context, legacyScope, scope string,
	store ReviewCheckpoints,
) (BatchResult, bool, error) {
	grouped, err := useGroupedReview(ctx, store, legacyScope, false)
	if err != nil || !grouped {
		return BatchResult{}, false, err
	}
	accepted := make(map[string]Result, len(catalog))
	for _, group := range auditRuleGroups {
		key, err := ruleGroupCheckpointKey(legacyScope, group)
		if err != nil {
			return BatchResult{}, false, err
		}
		cached, hit, err := store.Load(ctx, key)
		if err != nil {
			return BatchResult{}, false, err
		}
		if hit {
			putRuleResults(accepted, cached.Checks)
		}
	}
	partial := BatchResult{Checks: orderedRules(accepted, catalog)}
	return partial, true, store.Save(ctx, scope, partial)
}

// comparisonInput 用途为设定续审输入，并为备案表来源分配与报告互不冲突的编号。
// 参数 own、observations、forms 分别为本件文字、视觉观察及已通过校验的备案表结果。
// 返回值 JSON 输入和服务端验证表。
func comparisonInput(own, observations []preparedSource, forms []reviewedDocument) (reviewFollowup, []preparedSource) {
	formReviews, upstream := summarySources(forms)
	for index := range upstream {
		upstream[index].Prompt.ID = "F" + upstream[index].Prompt.ID
	}
	for i := range formReviews {
		for j := range formReviews[i].Checks {
			for k := range formReviews[i].Checks[j].Evidence {
				citation := &formReviews[i].Checks[j].Evidence[k]
				citation.SourceID = "F" + citation.SourceID
			}
		}
	}
	sources := slices.Concat(own, observations, upstream)
	input := reviewFollowup{Stage: "visual_followup", FormReviews: formReviews}
	if len(forms) > 0 {
		input.Stage = "cross_check"
		input.FormFacts = verifiedFormFacts(forms, upstream)
	}
	for _, source := range sources {
		input.Sources = append(input.Sources, source.Prompt)
	}
	return input, sources
}

// verifiedFormFacts 用途为提取备案表中有已核验出处的共用字段，供报告会话关联对象。
// 参数 forms、sources 为可信的备案表原件及编号后的本轮已验证摘录。
// 返回值 由原文支持的脱敏字段和值，保留原文编号。
func verifiedFormFacts(forms []reviewedDocument, sources []preparedSource) []reviewedFact {
	var docs []Document
	for _, item := range forms {
		docs = append(docs, item.doc)
	}
	fields := collect(docs)[form]
	var facts []reviewedFact
	for _, field := range []string{"object", "system", "unit", "classification_date", "commission_date", "form_filled_date", "level"} {
		for _, value := range fields[field] {
			normalized := strings.Join(strings.Fields(maskPersonalData(value.text)), " ")
			if normalized == "" || len(normalized) > 400 || len(facts) == 32 {
				continue
			}
			i := slices.IndexFunc(sources, func(source preparedSource) bool {
				return source.Ref.Kind != "image" && source.Ref.materialKey() == value.source.materialKey() &&
					source.Ref.Location == value.source.Location &&
					strings.Contains(source.Prompt.Text, normalized)
			})
			if i >= 0 {
				fact := reviewedFact{field, normalized, sources[i].Prompt.ID}
				if !slices.Contains(facts, fact) {
					facts = append(facts, fact)
				}
			}
		}
	}
	return facts
}

// historyItems 用途为将已校验的上轮结论重建成仅引用原会话来源的 JSON。
// 参数 checks、sources 为持久化结论及可用于恢复编号的原会话证据。
// 返回值 适合回传作 assistant 历史的结构化项目。
func historyItems(checks []Result, sources []preparedSource) []aiItem {
	items := make([]aiItem, 0, len(checks))
	for _, check := range checks {
		item := aiItem{RuleID: check.RuleID, Status: check.Status, Message: maskPersonalData(check.Message)}
		for _, evidence := range check.Evidence {
			quote := maskPersonalData(evidence.Quote)
			index := slices.IndexFunc(sources, func(source preparedSource) bool {
				return source.Ref.materialKey() == evidence.materialKey() &&
					source.Ref.Location == evidence.Location && quote != "" && strings.Contains(source.Prompt.Text, quote)
			})
			if index >= 0 {
				item.Evidence = append(item.Evidence, aiCitation{sources[index].Prompt.ID, quote})
			}
		}
		items = append(items, item)
	}
	return items
}

// validateFollowup 用途为核验续审 JSON，只有双方原文都可验证时才采纳跨材料结论。
// 参数 raw、sources 为模型 JSON 和实际原文，cross 标识是否包含备案表对照。
// 返回值 已核对的结果或响应结构错误。
func validateFollowup(raw []byte, sources []preparedSource, cross bool) ([]Result, error) {
	return validateFollowupRules(raw, sources, cross, nil)
}

// validateFollowupRules 用途为在原有续审格式下校验完整批次或分组规则。
// 参数 raw、sources、cross、rules 为回包、证据、跨材料标记和可选规则子集。
// 返回值 已核验规则结论或结构错误。
func validateFollowupRules(raw []byte, sources []preparedSource, cross bool, rules []Rule) ([]Result, error) {
	var response struct{ Comparisons *[]aiItem }
	if json.Unmarshal(raw, &response) != nil || response.Comparisons == nil || (!cross && len(*response.Comparisons) > 0) {
		return nil, modelInvalid
	}
	own := slices.DeleteFunc(slices.Clone(sources), func(item preparedSource) bool { return strings.HasPrefix(item.Prompt.ID, "F") })
	var checks []Result
	var err error
	if rules == nil {
		checks, err = validateAIItems(raw, own, cross)
	} else {
		checks, err = validateScopedItems(raw, own, rules)
	}
	if err != nil {
		return nil, err
	}
	index := make(map[string]preparedSource, len(sources))
	seen := make(map[string]bool)
	for _, source := range sources {
		index[source.Prompt.ID] = source
	}
	for _, item := range *response.Comparisons {
		allowed := HasRule(item.RuleID)
		if rules != nil {
			allowed = slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == item.RuleID })
		}
		if !allowed || seen[item.RuleID] {
			return nil, modelInvalid
		}
		seen[item.RuleID] = true
		comparison, err := checkedComparison(item, index)
		if err != nil {
			return nil, err
		}
		column := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == item.RuleID })
		if column < 0 {
			continue
		}
		if comparison.Status == "fail" || (comparison.Status == "manual" && checks[column].Status != "fail") {
			if checks[column].Status == "fail" {
				comparison = mergeProvenIssues(comparison, checks[column])
			}
			checks[column] = comparison
		}
	}
	return checks, nil
}

// checkedComparison 用途为验证配对依据来自报告与备案表两侧，禁止凭单边证据认定矛盾。
// 参数 item、index 为模型比较及本轮可核验依据。
// 返回值 已核验的比较结论或不支持的状态错误。
func checkedComparison(item aiItem, index map[string]preparedSource) (Result, error) {
	switch item.Status {
	case "match":
		item.Status = "pass"
	case "conflict":
		item.Status = "fail"
	case "unresolved":
		item.Status = "manual"
	default:
		return Result{}, modelInvalid
	}
	result := verifiedAIItem(item, index)
	if result.Status == "manual" {
		return result, nil
	}
	var formRefs, reportRefs []Evidence
	cited := 0
	for _, citation := range item.Evidence {
		source, known := index[citation.SourceID]
		quote := strings.Join(strings.Fields(citation.Quote), " ")
		if !known || quote == "" || !strings.Contains(source.Prompt.Text, quote) ||
			(source.Prompt.RuleID != "" && source.Prompt.RuleID != item.RuleID) {
			continue
		}
		cited++
		if cited > len(result.Evidence) {
			break
		}
		if source.Ref.Kind == "" {
			switch source.Prompt.Category {
			case form:
				formRefs = append(formRefs, source.Ref)
			case report:
				reportRefs = append(reportRefs, source.Ref)
			}
		}
	}
	if !hasSeparateMaterialSides(formRefs, reportRefs) {
		result.Status, result.Message = "manual", invalidEvidenceMessage
	}
	result.CrossMaterial = result.Status == "fail"
	return result, nil
}

// hasSeparateMaterialSides 用途为核实对照确有备案表和定级报告的独立原件依据。
// 参数 formRefs、reportRefs 为两类材料经校验的原文引用。
// 返回值 可从两类材料各取一处不同来源的依据时为真。
func hasSeparateMaterialSides(formRefs, reportRefs []Evidence) bool {
	for _, formRef := range formRefs {
		if slices.ContainsFunc(reportRefs, func(reportRef Evidence) bool {
			return separateMaterialSources(formRef, reportRef)
		}) {
			return true
		}
	}
	return false
}

// preserveInitialChecks 用途为防止续审覆盖已验证的单件缺陷或用无效引用替代有效结论。
// 参数 initial、updated 为同一材料的前后两轮结果，顺序均来自规则目录。
// 返回值 合并后的已核验结果。
func preserveInitialChecks(initial, updated []Result) []Result {
	for _, check := range initial {
		index := slices.IndexFunc(updated, func(item Result) bool { return item.RuleID == check.RuleID })
		if index < 0 {
			continue
		}
		updated[index].findings = mergeReviewFindings(updated[index].findings, check.findings)
		next := updated[index]
		if check.Status != "fail" {
			continue
		}
		if next.Status != "fail" {
			updated[index] = check
			updated[index].findings = next.findings
		} else {
			updated[index] = mergeProvenIssues(next, check)
		}
	}
	return updated
}

// mergeProvenIssues 用途为保留同一规则已确认的多个问题及其真实出处。
// 参数 primary、other 为已确认问题，primary 的证据按原排序优先保留。
// 返回值 合并且去重后的失败结论。
func mergeProvenIssues(primary, other Result) Result {
	primary.findings = mergeReviewFindings(primary.findings, other.findings)
	if other.Message != "" {
		message := other.Message
		if sameIssueMaterialScope(primary.Evidence, other.Evidence) {
			seen := make(map[string]bool)
			for _, line := range strings.Split(primary.Message, "\n") {
				seen[auditIssueTextKey(line)] = true
			}
			var added []string
			for _, line := range strings.Split(other.Message, "\n") {
				line = strings.TrimSpace(line)
				key := auditIssueTextKey(line)
				if line != "" && !seen[key] {
					added = append(added, line)
					seen[key] = true
				}
			}
			message = strings.Join(added, "\n")
		} else if strings.Contains(primary.Message, other.Message) {
			var files []string
			for _, ref := range other.Evidence {
				name := maskPersonalData(ref.FileName)
				if name != "" && !slices.Contains(files, name) {
					files = append(files, name)
				}
			}
			if len(files) != 0 {
				message = strings.Join(files, "、") + "：" + message
			}
		}
		combined := strings.TrimSpace(primary.Message + "\n" + message)
		if utf8.RuneCountInString(combined) <= 1600 {
			primary.Message = combined
		}
	}
	primary.Evidence = slices.Clone(primary.Evidence)
	for _, ref := range other.Evidence {
		if !slices.Contains(primary.Evidence, ref) && len(primary.Evidence) < 16 {
			primary.Evidence = append(primary.Evidence, ref)
		}
	}
	return primary
}

// sameIssueMaterialScope 用途 区分使用不同原件组合的独立问题。
// 参数 first、second 为两项结论各自引用的原件。
// 返回值 两侧引用的附件、归档成员及合订材料范围相同时为真。
func sameIssueMaterialScope(first, second []Evidence) bool {
	scope := make(map[materialKey]bool)
	for _, ref := range first {
		scope[ref.materialKey()] = true
	}
	matched := make(map[materialKey]bool)
	for _, ref := range second {
		key := ref.materialKey()
		if !scope[key] {
			return false
		}
		matched[key] = true
	}
	return len(matched) == len(scope)
}

// hasInvalidReviewEvidence 用途为向现有用量记录报告证据校验问题。
// 参数 checks 为已通过 JSON 结构校验的结论。
// 返回值 至少一项因无效依据需要复核时为真。
func hasInvalidReviewEvidence(checks []Result) bool {
	return slices.ContainsFunc(checks, func(check Result) bool { return check.Message == invalidEvidenceMessage })
}

// runConversationRequest 用途为在任务租约和模型并发限制内执行续审，空白或无效 JSON 最多重试一次。
// 参数 ctx、stage、wire、store、validate 为上下文、阶段、请求、检查点和结果校验。
// 返回值 请求、租约、取消或响应校验错误，终审截断交由规则组拆分处理。
func (d *DeepSeek) runConversationRequest(ctx context.Context, stage string, wire []byte,
	store ReviewCheckpoints, validate func([]byte) (bool, error),
) error {
	callCtx := ctx
	if deadline, ok := ctx.Value(summaryRequestDeadlineKey).(time.Time); ok && stage == SummarizingReview {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	case <-callCtx.Done():
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return modelTimeout
	}
	var err error
	for attempt := range 2 {
		if callCtx.Err() != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return modelTimeout
		}
		if store != nil {
			if err := store.BeforeRequest(ctx); err != nil {
				return err
			}
		}
		_, err = d.complete(withUsageStage(callCtx, stage), wire, validate)
		if callCtx.Err() != nil || attempt == 1 ||
			stage == SummarizingReview && errors.Is(err, modelOutputLimit) {
			return err
		}
		switch {
		case errors.Is(err, modelOutputLimit):
			var marshalErr error
			wire, marshalErr = d.increaseOutputBudget(wire)
			if marshalErr != nil {
				return marshalErr
			}
		case errors.Is(err, modelInvalid):
			continue
		default:
			return err
		}
	}
	return err
}
