package filingaudit

import (
	"crypto/sha256"
	"fmt"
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
	seen := make(map[string]bool)
	appendIssue := func(issue Issue) {
		issue = IdentifyIssue(issue)
		if !seen[issue.ID] {
			seen[issue.ID] = true
			issues = append(issues, RedactIssue(issue))
		}
	}
	for _, check := range checks {
		for _, issue := range issuesForCheck(check) {
			appendIssue(issue)
		}
	}
	if coverage != nil {
		for _, gap := range coverage.Gaps {
			issue := Issue{Kind: "coverage", Status: "pending", Source: "coverage", Message: gap.Reason}
			if gap.AttachmentID != "" {
				issue.Evidence = []Evidence{{AttachmentID: gap.AttachmentID, FileName: gap.FileName,
					ScopeID: gap.ScopeID, Location: gap.Location}}
			}
			appendIssue(issue)
		}
	}
	return issues
}

// issuesForCheck 用途 按主线的逐条结论格式展开失败与待复核事项。
// 参数 check 为已通过当前规则证据门禁的公开结果。
// 返回值 该规则下的独立待办，无法独立核实的分项保留为待复核。
func issuesForCheck(check Result) []Issue {
	lines := protectionMessageLines(check.Message)
	issues := make([]Issue, 0, len(lines)+len(check.findings))
	for _, finding := range check.findings {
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
		strings.HasPrefix(line, topologyLocalReadSummary) ||
		strings.HasSuffix(line, " · "+topologyStatusText(topologyObserved))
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
		ref := &issue.Evidence[i]
		ref.FileName = maskPersonalData(ref.FileName)
		ref.Location = maskPersonalData(ref.Location)
		ref.Quote = maskPersonalData(ref.Quote)
	}
	return issue
}
