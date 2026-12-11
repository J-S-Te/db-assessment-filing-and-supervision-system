package filingaudit

import (
	"slices"
	"strings"
)

// Coverage 记录实际审核的覆盖状态及未完成的核验范围。
type Coverage struct {
	Status           string                 `json:"status"`
	Gaps             []CoverageGap          `json:"gaps,omitempty"`
	RuleExecutions   []RuleExecution        `json:"ruleExecutions,omitempty"`
	Subchecks        []AuditSubcheck        `json:"subchecks,omitempty"`
	ContractGaps     []CoverageGap          `json:"contractGaps,omitempty"`
	ReadGaps         []CoverageGap          `json:"readGaps,omitempty"`
	ActualRead       []string               `json:"actualRead,omitempty"`
	VisionSkipReason string                 `json:"visionSkipReason,omitempty"`
	Quality          *QualityReview         `json:"quality,omitempty"`
	Conclusions      []AuditConclusion      `json:"conclusions"`
	FixedConclusions []AuditConclusion      `json:"fixedConclusions,omitempty"`
	ConclusionDiff   *ConclusionDiff        `json:"conclusionDiff,omitempty"`
	WindowLedger     []WindowReviewCoverage `json:"windowLedger,omitempty"`
}

// RuleExecution 保存规则的实际执行结果，和模型返回成功、业务结论分别计量。
type RuleExecution struct {
	RuleID string `json:"ruleId"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// ruleExecutions 用途 从通过校验的结果和明确缺项生成稳定的规则执行记录。
// 参数 rules 为本次应审规则，checks 为已返回的规则结果。
// 返回值 按规则目录排列的状态，缺结果或流程中断时记录执行失败。
func ruleExecutions(rules []Rule, checks []Result) []RuleExecution {
	byRule := make(map[string]Result, len(checks))
	for _, check := range checks {
		byRule[check.RuleID] = check
	}
	result := make([]RuleExecution, 0, len(rules))
	for _, rule := range rules {
		check := byRule[rule.ID]
		state := "execution_failed"
		hasProof := HasDirectQuote(check.Evidence)
		switch {
		case check.Status == "manual" &&
			(!IsIncompleteRuleMessage(check.Message) || strings.HasPrefix(check.Message, invalidEvidenceMessage)):
			state = "insufficient_evidence"
		case check.Status == "pass" && hasProof:
			state = "checked"
		case check.Status == "fail" && hasProof:
			state = "issue_found"
		case check.Status == "not_applicable" && hasProof:
			state = "not_applicable"
		case check.Status == "pass" || check.Status == "fail" || check.Status == "not_applicable":
			state = "insufficient_evidence"
		}
		result = append(result, RuleExecution{RuleID: rule.ID, Title: rule.Title, Status: state})
	}
	return result
}

// GapKind 是缺口类别的封闭枚举，避免下游靠自由文本分流。
type GapKind string

const (
	GapKindUnreadable       GapKind = "unreadable"        // 原件无法读取
	GapKindNoTextLayer      GapKind = "no_text_layer"     // 扫描页或没有可读文本层
	GapKindVisualUnverified GapKind = "visual_unverified" // 图像或区域未完成视觉核验
	GapKindFieldUnverified  GapKind = "field_unverified"  // 字段无法由本地证据确认
	GapKindModelIncomplete  GapKind = "model_incomplete"  // 模型未完成规则或材料审核
	GapKindBudgetSkipped    GapKind = "budget_skipped"    // 预算耗尽跳过核验
	GapKindExecutionFailed  GapKind = "execution_failed"  // 审核流程异常中断
)

// IsKnownGapKind 用途 判断类别是否属于当前缺口枚举。
// 参数 kind 为待检查的缺口类别。
// 返回值 属于已声明枚举时为真。
func IsKnownGapKind(kind GapKind) bool {
	switch kind {
	case GapKindUnreadable, GapKindNoTextLayer, GapKindVisualUnverified, GapKindFieldUnverified,
		GapKindModelIncomplete, GapKindBudgetSkipped, GapKindExecutionFailed:
		return true
	default:
		return false
	}
}

// CoverageGap 指向未完成核验的原件、区域和原因。
type CoverageGap struct {
	PublicationKey   string  `json:"publicationKey,omitempty"`
	AttachmentID     string  `json:"attachmentId,omitempty"`
	FileName         string  `json:"fileName,omitempty"`
	ScopeID          string  `json:"scopeId,omitempty"`
	Location         string  `json:"location,omitempty"`
	Kind             GapKind `json:"kind,omitempty"`
	Reason           string  `json:"reason"`
	VisualRecheck    string  `json:"visualRecheck,omitempty"`
	SubcheckRuleID   string  `json:"subcheckRuleId,omitempty"`
	SubcheckKey      string  `json:"subcheckKey,omitempty"`
	SubcheckScopeKey string  `json:"subcheckScopeKey,omitempty"`
	visualRule       string
	visualRegion     string
}

// Add 用途 在发现未完成的核验时记录问题并降低覆盖状态。
// 参数 doc 为可选的来源文档，location、reason 为范围和原因。
// 返回值 无。
func (coverage *Coverage) Add(doc Document, location, reason string) {
	coverage.addKind("", doc, location, reason, "", "")
}

// AddKind 用途 记录带固定类别的未完成核验，供下游按类别分流。
// 参数 kind 为缺口类别，doc 为可选来源文档，location、reason 为范围和原因。
// 返回值 无。
func (coverage *Coverage) AddKind(kind GapKind, doc Document, location, reason string) {
	coverage.addKind(kind, doc, location, reason, "", "")
}

// add 用途为记录某个已知规则和裁切版本的图像缺口，或普通材料缺口。
// 参数 doc、location、reason 为原件定位和原因，rule、region 为可选图像规则及版本。
// 返回值 无。
func (coverage *Coverage) add(doc Document, location, reason, rule, region string) {
	coverage.addKind("", doc, location, reason, rule, region)
}

// addKind 用途 在记录缺口时同时保留来源、类别和可选图像规则及裁切版本。
// 参数 kind 为缺口类别，doc、location、reason 为原件定位和原因，rule、region 为图像规则及版本。
// 返回值 无。
func (coverage *Coverage) addKind(kind GapKind, doc Document, location, reason, rule, region string) {
	gap := CoverageGap{Kind: kind, AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: location, Reason: reason, visualRule: rule, visualRegion: region}
	if reason == approvedImageCoverageReason {
		gap.VisualRecheck = "unsupported"
		if rule == "assets" && region != "" {
			gap.VisualRecheck = "topology"
		}
	}
	coverage.recordGap(gap)
}

// recordGap 用途 保存可公开的覆盖缺口，保留同文不同字段或材料范围。
// 参数 gap 为原件、展示原因及可选的字段回执标识。
// 返回值 无。更新覆盖状态，重复记录只保留一次。
func (coverage *Coverage) recordGap(gap CoverageGap) {
	// 未知类别统一降为未分类，避免拼写错误随结果流出。
	if gap.Kind != "" && !IsKnownGapKind(gap.Kind) {
		gap.Kind = ""
	}
	coverage.Status = "partial"
	gap.FileName = maskPersonalData(gap.FileName)
	gap.Location = maskPersonalData(gap.Location)
	gap.Reason = maskPersonalData(gap.Reason)
	if !slices.Contains(coverage.Gaps, gap) {
		coverage.Gaps = append(coverage.Gaps, gap)
	}
}

// AuditCoverage 用途 根据原件范围、实际逐份处理状态和最终依据记录遗漏。
// 参数 docs、batch、checks 为原件、模型处理结果与最终核验结果，finished 表示模型完成终审。
// 返回值 可供人工定位未覆盖范围的批次覆盖记录。
func AuditCoverage(docs []Document, batch BatchResult, checks []Result, finished bool) *Coverage {
	plan := batch.SubcheckPlan
	if plan == nil {
		plan = PlanAuditSubchecks(docs, Unit{})
		plan = append(plan, PlanInterconnectionSubchecks(docs, batch.TopologyObservations)...)
	}
	coverage := &Coverage{Status: "complete", RuleExecutions: ruleExecutions(catalog, checks),
		Subchecks:    publishGradeCoverage(resolveAuditSubchecks(plan, checks), batch.GradeSubchecks, docs),
		WindowLedger: slices.Clone(batch.WindowLedger)}
	coverage.ActualRead = slices.Clone(batch.ActualRead)
	coverage.Quality = batch.Quality
	recordRequiredReadGaps(coverage, plan, batch.ActualRead)
	if batch.Coverage != nil {
		coverage.Status, coverage.Gaps = batch.Coverage.Status, slices.Clone(batch.Coverage.Gaps)
		coverage.VisionSkipReason = batch.Coverage.VisionSkipReason
		coverage.Subchecks = append(coverage.Subchecks, batch.Coverage.Subchecks...)
	}
	coverage.Subchecks = append(coverage.Subchecks, subsystemRowCoverage(docs, checks)...)
	coverage.Subchecks = coalesceCheckedInterconnection(coverage.Subchecks)
	recordRuleContractGaps(coverage, plan, docs)
	coalesceSemanticDateCoverage(coverage, docs)
	recordRequiredFieldGaps(coverage)
	removeSemanticPassedFieldPlaceholders(coverage)
	removeSettledFieldPlaceholders(coverage)
	recordWindowDutyGaps(coverage, coverage.WindowLedger)
	if !finished {
		if batch.comparisonFinished {
			coverage.AddKind(GapKindModelIncomplete, Document{}, "汇总终审", "部分模型终审规则未完成")
		} else {
			coverage.AddKind(GapKindModelIncomplete, Document{}, "跨材料比对", "未完成所有模型跨材料核验")
		}
	}
	missing := slices.ContainsFunc(coverage.RuleExecutions, func(rule RuleExecution) bool {
		return rule.Status == "execution_failed"
	})
	if missing || len(checks) != len(catalog) || slices.ContainsFunc(checks, func(check Result) bool {
		return check.Status == "manual" && IsIncompleteRuleMessage(check.Message)
	}) {
		coverage.AddKind(GapKindModelIncomplete, Document{}, "审核规则", "部分规则缺少经核验的结论")
	}
	for _, doc := range docs {
		if IsSupplementalMaterial(doc.Kind) || (doc.Kind != form && doc.Kind != report && doc.UnreadableReason == "") {
			continue
		}
		recordMaterialCoverage(coverage, doc, batch, checks)
		if !settleTargetVisionCoverage(coverage, doc) {
			consolidateTopologyTextAttention(coverage, doc)
		}
	}
	return coverage
}

// RecordUnexecutedModelRules 用途 把技术缺项写入最终覆盖，独立于原件确定性缺陷。
// 参数 coverage 为发布覆盖，missing 为模型未能交付有效结论的规则。
// 返回值 无。更新各规则执行状态并记录标题。
func RecordUnexecutedModelRules(coverage *Coverage, missing []Rule) {
	if len(missing) == 0 {
		return
	}
	titles := make([]string, 0, len(missing))
	keys := make(map[string]bool, len(missing))
	for _, rule := range missing {
		keys[rule.ID] = true
		titles = append(titles, rule.Title)
	}
	for i, entry := range coverage.RuleExecutions {
		if keys[entry.RuleID] {
			coverage.RuleExecutions[i].Status = "execution_failed"
		}
	}
	coverage.AddKind(GapKindModelIncomplete, Document{}, "审核规则", "AI 未完成规则核验："+strings.Join(titles, "、"))
}

// recordMaterialCoverage 用途 保留各独立原件无法解析、未审及视觉核验不足的位置。
// 参数 coverage、doc、batch、checks 为覆盖记录、原件、逐件过程及终审结论。
// 返回值 无。
func recordMaterialCoverage(coverage *Coverage, doc Document, batch BatchResult, checks []Result) {
	for _, gap := range doc.VisualGaps {
		coverage.AddKind(GapKindVisualUnverified, doc, gap.Location, gap.Reason)
	}
	if doc.UnreadableReason != "" {
		coverage.AddKind(GapKindUnreadable, doc, "", doc.UnreadableReason)
		if len(doc.Lines) == 0 && len(doc.Images) == 0 {
			return
		}
	}
	pdf := strings.HasSuffix(strings.ToLower(doc.FileName), ".pdf")
	if slices.ContainsFunc(doc.Lines, func(line Line) bool { return strings.TrimSpace(line.Text) != "" }) {
		recordDocumentReviewCoverage(coverage, doc, batch.Materials)
	} else if doc.UnreadableReason == "" && (!pdf || len(doc.Lines) == 0) {
		coverage.AddKind(GapKindUnreadable, doc, "", "未取得可读取的原件正文")
	}
	if pdf {
		recordPDFVisualCoverage(coverage, doc, checks)
	}
	certificateRegions := make(map[string]bool)
	for _, image := range doc.Images {
		if filingCertificateVisualTarget(image) {
			certificateRegions[image.Location] = filingCertificateVisualNotApplicable(doc, image)
		}
	}
	for _, check := range checks {
		for _, ref := range check.Evidence {
			if ref.materialKey() != doc.materialKey() || ref.Kind != "image_location" ||
				hasVisualEvidence(doc, ref.Location, check.RuleID, checks) {
				continue
			}
			if _, approved := certificateRegions[ref.Location]; check.RuleID == "filing_certificate" && approved {
				// 批准区域的待核状态从当前实选技术生成，避免历史局部读数重复登记。
				continue
			}
			if doc.Kind == report && check.RuleID == "assets" && hasApprovedTopologyAt(doc, ref.Location) {
				// 已批准区域自己的缺口包含可操作坐标，来源图像的定位不再重复记一次。
				continue
			}
			if check.RuleID == "assets" && topologyTextGapRepresented(coverage, doc, ref.Location) {
				continue
			}
			coverage.addKind(GapKindVisualUnverified, doc, ref.Location, missingImageCoverageReason(doc, ref.Location, check.RuleID),
				check.RuleID, ref.VisualRegionID)
		}
	}
	for _, image := range doc.Images {
		if !image.Approved || filingCertificateVisualTarget(image) && certificateRegions[image.Location] ||
			hasApprovedImageEvidence(doc, image, checks) {
			continue
		}
		region := ""
		if isReportTopology(doc, image) {
			region = visualRegionID(image)
		}
		coverage.addKind(GapKindVisualUnverified, doc, image.Location, approvedImageCoverageReason, image.RuleID, region)
	}
}

// topologyTextGapRepresented 用途 避免已核图中文字重复生成通用待核；真正的视觉职责由报告专属子项承接。
// 参数 coverage、doc、location 为同一批次、同一报告和图像位置。
// 返回值 只有当前图已通过文字核对且仍有本报告的拓扑范围待核时为真。
func topologyTextGapRepresented(coverage *Coverage, doc Document, location string) bool {
	return slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.Key == topologyOCRCheck && item.Status == "checked" &&
			slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() && ref.Location == location && isTopologyOCRHint(ref)
			})
	}) && slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.SubcheckKey == "report_topology_scope" && gap.SubcheckScopeKey == fieldSubcheckScope(doc, "")
	})
}

const (
	approvedImageCoverageReason = "该处批准的图像区域缺少可复核的结论"
	unapprovedTopologyReason    = "当前原件缺少已批准的视觉核验区域，设备连线和网络边界待核实"
)

// missingImageCoverageReason 用途 区分拓扑文字已读和设备连线尚未接受图文核验的原因。
// 参数 doc、location、rule 分别为原件、原图位置和相关规则。
// 返回值 与该原图实际可用核验范围一致的缺口说明。
func missingImageCoverageReason(doc Document, location, rule string) string {
	if doc.Kind != report || rule != "assets" || slices.ContainsFunc(doc.Images, func(image Image) bool {
		return image.Approved && image.RuleID == rule && image.Location == location && !isReportTopology(doc, image)
	}) {
		return "此处图像仍需核验，原图位置可供人工查阅"
	}
	if slices.ContainsFunc(doc.LocalTopologyText, func(text TopologyText) bool {
		return text.Location == location && strings.TrimSpace(text.Text) != ""
	}) {
		return "本机已提取拓扑图文字。" + unapprovedTopologyReason
	}
	return unapprovedTopologyReason
}

// hasApprovedTopologyAt 用途为查找原图位置或其中显式标出的当前批准拓扑裁切。
// 参数 doc、location 分别为原件和待核位置。
// 返回值 该原图位置有当前批准拓扑区域时为真。
func hasApprovedTopologyAt(doc Document, location string) bool {
	if slices.ContainsFunc(doc.Images, func(image Image) bool {
		return image.Approved && isReportTopology(doc, image) && visualLocationIncludes(location, image.Location)
	}) {
		return true
	}
	// 动态目标图是本次已授权并已脱敏的内嵌拓扑图，与静态批准区域同等有效。
	return slices.ContainsFunc(doc.TargetImages, func(image Image) bool {
		return image.Topology && visualLocationIncludes(location, image.Location)
	})
}

// recordDocumentReviewCoverage 用途 留存正文可读但模型尚未核定的材料。
// 参数 coverage、doc、reviews 为批次覆盖记录、已读原件及逐份审核结果。
// 返回值 无，有未核范围时记入覆盖缺口。
func recordDocumentReviewCoverage(coverage *Coverage, doc Document, reviews []MaterialReview) {
	index := slices.IndexFunc(reviews, func(review MaterialReview) bool {
		return (materialKey{review.AttachmentID, review.FileName, review.ScopeID}) == doc.materialKey()
	})
	if index < 0 {
		coverage.AddKind(GapKindModelIncomplete, doc, "", "该份材料未完成模型审核")
	} else if review := reviews[index]; review.Status != "reviewed" {
		reason := review.FailureReason
		if reason == "" {
			reason = "该份材料未完成模型审核"
		}
		coverage.AddKind(GapKindModelIncomplete, doc, "", reason)
	}
}

// recordPDFVisualCoverage 用途 按物理页保留扫描正文、签章和图表仍未核实的区域。
// 参数 coverage、doc、checks 分别为覆盖记录、已读取物理页的 PDF 和已验证依据。
// 返回值 无，确认的覆盖缺口包含所在页。
func recordPDFVisualCoverage(coverage *Coverage, doc Document, checks []Result) {
	for _, line := range doc.Lines {
		if strings.TrimSpace(line.Text) == "" {
			coverage.AddKind(GapKindNoTextLayer, doc, line.Location, "该页无可读取文字，局部图像无法覆盖整个扫描页")
			continue
		}
		for _, hint := range pageVisualHints {
			if slices.ContainsFunc(hint.words, func(word string) bool { return strings.Contains(line.Text, word) }) &&
				!hasVisualEvidence(doc, line.Location, hint.rule, checks) {
				if hint.rule != "assets" || !hasApprovedTopologyAt(doc, line.Location) {
					coverage.addKind(GapKindVisualUnverified, doc, line.Location, hint.reason, hint.rule, "")
				}
			}
		}
	}
}

var pageVisualHints = [...]struct {
	rule, reason string
	words        []string
}{
	{"seals", "该页的签章缺少图像核验依据", []string{"签字", "签名", "盖章", "签章"}},
	{"assets", "该页的拓扑图缺少图像核验依据", []string{"拓扑图"}},
	{"protection_level", "该页的矩阵选格缺少图像核验依据", []string{"保护等级矩阵"}},
}

// hasVisualEvidence 用途为检查最终结论是否有来自该位置的可用图像观察。
// 参数 doc、location、rule、checks 为原件、位置、核验规则和最终结论。
// 返回值 有同原件、同规则的该处实际观察时为真。
func hasVisualEvidence(doc Document, location, rule string, checks []Result) bool {
	return hasVisualEvidenceMatching(doc, rule, checks, func(ref Evidence) bool {
		return visualLocationIncludes(location, ref.Location) && currentVisualRegion(doc, rule, ref)
	})
}

// hasApprovedImageEvidence 用途为按精准裁切坐标及版本检查一个已批准区域。
// 参数 doc、image、checks 为该区域所属原件、当前裁切及已验证的审核结论。
// 返回值 现行批准区域已取得有效视觉观察时为真。
func hasApprovedImageEvidence(doc Document, image Image, checks []Result) bool {
	return hasVisualEvidenceMatching(doc, image.RuleID, checks, func(ref Evidence) bool {
		if ref.Location != image.Location {
			return false
		}
		if filingCertificateVisualTarget(image) {
			return ref.VisualRegionID != "" && ref.VisualRegionID == visualRegionID(image)
		}
		if !isReportTopology(doc, image) {
			return true
		}
		if ref.VisualRegionID != "" {
			return ref.VisualRegionID == visualRegionID(image)
		}
		return currentVisualRegion(doc, image.RuleID, ref)
	})
}

// hasVisualEvidenceMatching 用途为统一视觉观察的材料、审核规则和内容门禁。
// 参数 doc、rule、checks 为来源、规则和当前结论，matches 核对目标图像区域及版本。
// 返回值 至少有一条具有完整观察的来源符合指定区域时为真。
func hasVisualEvidenceMatching(doc Document, rule string, checks []Result, matches func(Evidence) bool) bool {
	if doc.AttachmentID == "" {
		return false
	}
	for _, check := range checks {
		if check.RuleID != rule {
			continue
		}
		if slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.materialKey() == doc.materialKey() &&
				ref.Kind == "image" && strings.TrimSpace(ref.Quote) != "" && matches(ref)
		}) {
			return true
		}
	}
	return false
}

// currentVisualRegion 用途为验证观察仍来自此版本的当前批准拓扑裁切。
// 参数 doc、rule、ref 为当前原件、审核规则及已有出处。
// 返回值 带摘要出处必须命中当前裁切，旧出处要求同坐标没有其他裁切版本。
func currentVisualRegion(doc Document, rule string, ref Evidence) bool {
	if doc.Kind != report || rule != "assets" {
		return true
	}
	if ref.VisualRegionID != "" && slices.ContainsFunc(doc.TargetImages, func(image Image) bool {
		return isReportTopology(doc, image) && image.Location == ref.Location &&
			visualRegionID(image) == ref.VisualRegionID
	}) {
		return true
	}
	var versions []string
	otherAssetRegion := false
	for _, image := range doc.Images {
		if !image.Approved || image.RuleID != rule || image.Location != ref.Location {
			continue
		}
		if !isReportTopology(doc, image) {
			otherAssetRegion = true
			continue
		}
		version := visualRegionID(image)
		if !slices.Contains(versions, version) {
			versions = append(versions, version)
		}
	}
	if ref.VisualRegionID == "" {
		return !otherAssetRegion && len(versions) < 2
	}
	return slices.Contains(versions, ref.VisualRegionID)
}

// visualLocationIncludes 用途为区分精准图像位置、显式子区域和仅字符前缀相同的位置。
// 参数 location、candidate 为待核位置及实际原件出处。
// 返回值 实际出处位于同处或其显式子区域时为真。
func visualLocationIncludes(location, candidate string) bool {
	return location != "" && (candidate == location || strings.HasPrefix(candidate, location+" · "))
}
