package filingaudit

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Issue 是可逐条定位、确认或驳回的一项审核记录。
type Issue struct {
	ID       string     `json:"issueId"`
	RuleID   string     `json:"ruleId,omitempty"`
	Code     string     `json:"code,omitempty"`
	Field    string     `json:"field,omitempty"`
	Subject  string     `json:"subject,omitempty"`
	Place    string     `json:"place,omitempty"`
	Kind     string     `json:"kind"`
	Status   string     `json:"status"`
	Message  string     `json:"message"`
	Source   string     `json:"source"`
	Evidence []Evidence `json:"evidence,omitempty"`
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
		issue = IdentifyIssue(issue)
		for prior, exists := seen[issue.ID]; exists; prior, exists = seen[issue.ID] {
			if !sameIssueEvidenceLocations(prior.Evidence, issue.Evidence) {
				issue.ID = versionedIssueID(issue)
			} else if sameTypedIssueEvidence(prior.Evidence, issue.Evidence) {
				return
			} else {
				issue.ID = typedEvidenceIssueID(issue)
			}
		}
		seen[issue.ID] = issue
		issues = append(issues, RedactIssue(issue))
	}
	for _, check := range checks {
		for _, issue := range issuesForCheck(check) {
			appendIssue(issue)
		}
	}
	issues = coalesceConfirmedTopologyIssues(issues, seen)
	issues = preferConfirmedIssues(issues, seen)
	if coverage != nil {
		for _, gap := range coverage.Gaps {
			if topologyGapRepresented(gap, coverage.Gaps, issues) {
				continue
			}
			issue := Issue{Kind: "coverage", Status: "pending", Source: "coverage", Message: gap.Reason}
			if gap.AttachmentID != "" {
				issue.Evidence = []Evidence{{AttachmentID: gap.AttachmentID, FileName: gap.FileName,
					ScopeID: gap.ScopeID, Location: gap.Location, VisualRegionID: gap.visualRegion}}
			}
			appendIssue(issue)
		}
	}
	return issues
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
			return sameTypedIssueEvidence(originals[merged[position].ID].Evidence, issue.Evidence)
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
	if issue.RuleID != "assets" || issue.Code != "R02" || issue.Status != "confirmed" ||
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
		confirmed.ID = issues[i].ID
		issues[i] = confirmed
	}
	return slices.DeleteFunc(issues, func(issue Issue) bool { return replaced[issue.ID] })
}

// sameLocatedIssue 用途 判断待核与确认记录是否指向同一明确的原件问题。
// 参数 pending、confirmed 为未脱敏的待核及已确认记录。
// 返回值 规则、字段、对象、问题位置及原件依据均能对应时为真。
func sameLocatedIssue(pending, confirmed Issue) bool {
	subject := normalizeIssuePosition(pending.Subject)
	place := normalizeIssuePosition(pending.Place)
	if pending.RuleID == "" || pending.RuleID != confirmed.RuleID || pending.Code != confirmed.Code ||
		pending.Field == "" || pending.Field != confirmed.Field || subject == "" ||
		subject != normalizeIssuePosition(confirmed.Subject) || place == "" ||
		place != normalizeIssuePosition(confirmed.Place) || len(pending.Evidence) == 0 {
		return false
	}
	// 确认跨材料差异可能比旧待核记录多一侧引文，已有的位置和证据类型都须一致。
	for _, ref := range pending.Evidence {
		anchor := typedIssueAnchor(ref)
		if ref.AttachmentID == "" || anchor.location == "" ||
			!slices.ContainsFunc(confirmed.Evidence, func(proof Evidence) bool {
				return anchor == typedIssueAnchor(proof)
			}) {
			return false
		}
	}
	return true
}

// sameTypedIssueEvidence 用途 判断两组引文是否对应相同位置和证据类型。
// 参数 first、second 为候选问题各自的引文。
// 返回值 两组引文对应的原件范围、位置和类型一致时为真。
func sameTypedIssueEvidence(first, second []Evidence) bool {
	anchors := func(evidence []Evidence) map[issueEvidenceAnchor]bool {
		found := make(map[issueEvidenceAnchor]bool, len(evidence))
		for _, ref := range evidence {
			found[typedIssueAnchor(ref)] = true
		}
		return found
	}
	return maps.Equal(anchors(first), anchors(second))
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

// issuesForCheck 用途 按主线的逐条结论格式展开失败与待复核事项。
// 参数 check 为已通过当前规则证据门禁的公开结果。
// 返回值 该规则下的独立待办，无法独立核实的分项保留为待复核。
func issuesForCheck(check Result) []Issue {
	lines := protectionMessageLines(check.Message)
	issues := make([]Issue, 0, len(lines)+len(check.findings))
	for _, finding := range check.findings {
		if finding.Kind == "checked" {
			continue
		}
		kind, status := finding.Kind, "pending"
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
		issues = append(issues, Issue{RuleID: check.RuleID, Code: finding.Code, Field: finding.Field,
			Subject: finding.Subject, Place: finding.Place, Kind: kind, Status: status, Message: finding.Text,
			Source: source, Evidence: finding.Evidence})
	}
	if check.Status != "fail" && check.Status != "manual" {
		return issues
	}
	seen := make(map[string]bool)
	for _, line := range lines {
		line = strings.TrimSpace(issueNumber.ReplaceAllString(line, ""))
		key := auditIssueTextKey(line)
		if line == "" || skipIssueLine(line) || slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return strings.Contains(line, finding.Text) || key == auditIssueTextKey(finding.Text)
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
		issues = append(issues, Issue{RuleID: check.RuleID, Code: issueCode.FindString(line),
			Kind: kind, Status: status, Message: line, Source: "summary", Evidence: refs})
	}
	return issues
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
	return IsIncompleteRuleMessage(line) || strings.HasPrefix(line, "怎么处理") ||
		strings.HasPrefix(line, "【建议") || strings.HasPrefix(line, "【已核对】") ||
		strings.HasPrefix(line, "建议：") || strings.HasPrefix(line, "已在本机识别拓扑图中的文字标签") ||
		strings.HasPrefix(line, topologyLocalReadSummary) || topologyStatusLine(line)
}

const incompleteSummaryMessage = "该项汇总终审未完成，需人工复核。"

// IsIncompleteRuleMessage 用途 识别新旧批次中表示规则未出结论的占位说明。
// 参数 message 为规则结果或该规则拆出的独立说明。
// 返回值 原因是流程未完成或证据校验失败时为真。
func IsIncompleteRuleMessage(message string) bool {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	line = strings.TrimRight(line, "。")
	return line == strings.TrimRight(invalidEvidenceMessage, "。") ||
		line == strings.TrimRight(incompleteSummaryMessage, "。")
}

// IdentifyIssue 用途 用规范字段和原件位置生成稳定的问题标识。
// 参数 issue 为待持久化的缺陷或复核事项。
// 返回值 已设置 ID 的问题，说明与出处不受影响。
func IdentifyIssue(issue Issue) Issue {
	parts := []string{issue.RuleID, issue.Code, issue.Field, issue.Subject, issue.Place, issue.Kind, issue.Message}
	for _, evidence := range issue.Evidence {
		parts = append(parts, evidence.AttachmentID, evidence.FileName, evidence.Location, evidence.Quote)
		if evidence.ScopeID != "" {
			parts = append(parts, evidence.ScopeID)
		}
	}
	issue.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
	return issue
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
