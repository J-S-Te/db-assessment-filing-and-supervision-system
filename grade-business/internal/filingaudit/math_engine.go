package filingaudit

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

// EntityKey 是实体对齐矩阵中的稳定字段键。
type EntityKey = string

const (
	EntitySystemName      EntityKey = "system_name"
	EntityUnitName        EntityKey = "unit_name"
	EntityCreditCode      EntityKey = "credit_code"
	EntityObjectNumber    EntityKey = "object_number"
	EntityResponsibleName EntityKey = "responsible_name"
	EntityProtectionLevel EntityKey = "protection_level"
)

// EntityCell 保存同一对象在某份原件中的实体值及物理出处。
type EntityCell struct {
	DocID            string
	ObjectID         string
	RawText          string
	NormValue        string
	PhysicalLocation string
}

// AlignmentMatrix 的第一层键是 ObjectID，第二层键是实体字段。
// 该结构刻意不接受跨对象共享证据：EvaluateAlignment 只在单个 ObjectID 内比较。
type AlignmentMatrix map[string]map[EntityKey][]EntityCell

// NormalizeEntityText 去除全角/半角空白并统一大小写敏感字段的表示。
func NormalizeEntityText(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if !unicode.IsSpace(r) && r != '　' {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

var objectCoreNameSuffixes = []string{"信息系统", "业务系统", "管理系统", "应用系统", "系统", "平台"}

// NormalizeObjectCoreName 用途 归一化系统名中的全半角括号、引号、空白和泛化后缀。
// 参数 raw 为原件系统名；返回值仅用于对象配对和相似度，不替代证据原文。
func NormalizeObjectCoreName(raw string) string {
	value := width.Fold.String(strings.TrimSpace(raw))
	value = strings.Map(func(r rune) rune {
		switch r {
		case '（', '）', '(', ')', '[', ']', '【', '】', '《', '》', '“', '”', '‘', '’', '「', '」', '『', '』', '\'', '"':
			return -1
		case ' ', '\t', '\n', '\r', '　':
			return -1
		default:
			return r
		}
	}, value)
	for {
		trimmed := false
		for _, suffix := range objectCoreNameSuffixes {
			if strings.HasSuffix(value, suffix) && len([]rune(value)) > len([]rune(suffix)) {
				value = strings.TrimSpace(strings.TrimSuffix(value, suffix))
				trimmed = true
			}
		}
		if !trimmed {
			break
		}
	}
	return strings.TrimSpace(value)
}

// ObjectNameSimilarity 用途 计算两个系统核心名的 2-Gram Jaccard/Overlap 混合相似度。
// 参数 left、right 为原始系统名；返回值范围为 0–1。
func ObjectNameSimilarity(left, right string) float64 {
	a, b := CharacterNGrams(NormalizeObjectCoreName(left)), CharacterNGrams(NormalizeObjectCoreName(right))
	if len(a) == 0 || len(b) == 0 {
		if NormalizeObjectCoreName(left) == NormalizeObjectCoreName(right) {
			return 1
		}
		return 0
	}
	intersection := 0
	for gram := range a {
		if _, ok := b[gram]; ok {
			intersection++
		}
	}
	union := len(a) + len(b) - intersection
	return float64(intersection) / float64(union)
}

// NormalizeEntityValue 按实体字段归一化原件值。
// 定级对象编号保留年份后的四位顺序号；保护级别统一为 LEVEL_n；
// 统一社会信用代码统一为大写，其余字段只清除空白。
func NormalizeEntityValue(key EntityKey, raw string) string {
	value := NormalizeEntityText(raw)
	if value == "" {
		return ""
	}
	switch key {
	case EntityObjectNumber:
		digits := make([]rune, 0, len(value))
		for _, r := range value {
			if r >= '0' && r <= '9' {
				digits = append(digits, r)
			}
		}
		if len(digits) > 4 {
			return string(digits[len(digits)-4:])
		}
		return string(digits)
	case EntityProtectionLevel:
		return normalizeProtectionLevel(value)
	case EntityCreditCode:
		return strings.ToUpper(value)
	default:
		return value
	}
}

var (
	protectionLevelChecked = regexp.MustCompile(`[√☑✓✔]\s*(?:第\s*)?([一二三四五1-5])\s*级`)
	protectionLevelToken   = regexp.MustCompile(`(?i)(?:LEVEL[\s_-]*([1-5]))|(?:(?:第\s*)?([一二三四五1-5])\s*级)`)
)

// normalizeProtectionLevel 用途 只从带明确等级词的文本提取保护级别。
// 参数 raw 为原件或模型回执中的片段；表头、系统名称等不含等级词的文本返回空。
// 返回值 LEVEL_1..LEVEL_5；多选文本只采用唯一勾选项，无法唯一确定时返回空。
func normalizeProtectionLevel(raw string) string {
	value := NormalizeEntityText(raw)
	if value == "" {
		return ""
	}
	toLevel := func(token string) string {
		switch token {
		case "一", "1":
			return "LEVEL_1"
		case "二", "2":
			return "LEVEL_2"
		case "三", "3":
			return "LEVEL_3"
		case "四", "4":
			return "LEVEL_4"
		case "五", "5":
			return "LEVEL_5"
		}
		return ""
	}
	// 多选组合：仅取带 √/☑ 的项；多项勾选无法唯一确定时留空。
	var checked []string
	for _, match := range protectionLevelChecked.FindAllStringSubmatch(value, -1) {
		if level := toLevel(match[1]); level != "" && !slices.Contains(checked, level) {
			checked = append(checked, level)
		}
	}
	if len(checked) == 1 {
		return checked[0]
	}
	if len(checked) > 1 {
		return ""
	}
	var levels []string
	for _, match := range protectionLevelToken.FindAllStringSubmatch(value, -1) {
		token := match[1]
		if token == "" {
			token = match[2]
		}
		if level := toLevel(token); level != "" && !slices.Contains(levels, level) {
			levels = append(levels, level)
		}
	}
	if len(levels) == 1 {
		return levels[0]
	}
	return ""
}

// EvaluateAlignment 对每个 ObjectID 的每个实体列去空后求等价类。
// 同一对象出现多个规范化值时生成确定性缺陷；不同对象即使值不同也不会互相冲突。
func EvaluateAlignment(matrix AlignmentMatrix) []Issue {
	objectIDs := make([]string, 0, len(matrix))
	for objectID := range matrix {
		objectIDs = append(objectIDs, objectID)
	}
	sort.Strings(objectIDs)
	var issues []Issue
	for _, objectID := range objectIDs {
		keys := make([]EntityKey, 0, len(matrix[objectID]))
		for key := range matrix[objectID] {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		for _, key := range keys {
			cells := append([]EntityCell(nil), matrix[objectID][key]...)
			for i := range cells {
				if cells[i].ObjectID == "" {
					cells[i].ObjectID = objectID
				}
				if cells[i].NormValue == "" {
					cells[i].NormValue = NormalizeEntityValue(key, cells[i].RawText)
				}
			}
			sort.SliceStable(cells, func(i, j int) bool {
				if cells[i].DocID != cells[j].DocID {
					return cells[i].DocID < cells[j].DocID
				}
				if cells[i].PhysicalLocation != cells[j].PhysicalLocation {
					return cells[i].PhysicalLocation < cells[j].PhysicalLocation
				}
				return cells[i].RawText < cells[j].RawText
			})
			values := make(map[string]bool)
			for _, cell := range cells {
				if cell.NormValue != "" {
					values[cell.NormValue] = true
				}
			}
			if len(values) <= 1 {
				continue
			}
			classes := make([]string, 0, len(values))
			for value := range values {
				classes = append(classes, value)
			}
			sort.Strings(classes)
			refs := make([]Evidence, 0, len(cells))
			for _, cell := range cells {
				if cell.NormValue == "" {
					continue
				}
				refs = append(refs, mathEvidence(cell.DocID, cell.PhysicalLocation, cell.RawText))
			}
			message := fmt.Sprintf("对象 %s 的%s存在不一致：%s", objectDisplayID(objectID), entityLabel(key), strings.Join(classes, " / "))
			issues = append(issues, mathIssue("math_alignment", "entity_alignment:"+string(key), key, objectDisplayID(objectID), message, refs))
		}
	}
	return issues
}

// FlagLevel2 表示本次定级对象为第二级。
const (
	FlagLevel2 uint32 = 1 << iota
	FlagLevel3Plus
	FlagHasPersonalInfo
	FlagHasForm5
	FlagHasForm6
	FlagOrgTypeValid
	FlagOrgTypeMissing
	FlagOrgTypeMultiple
)

// EvaluateComplianceMask 以位掩码校验刚性合规条件。
// 返回值按固定顺序给出缺陷；未置位的等级和材料位不会被猜测。
func EvaluateComplianceMask(state uint32) []Issue {
	var issues []Issue
	if state&FlagLevel2 != 0 && state&FlagLevel3Plus != 0 {
		issues = append(issues, mathIssue("math_compliance", "level_flags_conflict", "", "定级对象", "定级对象同时标记为二级和三级及以上，等级状态冲突", nil))
	}
	leveled := state&(FlagLevel2|FlagLevel3Plus) != 0
	if state&FlagLevel3Plus != 0 && state&FlagHasForm5 == 0 {
		issues = append(issues, mathIssue("math_compliance", "level3_missing_form5", "", "定级对象", "三级及以上对象缺少表五", nil))
	}
	if leveled && state&FlagHasPersonalInfo != 0 && state&FlagHasForm6 == 0 {
		issues = append(issues, mathIssue("math_compliance", "personal_missing_form6", "", "定级对象", "二级及以上对象涉及个人信息但缺少表六", nil))
	}
	if state&FlagOrgTypeMultiple != 0 {
		issues = append(issues, mathIssue("math_compliance", "org_type_multiple", "", "定级对象", "隶属关系存在多选", nil))
	} else if state&FlagOrgTypeMissing != 0 || state&FlagOrgTypeValid == 0 {
		issues = append(issues, mathIssue("math_compliance", "org_type_missing", "", "定级对象", "隶属关系漏选或未形成有效单选", nil))
	}
	return issues
}

// GB22240Matrix 是业务信息等级（行）与系统服务等级（列）的定级矩阵，取值采用两者最大值。
var GB22240Matrix = [4][4]int{
	{1, 2, 3, 4},
	{2, 2, 3, 4},
	{3, 3, 3, 4},
	{4, 4, 4, 4},
}

// EvaluateGradingMatrix 以 1 起的行、列坐标查 4×4 矩阵，并与正文声明等级比对。
func EvaluateGradingMatrix(row, col, declaredLevel int) []Issue {
	if row < 1 || row > 4 || col < 1 || col > 4 {
		return []Issue{mathIssue("math_matrix", fmt.Sprintf("matrix_coordinate:%d:%d", row, col), "", "定级矩阵",
			fmt.Sprintf("定级矩阵坐标越界：row=%d,col=%d", row, col), nil)}
	}
	if declaredLevel < 1 || declaredLevel > 4 {
		return []Issue{mathIssue("math_matrix", fmt.Sprintf("matrix_declared:%d", declaredLevel), "", "定级矩阵",
			fmt.Sprintf("正文声明等级不在 1–4 范围：%d", declaredLevel), nil)}
	}
	expected := GB22240Matrix[row-1][col-1]
	if expected == declaredLevel {
		return nil
	}
	location := fmt.Sprintf("矩阵底纹[%d,%d]", row, col)
	issue := mathIssue("math_matrix", fmt.Sprintf("matrix_mismatch:%d:%d:%d", row, col, declaredLevel), "", "定级矩阵",
		fmt.Sprintf("矩阵底纹与正文等级前后不一致：底纹推导为第%d级，正文声明第%d级", expected, declaredLevel),
		[]Evidence{{Location: location, Quote: fmt.Sprintf("row=%d,col=%d,matrix=%d,declared=%d", row, col, expected, declaredLevel)}})
	issue.Expected, issue.Actual = fmt.Sprintf("LEVEL_%d", expected), fmt.Sprintf("LEVEL_%d", declaredLevel)
	return []Issue{issue}
}

// TimeNode 是时间约束图中的事件节点，Days 为统一基准下的标准天数。
type TimeNode struct {
	Event            string
	Days             int
	Day              int
	StandardDay      int64
	DocID            string
	SourceDoc        string
	Location         string
	PhysicalLocation string
}

// TimeConstraint 是从 FromEvent 到 ToEvent 的偏序约束。
type TimeConstraint struct {
	FromEvent string
	ToEvent   string
	MinDays   int
	MaxDays   int
	RuleDesc  string
}

// EvaluateTimeGraph 以 O(E) 遍历所有差分约束，返回日期倒挂、超窗、缺失节点和重复事件。
func EvaluateTimeGraph(nodes []TimeNode, constraints []TimeConstraint) []Issue {
	var issues []Issue
	index := make(map[string]TimeNode, len(nodes))
	for _, node := range nodes {
		if prior, exists := index[node.Event]; exists {
			issues = append(issues, mathIssue("math_time_graph", "duplicate_event:"+node.Event, "", node.Event,
				fmt.Sprintf("时间节点 %s 重复：%s / %s", node.Event, timeNodeLocation(prior), timeNodeLocation(node)),
				[]Evidence{mathTimeEvidence(prior), mathTimeEvidence(node)}))
			continue
		}
		index[node.Event] = node
	}
	for _, constraint := range constraints {
		if constraint.MinDays > constraint.MaxDays {
			issues = append(issues, mathIssue("math_time_graph", "invalid_constraint:"+constraint.FromEvent+":"+constraint.ToEvent,
				"", constraint.FromEvent, "时间约束区间非法："+constraint.RuleDesc, nil))
			continue
		}
		from, fromOK := index[constraint.FromEvent]
		to, toOK := index[constraint.ToEvent]
		if !fromOK || !toOK {
			issues = append(issues, mathIssue("math_time_graph", "missing_event:"+constraint.FromEvent+":"+constraint.ToEvent,
				"", constraint.FromEvent, "时间约束缺少事件节点："+constraint.FromEvent+" → "+constraint.ToEvent, nil))
			continue
		}
		delta := timeNodeDay(to) - timeNodeDay(from)
		if delta < constraint.MinDays || delta > constraint.MaxDays {
			message := fmt.Sprintf("日期不满足约束：%s，实际间隔 %d 天（允许 %d–%d 天）", constraint.RuleDesc, delta, constraint.MinDays, constraint.MaxDays)
			issues = append(issues, mathIssue("math_time_graph", "time_violation:"+constraint.FromEvent+":"+constraint.ToEvent,
				"", constraint.FromEvent, message, []Evidence{mathTimeEvidence(from), mathTimeEvidence(to)}))
		}
	}
	return issues
}

func timeNodeDay(node TimeNode) int {
	if node.StandardDay != 0 {
		return int(node.StandardDay)
	}
	if node.Day != 0 || node.Days == 0 {
		return node.Day
	}
	return node.Days
}

func timeNodeDoc(node TimeNode) string {
	if node.SourceDoc != "" {
		return node.SourceDoc
	}
	return node.DocID
}

func timeNodeLocation(node TimeNode) string {
	if node.PhysicalLocation != "" {
		return node.PhysicalLocation
	}
	return node.Location
}

func entityLabel(key EntityKey) string {
	switch key {
	case EntitySystemName:
		return "系统名称"
	case EntityUnitName:
		return "单位全称"
	case EntityCreditCode:
		return "统一社会信用代码"
	case EntityObjectNumber:
		return "定级对象编号顺序号"
	case EntityResponsibleName:
		return "责任人姓名"
	case EntityProtectionLevel:
		return "保护级别"
	default:
		return string(key)
	}
}

func objectDisplayID(objectID string) string {
	if strings.TrimSpace(objectID) == "" {
		return "未标注对象"
	}
	return objectID
}

func mathEvidence(docID, location, quote string) Evidence {
	return Evidence{AttachmentID: docID, FileName: docID, Location: location, Quote: quote, Kind: "math"}
}

func mathTimeEvidence(node TimeNode) Evidence {
	return mathEvidence(timeNodeDoc(node), timeNodeLocation(node), fmt.Sprintf("%s=%d", node.Event, timeNodeDay(node)))
}

func mathIssue(ruleID, checkKey string, field EntityKey, subject, message string, refs []Evidence) Issue {
	sum := sha256.Sum256([]byte(ruleID + "\x00" + checkKey + "\x00" + subject + "\x00" + message))
	id := fmt.Sprintf("%x", sum[:12])
	return Issue{
		ID:              id,
		RuleID:          ruleID,
		CheckKey:        checkKey,
		Field:           string(field),
		Subject:         subject,
		Kind:            "defect",
		Status:          "confirmed",
		Source:          "local_rules",
		TerminalFinding: true,
		FindingType:     "math_engine",
		Message:         message,
		Evidence:        refs,
	}
}
