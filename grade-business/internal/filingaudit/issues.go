package filingaudit

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Issue 是可逐条定位、确认或驳回的一项审核记录。
type Issue struct {
	PublicationKey   string `json:"publicationKey,omitempty"`
	publicationScope string
	OccurrenceKey    string                `json:"occurrenceKey,omitempty"`
	CheckKey         string                `json:"checkKey,omitempty"`
	FindingType      string                `json:"findingType,omitempty"`
	Expected         string                `json:"expected,omitempty"`
	Actual           string                `json:"actual,omitempty"`
	Wrong            string                `json:"wrong,omitempty"`
	Correct          string                `json:"correct,omitempty"`
	TerminalFinding  bool                  `json:"terminalFinding,omitempty"`
	ID               string                `json:"issueId"`
	RuleID           string                `json:"ruleId,omitempty"`
	Code             string                `json:"code,omitempty"`
	Field            string                `json:"field,omitempty"`
	Subject          string                `json:"subject,omitempty"`
	Place            string                `json:"place,omitempty"`
	Kind             string                `json:"kind"`
	Status           string                `json:"status"`
	Message          string                `json:"message"`
	Source           string                `json:"source"`
	Evidence         []Evidence            `json:"evidence,omitempty"`
	ReviewLocations  []IssueReviewLocation `json:"reviewLocations,omitempty"`
}

var issueNumber = regexp.MustCompile(`^(?:[0-9]+[、.)．]|[（(][0-9]+[）)])\s*`)
var issueCode = regexp.MustCompile(`\bR(?:0[1-9]|1[0-4])\b`)
var issueStatusPrefix = regexp.MustCompile(`^(?:【(?:明确缺陷|前后不一致|待核实|待比对)】\s*|(?:待核实|需人工核实)[：:]\s*)+`)
var issueStatusSuffix = regexp.MustCompile(`[，,。\s]+(?:待核实|待确认|需人工核实)[。\s]*$`)

// auditIssueTextKey 用途 将编号、核实标签和等义标点归一为同条问题的比对键。
// 参数 text 为同一审核规则中的问题说明。
// 返回值 保留具体问题及位置的文本指纹。
func auditIssueTextKey(text string) string {
	text = issueNumber.ReplaceAllString(strings.TrimSpace(text), "")
	text = issueStatusPrefix.ReplaceAllString(text, "")
	text = issueStatusSuffix.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "数据管理责任单位或部门", "数据管理责任单位部门")
	return comparable(text)
}

// AuditIssues 用途 从完成证据核验的规则结论和覆盖缺口生成可复核的问题记录。
// 参数 checks、coverage 为任务最后保存的规则结果和核验范围。
// 返回值 按规则与原件顺序排列的问题，可用且无问题时返回空数组。
func AuditIssues(checks []Result, coverage *Coverage) []Issue {
	issues := make([]Issue, 0)
	seen := make(map[string]Issue)
	appendIssue := func(issue Issue) {
		if isGenericSummaryIssue(issue) {
			return
		}
		if unitSelectionNeedsProof(issue) {
			issue.Kind, issue.Status = "pending", "pending"
		}
		switch {
		case validIssueIdentifier(issue.ID):
			// 已持久化的问题快照保留原标识，避免复核时因脱敏或措辞变化换 ID。
		case issue.TerminalFinding:
			issue.ID, _ = fingerprint(issue.ID, issue.Kind, issue.Status)
		default:
			issue = IdentifyIssue(issue)
		}
		issue = identifyIssueOccurrence(issue)
		for prior, exists := seen[issue.ID]; exists; prior, exists = seen[issue.ID] {
			if same, known := keyedIssueMatch(prior, issue); known && !same &&
				prior.OccurrenceKey != issue.OccurrenceKey {
				issue.ID, _ = fingerprint(issue.ID, issue.OccurrenceKey)
				continue
			}
			switch {
			case !sameIssueEvidenceLocations(prior.Evidence, issue.Evidence):
				issue.ID = versionedIssueID(issue)
			case !sameTypedIssueEvidence(prior.Evidence, issue.Evidence, false):
				issue.ID = typedEvidenceIssueID(issue)
			case !sameTypedIssueEvidence(prior.Evidence, issue.Evidence, true):
				issue.ID = wordAnchorIssueID(issue)
			default:
				// 有精确格位的重复发现应补齐旧引用，避免粗略位置继续吸收其他格位。
				evidence := mergeAuditIssueCitations(prior.Evidence, issue.Evidence, false)
				locations := mergeIssueReviewLocations(prior.ReviewLocations, issue.ReviewLocations)
				if !slices.Equal(evidence, prior.Evidence) || !slices.Equal(locations, prior.ReviewLocations) {
					prior.Evidence, prior.ReviewLocations = evidence, locations
					seen[prior.ID] = prior
					if position := slices.IndexFunc(issues, func(item Issue) bool {
						return item.ID == prior.ID
					}); position >= 0 {
						issues[position] = RedactIssue(prior)
					}
				}
				return
			}
		}
		seen[issue.ID] = issue
		issues = append(issues, RedactIssue(issue))
	}
	for _, check := range checks {
		for _, issue := range issuesForCheck(check) {
			if representedDateIssue(issue, coverage) || representedTopologyTextIssue(issue, coverage) {
				continue
			}
			// 归属约定先于标识生成，避免改挂后历史复核对不上。
			appendIssue(NormalizeIssueAttribution(issue))
		}
	}
	issues = coalesceConfirmedTopologyIssues(issues, seen)
	issues = preferConfirmedIssues(issues, seen)
	issues = coalesceInterconnectionIssues(issues, coverage)
	if coverage != nil {
		for _, gap := range coverage.Gaps {
			if topologyGapRepresented(gap, coverage.Gaps, issues) {
				continue
			}
			issue := Issue{publicationScope: gap.SubcheckScopeKey, Kind: "coverage", Status: "pending", Source: "coverage", Message: gap.Reason}
			if gap.SubcheckRuleID != "" && gap.SubcheckKey != "" {
				issue.RuleID, issue.CheckKey = gap.SubcheckRuleID, gap.SubcheckKey
				issue.Place = gap.Location
			}
			if gap.AttachmentID != "" {
				issue.Evidence = []Evidence{coverageGapEvidence(gap, coverage.Subchecks)}
			}
			appendIssue(issue)
		}
	}
	return consolidateAuditIssues(issues, nil, true)
}

// coverageGapEvidence 用途 为覆盖待核复用同一字段和原件位置已保存的导航证据。
// 参数 gap、subchecks 为已发布的缺口和当批子项回执。
// 返回值 该处实际摘录与结构坐标，缺少摘录时保留原覆盖范围。
func coverageGapEvidence(gap CoverageGap, subchecks []AuditSubcheck) Evidence {
	target := Evidence{AttachmentID: gap.AttachmentID, FileName: gap.FileName,
		ScopeID: gap.ScopeID, Location: gap.Location, VisualRegionID: gap.visualRegion}
	if gap.SubcheckScopeKey == "" || target.VisualRegionID != "" || !hasPhysicalReviewLocation(target) {
		return target
	}
	for _, check := range subchecks {
		if check.RuleID != gap.SubcheckRuleID || check.Key != gap.SubcheckKey || check.ScopeKey != gap.SubcheckScopeKey {
			continue
		}
		for _, ref := range check.Evidence {
			if ref.materialKey() == target.materialKey() && ref.Location == target.Location && ref.Quote != "" {
				return ref
			}
		}
	}
	return target
}

// validIssueIdentifier 用途 判断问题标识是否为已发布的 64 位十六进制摘要。
// 参数 id 为待检查的问题标识。
// 返回值 长度和小写十六进制字符均符合时为真。
func validIssueIdentifier(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, ch := range id {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// AttachIssueSnapshots 用途 把已发布的规则级问题写入结果快照，供历史批次直接复核。
// 参数 checks 为规则结果，issues 为已归并、已脱敏的发布问题。
// 返回值 无；覆盖缺口等无规则归属的问题不进入快照。
func AttachIssueSnapshots(checks []Result, issues []Issue) {
	byRule := make(map[string][]Issue)
	for _, issue := range issues {
		if issue.RuleID == "" || !validIssueIdentifier(issue.ID) {
			continue
		}
		byRule[issue.RuleID] = append(byRule[issue.RuleID], RedactIssue(issue))
	}
	for index := range checks {
		checks[index].Issues = byRule[checks[index].RuleID]
	}
}

type topologyIssueOccurrence struct {
	field, subject, place, kind string
	material                    materialKey
}

// coalesceConfirmedTopologyIssues 用途 合并本批次同一拓扑问题的不同表述。
// 参数 issues 为展示记录，originals 为原始问题及其引文。
// 返回值 保留首条问题的兼容标识和各阶段不同引文的去重结果。
func coalesceConfirmedTopologyIssues(issues []Issue, originals map[string]Issue) []Issue {
	positions := make(map[topologyIssueOccurrence][]int)
	merged := issues[:0]
	for _, display := range issues {
		issue := originals[display.ID]
		key, eligible := topologyIssueOccurrenceOf(issue)
		if !eligible {
			merged = append(merged, display)
			continue
		}
		priorPositions := positions[key]
		match := slices.IndexFunc(priorPositions, func(position int) bool {
			return sameTypedIssueEvidence(originals[merged[position].ID].Evidence, issue.Evidence, true)
		})
		if match < 0 {
			positions[key] = append(priorPositions, len(merged))
			merged = append(merged, display)
			continue
		}
		position := priorPositions[match]
		prior := originals[merged[position].ID]
		prior.Evidence = appendUniqueTopologyEvidence(slices.Clone(prior.Evidence), issue.Evidence...)
		originals[prior.ID] = prior
		merged[position] = RedactIssue(prior)
	}
	return merged
}

// topologyIssueOccurrenceOf 用途 识别有设备、位置及同份原件双侧证据的拓扑问题。
// 参数 issue 为未经脱敏且已核验的结构化问题。
// 返回值 用于匹配重复发生的业务键，以及是否具备明确归属。
func topologyIssueOccurrenceOf(issue Issue) (topologyIssueOccurrence, bool) {
	if issue.TerminalFinding || issue.RuleID != "assets" || issue.Code != "R02" || issue.Status != "confirmed" ||
		len(issue.Evidence) < 2 {
		return topologyIssueOccurrence{}, false
	}
	switch issue.Field {
	case "topology_asset_identity", "topology_asset_count", "topology_asset_location":
	default:
		return topologyIssueOccurrence{}, false
	}
	subject, place := normalizeIssuePosition(issue.Subject), normalizeIssuePosition(issue.Place)
	if subject == "" || place == "" {
		return topologyIssueOccurrence{}, false
	}
	material := issue.Evidence[0].materialKey()
	hasText, hasImage := false, false
	for _, ref := range issue.Evidence {
		if ref.materialKey() != material || ref.AttachmentID == "" ||
			strings.TrimSpace(ref.Location) == "" || strings.TrimSpace(ref.Quote) == "" {
			return topologyIssueOccurrence{}, false
		}
		switch {
		case ref.Kind == "":
			hasText = true
		case topologyImageObservation(ref):
			hasImage = true
		default:
			return topologyIssueOccurrence{}, false
		}
	}
	return topologyIssueOccurrence{issue.Field, subject, place, issue.Kind, material}, hasText && hasImage
}

// preferConfirmedIssues 用途 保留证据唯一对应的明确缺陷并沿用旧待核标识。
// 参数 issues 为已脱敏的事项，originals 为按原标识索引的匹配依据。
// 返回值 仍待核及已确定的事项，存在多种归属时保留原记录。
func preferConfirmedIssues(issues []Issue, originals map[string]Issue) []Issue {
	matches := make(map[int]int)
	confirmedMatches := make(map[int]int)
	for i, issue := range issues {
		if issue.Status != "pending" {
			continue
		}
		for j, candidate := range issues {
			if candidate.Status != "confirmed" ||
				!sameLocatedIssue(originals[issue.ID], originals[candidate.ID]) {
				continue
			}
			if _, exists := matches[i]; exists {
				matches[i] = -1
			} else {
				matches[i] = j
			}
			confirmedMatches[j]++
		}
	}
	replaced := make(map[string]bool)
	for i, j := range matches {
		if j < 0 || confirmedMatches[j] != 1 {
			continue
		}
		confirmed := issues[j]
		replaced[confirmed.ID] = true
		issues[i] = mergeTerminalIssue(issues[i], confirmed, true)
	}
	return slices.DeleteFunc(issues, func(issue Issue) bool { return replaced[issue.ID] })
}

// sameLocatedIssue 用途 判断待核与确认记录是否指向同一明确的原件问题。
// 参数 pending、confirmed 为未脱敏的待核及已确认记录。
// 返回值 规则、检查点、字段、对象和原件实际坐标相容时为真。
func sameLocatedIssue(pending, confirmed Issue) bool {
	subject := normalizeIssuePosition(pending.Subject)
	place := normalizeIssuePosition(pending.Place)
	if pending.TerminalFinding || confirmed.TerminalFinding || pending.RuleID == "" ||
		pending.RuleID != confirmed.RuleID || pending.Code != confirmed.Code ||
		!compatibleIssueLabel(pending.CheckKey, confirmed.CheckKey) ||
		pending.Field == "" || pending.Field != confirmed.Field || subject == "" ||
		subject != normalizeIssuePosition(confirmed.Subject) || place == "" ||
		place != normalizeIssuePosition(confirmed.Place) || len(pending.Evidence) == 0 {
		return false
	}
	if !compatibleIssueLabel(pending.FindingType, confirmed.FindingType) ||
		!compatibleIssueLabel(cmp.Or(pending.Actual, pending.Wrong), cmp.Or(confirmed.Actual, confirmed.Wrong)) ||
		!compatibleIssueLabel(cmp.Or(pending.Expected, pending.Correct), cmp.Or(confirmed.Expected, confirmed.Correct)) {
		return false
	}
	// 确认跨材料差异可能比旧待核记录多一侧引文，已有的位置和证据类型都须一致。
	return issueEvidenceMatches(pending.Evidence, confirmed.Evidence, false)
}

// sameTypedIssueEvidence 用途 判断两组引文是否对应相同原件位置和证据类型。
// 参数 first、second 为候选引文，matchWord 表示两侧已知的 Word 坐标也须吻合。
// 返回值 两侧各处证据都有对应引用时为真。
func sameTypedIssueEvidence(first, second []Evidence, matchWord bool) bool {
	allMatched := func(refs, candidates []Evidence) bool {
		for _, ref := range refs {
			anchor := typedIssueAnchor(ref)
			matched := slices.ContainsFunc(candidates, func(candidate Evidence) bool {
				return typedIssueAnchor(candidate) == anchor &&
					(!matchWord || compatibleIssueWordAnchor(ref.WordAnchor, candidate.WordAnchor) &&
						compatibleIssuePDFAnchor(ref.PDFAnchor, candidate.PDFAnchor))
			})
			if !matched {
				return false
			}
		}
		return true
	}
	return allMatched(first, second) && allMatched(second, first)
}

type issueEvidenceAnchor struct {
	material materialKey
	location string
	kind     string
	region   string
}

// typedIssueAnchor 用途 取出引文中和原件位置相关的稳定字段。
// 参数 ref 为已关联实际原件的引用。
// 返回值 包含原件范围、位置和证据类型的可比较值。
func typedIssueAnchor(ref Evidence) issueEvidenceAnchor {
	return issueEvidenceAnchor{ref.materialKey(), normalizeIssuePosition(ref.Location), ref.Kind, ref.VisualRegionID}
}

// typedEvidenceIssueID 用途 旧标识冲突时为第二种证据类型生成稳定标识。
// 参数 issue 为持有兼容标识的事项。
// 返回值 带证据类型区分的标识。
func typedEvidenceIssueID(issue Issue) string {
	parts := []string{issue.ID, "evidence_kind"}
	for _, ref := range issue.Evidence {
		parts = append(parts, ref.Kind)
	}
	return usageDigest([]byte(strings.Join(parts, "\x00")))
}

// wordAnchorIssueID 用途 为同一旧标识下 Word 或 PDF 实际位置不同的问题生成独立标识。
// 参数 issue 为具有旧标识和实际 Word 引文坐标的后续问题。
// 返回值 固定原件和坐标组合下可重复生成的独立摘要。
func wordAnchorIssueID(issue Issue) string {
	proofs := make([]string, 0, len(issue.Evidence))
	for _, ref := range issue.Evidence {
		proof, _ := fingerprint(ref.AttachmentID, ref.FileName, ref.ScopeID, ref.Location,
			ref.Kind, ref.VisualRegionID, ref.WordAnchor, ref.PDFAnchor)
		proofs = append(proofs, proof)
	}
	slices.Sort(proofs)
	id, _ := fingerprint(issue.ID, "word_anchor", slices.Compact(proofs))
	return id
}

// normalizeIssuePosition 用途 统一描述中的空白并保留有定位含义的标点。
// 参数 value 为原件位置或实际审核对象。
// 返回值 保留原编号和对象内容的可比较值。
func normalizeIssuePosition(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// versionedIssueID 用途为区分旧标识相同且涉及不同图像版本的待核记录。
// 参数 issue 为已经生成兼容标识的事项。
// 返回值 进一步区分图像版本的稳定记录标识。
func versionedIssueID(issue Issue) string {
	parts := []string{issue.ID, "visual"}
	for _, ref := range issue.Evidence {
		parts = append(parts, ref.VisualRegionID)
	}
	return usageDigest([]byte(strings.Join(parts, "\x00")))
}

// topologyGapRepresented 用途为保留同一具体拓扑检查的已有事项标识，避免再生成覆盖待办。
// 参数 gap、gaps 为本条及同一批待核区域，issues 是规则已经产生的待办。
// 返回值 规则待办和覆盖缺口可由同一原图和同一种操作修复时为真。
func topologyGapRepresented(gap CoverageGap, gaps []CoverageGap, issues []Issue) bool {
	if gap.visualRule != "assets" || gap.AttachmentID == "" || gap.Location == "" {
		return false
	}
	for _, issue := range issues {
		ref, repair := topologyIssueRepair(issue)
		if repair == "" || !sameTopologyGapLocation(gap, ref) {
			continue
		}
		if repair == "approval" && strings.HasSuffix(gap.Reason, unapprovedTopologyReason) {
			return true
		}
		if repair != "inspection" || gap.Reason != approvedImageCoverageReason {
			continue
		}
		if ref.VisualRegionID != "" && ref.VisualRegionID == gap.visualRegion {
			return true
		}
		if ref.VisualRegionID == "" && !slices.ContainsFunc(gaps, func(other CoverageGap) bool {
			return other.visualRule == gap.visualRule && sameTopologyGapLocation(other, ref) &&
				other.visualRegion != gap.visualRegion
		}) {
			return true
		}
	}
	return false
}

// topologyIssueRepair 用途为识别唯一具体原图上的通用补批或核图待办。
// 参数 issue 为已生成的审核问题。
// 返回值 已知原图和操作类别，其他问题或位置模糊时为空。
func topologyIssueRepair(issue Issue) (Evidence, string) {
	if issue.RuleID != "assets" || issue.Code != "" && issue.Code != "R02" ||
		issue.Status != "pending" || issue.Kind != "pending" && issue.Kind != "compare" ||
		issue.Field != "" && issue.Field != "topology_availability" {
		return Evidence{}, ""
	}
	var region Evidence
	for _, ref := range issue.Evidence {
		if ref.Kind != "image_location" || ref.AttachmentID == "" || ref.Location == "" {
			continue
		}
		if region.Location != "" && (region.materialKey() != ref.materialKey() ||
			region.Location != ref.Location || region.VisualRegionID != ref.VisualRegionID) {
			return Evidence{}, ""
		}
		region = ref
	}
	if region.Location == "" {
		return Evidence{}, ""
	}
	if strings.HasSuffix(issue.Message, unapprovedTopologyReason) {
		return region, "approval"
	}
	if staleTopologyNotice(issue.Message) {
		return region, "inspection"
	}
	return Evidence{}, ""
}

// sameTopologyGapLocation 用途为在脱敏版本中比较覆盖缺口和规则待办的实际原图坐标。
// 参数 gap、ref 分别为覆盖待核区域和问题原图依据。
// 返回值 同一附件、归档成员、材料范围和具体区域时为真。
func sameTopologyGapLocation(gap CoverageGap, ref Evidence) bool {
	return gap.AttachmentID == ref.AttachmentID && gap.FileName == ref.FileName &&
		gap.ScopeID == ref.ScopeID && gap.Location == ref.Location
}

// bilateralCrossProof 用途 确认跨材料确定性缺陷至少有两侧可核对的原件引文。
// 参数 evidence 为问题或规则结论的全部出处。
// 返回值 存在两条来自不同材料且可直接核对的引文时为真。
func bilateralCrossProof(evidence []Evidence) bool {
	for first := range evidence {
		if !evidence[first].HasDirectQuote() {
			continue
		}
		for second := first + 1; second < len(evidence); second++ {
			if evidence[second].HasDirectQuote() && separateMaterialSources(evidence[first], evidence[second]) {
				return true
			}
		}
	}
	return false
}

// requireBilateralCrossIssue 用途 把缺少另一侧原件的跨材料缺陷降为业务待核，避免单边确证。
// 参数 issue 为待发布问题。
// 返回值 两证齐全的跨材料缺陷原样保留；否则改为待核并说明缺少的内容。
func requireBilateralCrossIssue(issue Issue) Issue {
	if issue.Kind != "cross_defect" || issue.Status != "confirmed" || bilateralCrossProof(issue.Evidence) {
		return issue
	}
	issue.Kind, issue.Status = "pending", "pending"
	message := strings.TrimSpace(strings.TrimRight(issue.Message, "。"))
	const missing = "缺少另一侧材料的可核对原件依据，需补齐双方证据后确认"
	if message == "" {
		issue.Message = missing + "。"
	} else {
		issue.Message = message + "；" + missing + "。"
	}
	return issue
}

// issuesForCheck 用途 按主线的逐条结论格式展开失败与待复核事项。
// 参数 check 为已通过当前规则证据门禁的公开结果。
// 返回值 该规则下的独立待办，无法独立核实的分项保留为待复核。
func issuesForCheck(check Result) []Issue {
	if len(check.Issues) != 0 {
		return slices.Clone(check.Issues)
	}
	// 单件阶段的 manual 只表示还缺另一类材料，不能当成材料缺失问题发布。
	if check.SingleMaterial && check.Status == "manual" {
		return nil
	}
	lines := protectionMessageLines(check.Message)
	issues := make([]Issue, 0, len(lines)+len(check.findings))
	for _, finding := range check.findings {
		if finding.Kind == "checked" || finding.ForRule != "" {
			continue
		}
		kind, status := finding.Kind, "pending"
		if kind == "pending" && IsAdvisoryText(finding.Text) {
			kind = "advisory"
		}
		if kind == "defect" || kind == "cross_defect" {
			if check.Status == "fail" {
				status = "confirmed"
			} else {
				kind = "pending"
			}
		}
		source := finding.Source
		if source == "" {
			source = "deepseek"
		}
		issue := Issue{RuleID: check.RuleID, Code: finding.Code, Field: finding.Field,
			CheckKey: finding.CheckKey, publicationScope: finding.AuditScope, FindingType: finding.FindingType, Expected: finding.Expected,
			Actual: finding.Actual, Wrong: finding.Wrong, Correct: finding.Correct,
			Subject: finding.Subject, Place: finding.Place, Kind: kind, Status: status, Message: finding.Text,
			Source: source, Evidence: finding.Evidence}
		if finding.TerminalIdentity != "" {
			issue.ID = finding.TerminalIdentity
			issue.TerminalFinding = true
		}
		issues = append(issues, requireBilateralCrossIssue(issue))
	}
	if check.structuredOnly || check.Status != "fail" && check.Status != "manual" {
		return issues
	}
	seen := make(map[string]bool)
	for _, line := range lines {
		line = strings.TrimSpace(issueNumber.ReplaceAllString(line, ""))
		key := auditIssueTextKey(line)
		if line == "" || skipIssueLine(line) ||
			strings.Contains(line, unlocatedDefectMessage) ||
			strings.Contains(line, fieldRelationUnverifiedMessage) ||
			settledFilingCountLine(check.RuleID, line) ||
			slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
				original := strings.TrimSuffix(finding.Text, "；"+crossObjectReviewNote)
				return strings.Contains(line, original) || key == auditIssueTextKey(original)
			}) || seen[key] {
			continue
		}
		seen[key] = true
		refs := issueEvidence(check.Evidence, line, len(lines) == 1)
		kind, status := "pending", "pending"
		switch {
		case strings.HasPrefix(line, "【待比对】"):
			kind = "compare"
		case check.Status == "fail" && slices.ContainsFunc(refs, func(ref Evidence) bool {
			return ref.Quote != "" && ref.Kind != "image_location"
		}) && !protectionPendingLine(line) &&
			!strings.Contains(line, "待核实") && !strings.Contains(line, "人工复核"):
			kind, status = "defect", "confirmed"
			if check.CrossMaterial {
				kind = "cross_defect"
			}
		}
		issues = append(issues, requireBilateralCrossIssue(Issue{RuleID: check.RuleID, Code: issueCode.FindString(line),
			Kind: kind, Status: status, Message: line, Source: "summary", Evidence: refs}))
	}
	if check.RuleID == "classification_date" {
		return filterDateSummaryIssues(issues)
	}
	return issues
}

var settledFilingCountStatements = []*regexp.Regexp{
	regexp.MustCompile(`^(?:备案表)?表一14本次(第[一二三四五1-5]级)定级对象数为1与(?:定级)?报告r14最终(?:安全保护等级为)?(第[一二三四五1-5]级)一致$`),
	regexp.MustCompile(`^(?:备案表)?表一14中实填1的级别为(第[一二三四五1-5]级)定级报告r14最终安全保护等级为(第[一二三四五1-5]级)两者一致$`),
}

// settledFilingCountLine 用途 识别表一 14 与报告最终等级已经一致的旧版汇总陈述。
// 参数 ruleID 为规则标识，line 为单条原始结论。
// 返回值 本条仅陈述已结清的等级比对时为真。
func settledFilingCountLine(ruleID, line string) bool {
	if ruleID != "object_number" {
		return false
	}
	text := comparable(issueStatusPrefix.ReplaceAllString(line, ""))
	for _, statement := range settledFilingCountStatements {
		if grades := statement.FindStringSubmatch(text); len(grades) == 3 {
			return levelValue(grades[1]) == levelValue(grades[2])
		}
	}
	return false
}

// issueEvidence 用途 把公用审核证据关联到实际引用的单条意见。
// 参数 evidence 为该条规则已核验的证据，line 为意见，single 表示规则只有一个结论。
// 返回值 可确认归属的证据，未能归属时保留规则层级的人工查阅入口。
func issueEvidence(evidence []Evidence, line string, single bool) []Evidence {
	if single {
		return evidence
	}
	var refs []Evidence
	for _, ref := range evidence {
		if (ref.Quote != "" && strings.Contains(line, ref.Quote)) ||
			(ref.Location != "" && strings.Contains(line, ref.Location)) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// skipIssueLine 用途 区分独立问题、操作建议与仅展示的拓扑状态。
// 参数 line 为移除编号后的原始结论行。
// 返回值 该行不应成为独立问题时为真。
func skipIssueLine(line string) bool {
	return IsIncompleteRuleMessage(line) || strings.TrimRight(line, "。") == strings.TrimRight(routedAuditPendingMessage, "。") ||
		strings.HasPrefix(line, "怎么处理") ||
		strings.HasPrefix(line, "【建议") || strings.HasPrefix(line, "【已核对】") ||
		strings.HasPrefix(line, "建议：") || strings.HasPrefix(line, "已在本机识别拓扑图中的文字标签") ||
		strings.HasPrefix(line, topologyLocalReadSummary) || topologyStatusLine(line) || passIssueLine(line)
}

// passIssueLine 用途 识别“通过/一致/已明确”等核对结论，避免把通过项发布成问题。
// 参数 line 为移除编号后的原始结论行。
// 返回值 属于通过或一致陈述时为真。
func passIssueLine(line string) bool {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "【已核对】") || strings.HasPrefix(line, "通过：") || strings.HasPrefix(line, "通过:") ||
		strings.HasPrefix(line, "已从本对象的实际原文核对字段") {
		return true
	}
	if containsOne(line, []string{"不一致", "不符", "缺失", "缺少", "未见", "无法", "待核", "需核", "缺陷", "问题", "填错", "错误", "有误", "多填", "少填", "漏填", "矛盾", "冲突"}) {
		return false
	}
	return containsOne(line, []string{"一致", "符合要求", "已明确", "均已", "无缺陷", "无需补正", "已核对", "已载明"})
}

const incompleteSummaryMessage = "该项汇总终审未完成，需人工复核。"
const incompleteReviewMessage = "该项 AI 审核未完成，需人工复核。"

// IsIncompleteRuleMessage 用途 识别新旧批次中表示规则未出结论的占位说明。
// 参数 message 为规则结果或该规则拆出的独立说明。
// 返回值 原因是流程未完成或证据校验失败时为真。
func IsIncompleteRuleMessage(message string) bool {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	line = strings.TrimRight(line, "。")
	return line == strings.TrimRight(invalidEvidenceMessage, "。") ||
		line == strings.TrimRight(incompleteSummaryMessage, "。") ||
		line == strings.TrimRight(incompleteReviewMessage, "。")
}

// IdentifyIssue 用途 用规范字段和原件位置生成稳定的问题标识。
// 参数 issue 为待持久化的缺陷或复核事项。
// 返回值 已设置 ID 的问题，说明与出处不受影响。
func IdentifyIssue(issue Issue) Issue {
	parts := []string{issue.RuleID, issue.CheckKey, issue.Code, issue.Field, issue.Subject, issue.Place, issue.Kind, issue.Message}
	for _, evidence := range issue.Evidence {
		parts = append(parts, evidence.AttachmentID, evidence.FileName, evidence.Location, evidence.Quote)
		if evidence.ScopeID != "" {
			parts = append(parts, evidence.ScopeID)
		}
	}
	issue.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
	return identifyIssueOccurrence(issue)
}

// RedactIssue 用途 在共享或持久化前移除问题字段及其原件引文中的完整个人号码。
// 参数 issue 为已生成唯一标识的机器发现或人工补录事项。
// 返回值 保留标识及原始附件引用的脱敏副本，输入的证据切片不受影响。
func RedactIssue(issue Issue) Issue {
	issue.Field = maskPersonalData(issue.Field)
	issue.Subject = maskPersonalData(issue.Subject)
	issue.Place = maskPersonalData(issue.Place)
	issue.Message = maskPersonalData(issue.Message)
	issue.Evidence = slices.Clone(issue.Evidence)
	for i := range issue.Evidence {
		issue.Evidence[i] = redactEvidence(issue.Evidence[i])
	}
	return issue
}
