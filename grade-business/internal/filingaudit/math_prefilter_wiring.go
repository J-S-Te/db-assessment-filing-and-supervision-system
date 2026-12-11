package filingaudit

import (
	"context"
	"slices"
	"strings"
	"time"
)

// MathPrefilterResults 是本轮本地数学前置核查的可发布结果。
// 它不包含模型调用，也不能替代模型对业务语义的最终判断。
type MathPrefilterResults struct {
	Subchecks        []AuditSubcheck
	Issues           []Issue
	BlockedRules     map[string]string
	PrunedRulesCount int
	SavedTokensEst   int
}

// MathPrefilterSubchecks 保存从审核请求上下文取得的本地数学回执。
type mathPrefilterKey struct{}

// WithMathPrefilterResults 用途 把 checkContents 的数学前置结果带进 DeepSeek 主链路。
func WithMathPrefilterResults(ctx context.Context, results MathPrefilterResults) context.Context {
	return context.WithValue(ctx, mathPrefilterKey{}, results)
}

// MathPrefilterFromContext 用途 读取当前批次的数学前置结果。
func MathPrefilterFromContext(ctx context.Context) MathPrefilterResults {
	results, _ := ctx.Value(mathPrefilterKey{}).(MathPrefilterResults)
	return results
}

// BuildMathPrefilter 用途 从已解析原件构造实体、等级、日期等本地确定性结果。
// 参数 docs、plan 为同批次材料和既有本地检查计划。
// 返回值 可注入 Coverage 的子项、Issue 及 DAG 阻断规则。
func BuildMathPrefilter(docs []Document, plan []AuditSubcheck) MathPrefilterResults {
	results := MathPrefilterResults{BlockedRules: make(map[string]string)}
	matrix := AlignmentMatrix{}
	objects := semanticObjects(docs)
	for _, object := range objects {
		objectID := object.id
		if objectID == "" {
			objectID = "unresolved-" + object.documents[0].AttachmentID
		}
		if matrix[objectID] == nil {
			matrix[objectID] = make(map[EntityKey][]EntityCell)
		}
		for _, doc := range object.documents {
			fields := collect([]Document{doc})[doc.Kind]
			for field, key := range map[string]EntityKey{
				"system": EntitySystemName, "unit": EntityUnitName, "credit": EntityCreditCode,
				"object": EntityObjectNumber, "person": EntityResponsibleName, "level": EntityProtectionLevel,
			} {
				for _, value := range fields[field] {
					if strings.TrimSpace(value.text) == "" {
						continue
					}
					matrix[objectID][key] = append(matrix[objectID][key], EntityCell{
						DocID: value.source.AttachmentID, ObjectID: objectID, RawText: value.text,
						PhysicalLocation: value.source.Location,
					})
				}
			}
		}
	}
	for _, issue := range EvaluateAlignment(matrix) {
		results.Issues = append(results.Issues, issue)
		results.Subchecks = append(results.Subchecks, mathSubcheck(issue, mathRuleForField(issue.Field), "math_"+issue.CheckKey))
	}
	for _, issue := range mathComplianceIssues(docs, plan) {
		results.Issues = append(results.Issues, issue)
		results.Subchecks = append(results.Subchecks, mathSubcheck(issue, mathRuleForCheckKey(issue.CheckKey), "math_"+issue.CheckKey))
	}
	for _, issue := range mathMatrixIssues(docs) {
		results.Issues = append(results.Issues, issue)
		results.Subchecks = append(results.Subchecks, mathSubcheck(issue, "protection_level", "math_"+issue.CheckKey))
	}
	// 时间图只使用原件中可解析的真实日期；缺失事件不会伪造日期。
	var nodes []TimeNode
	for _, doc := range docs {
		fields := collect([]Document{doc})[doc.Kind]
		for field, event := range map[string]string{
			"classification_date": "定级", "form_filled_date": "填表", "commission_date": "投运",
		} {
			for _, value := range fields[field] {
				day, ok := mathDay(value.text)
				if !ok {
					continue
				}
				nodes = append(nodes, TimeNode{Event: event, Days: day, DocID: value.source.AttachmentID, Location: value.source.Location})
				break
			}
		}
	}
	constraints := []TimeConstraint{}
	if hasTimeNode(nodes, "投运") && hasTimeNode(nodes, "填表") {
		// Diff = 填表 - 投运，合法范围为 0 到 36500 天。
		constraints = append(constraints, TimeConstraint{FromEvent: "投运", ToEvent: "填表", MinDays: 0, MaxDays: 36500, RuleDesc: "投运日期不得晚于填表日期"})
	}
	if len(nodes) != 0 {
		for _, issue := range EvaluateTimeGraph(nodes, constraints) {
			results.Issues = append(results.Issues, issue)
			results.Subchecks = append(results.Subchecks, mathSubcheck(issue, "classification_date", "math_date_"+issue.CheckKey))
		}
	}
	results.BlockedRules = ruleDAGBlocked(docs, nil, results.Subchecks)
	results.PrunedRulesCount = len(results.BlockedRules)
	_, results.SavedTokensEst = prefilterBusinessText(docs)
	return results
}

func mathRuleForField(field EntityKey) string {
	switch field {
	case EntityObjectNumber:
		return "object_number"
	case EntitySystemName:
		return "system_information"
	case EntityUnitName, EntityCreditCode:
		return "unit_information"
	case EntityResponsibleName:
		return "responsible_person"
	case EntityProtectionLevel:
		return "protection_level"
	default:
		return "object_number"
	}
}

func mathSubcheck(issue Issue, ruleID, key string) AuditSubcheck {
	target := Evidence{}
	if len(issue.Evidence) != 0 {
		target = issue.Evidence[0]
	}
	status := "issue_found"
	if issue.Status == "pending" {
		status = "insufficient_evidence"
	}
	return AuditSubcheck{RuleID: ruleID, Key: key, Title: "本地数学前置核查", Status: status,
		Message: issue.Message, Evidence: issue.Evidence, target: target, partial: false}
}

func mathDay(text string) (int, bool) {
	value := dateValue(text)
	if value == "" {
		return 0, false
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return 0, false
	}
	return int(parsed.Unix() / 86400), true
}

func hasTimeNode(nodes []TimeNode, event string) bool {
	for _, node := range nodes {
		if node.Event == event {
			return true
		}
	}
	return false
}

func mathComplianceIssues(docs []Document, plan []AuditSubcheck) []Issue {
	mask := uint32(FlagOrgTypeValid)
	for _, doc := range docs {
		switch mathDeclaredLevel(doc) {
		case 2:
			mask |= FlagLevel2
		case 3, 4:
			mask |= FlagLevel3Plus
		}
		for _, line := range doc.Lines {
			text := fieldText(line.Text)
			if strings.Contains(text, "个人信息") && !strings.Contains(text, "不涉及") {
				mask |= FlagHasPersonalInfo
			}
		}
	}
	for _, check := range plan {
		switch check.Key {
		case "filing_table_5_count":
			mask |= FlagHasForm5
		case "filing_table_6_count":
			mask |= FlagHasForm6
		}
	}
	var kept []Issue
	for _, issue := range EvaluateComplianceMask(mask) {
		if issue.CheckKey != "org_type_missing" {
			kept = append(kept, issue)
		}
	}
	return kept
}

func mathMatrixIssues(docs []Document) []Issue {
	var issues []Issue
	for _, doc := range docs {
		hasMatrix := slices.ContainsFunc(doc.Lines, func(line Line) bool { return line.Matrix != nil })
		if !hasMatrix {
			continue
		}
		level := mathDeclaredLevel(doc)
		selected := false
		for table := 1; table <= 2; table++ {
			selection := reportGrayMatrixSelection(doc, table)
			if selection.grade == "" {
				continue
			}
			selected = true
			if level == 0 {
				continue
			}
			issues = append(issues, EvaluateGradingMatrix(selection.x, selection.y, level)...)
		}
		if !selected {
			issue := mathIssue("math_matrix", "matrix_no_selected_shading", "", "定级矩阵",
				"未检测到矩阵选中底纹（待人工核验）", nil)
			issue.Kind, issue.Status, issue.TerminalFinding = "pending", "pending", false
			issues = append(issues, issue)
		}
	}
	return issues
}

func mathDeclaredLevel(doc Document) int {
	level, _ := filingCurrentReportGrade(doc)
	if level == "" {
		return 0
	}
	return int(level[0] - '0')
}

func mathRuleForCheckKey(key string) string {
	switch key {
	case "personal_missing_form6":
		return "carried_data"
	case "level3_missing_form5", "level_flags_conflict":
		return "protection_level"
	case "org_type_missing", "org_type_multiple":
		return "unit_information"
	default:
		return "protection_level"
	}
}
