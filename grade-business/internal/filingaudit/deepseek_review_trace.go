package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
)

const maxModelTraceChecks = 128

// ModelReviewReceipt 保存供应商实际返回且可公开的结构化回执。
type ModelReviewReceipt struct {
	RuleID         string   `json:"ruleId"`
	Field          string   `json:"field,omitempty"`
	Status         string   `json:"status"`
	Action         string   `json:"action,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	FindingCount   *int     `json:"findingCount,omitempty"`
	ReceiptType    string   `json:"receiptType,omitempty"`
	ReportedStatus string   `json:"reportedStatus,omitempty"`
	SourceIDs      []string `json:"sourceIds,omitempty"`
}

// readReviewChecklist 用途 从实际送出的用户消息登记业务检查标识和本轮来源编号。
// 参数 checks、sources 为本轮明确送审的检查动作与原始来源对象。
// 返回值 无。只写入有限的业务标签和来源编号。
func (trace *ModelCallTrace) readReviewChecklist(checks []ModelPendingCheck, sources *[]json.RawMessage) {
	if len(checks) == 0 {
		return
	}
	allowed := reviewTraceSourceIDs(sources)
	for _, check := range checks {
		if len(trace.PendingChecks) == maxModelTraceChecks {
			trace.DetailTruncated = true
			return
		}
		if !slices.Contains(trace.RuleIDs, check.RuleID) ||
			!slices.Contains([]string{"independent", "comparison", "summary", "cross_material", "field"}, check.Action) ||
			check.Field != "" && usageRequestID(check.Field) == "" ||
			check.ScopeKey != "" && usageRequestID(check.ScopeKey) == "" {
			continue
		}
		check.Title = maskPersonalData(strings.TrimSpace(check.Title))
		if title := []rune(check.Title); len(title) > 96 {
			check.Title = string(title[:96])
		}
		check.SourceIDs = slices.DeleteFunc(check.SourceIDs, func(id string) bool { return !allowed[id] })
		check.SourceIDs = check.SourceIDs[:min(len(check.SourceIDs), 16)]
		trace.PendingChecks = append(trace.PendingChecks, check)
	}
}

// reviewTraceSourceIDs 用途 识别本轮真实原件片段使用的短内部编号。
// 参数 sources 为请求对象中的来源目录，可能为空或使用不同协议键。
// 返回值 本轮存在且符合内部短编号格式的标识集合。
func reviewTraceSourceIDs(sources *[]json.RawMessage) map[string]bool {
	allowed := make(map[string]bool)
	if sources == nil {
		return allowed
	}
	for _, raw := range *sources {
		var entry struct {
			SourceID string `json:"sourceId"`
			ID       string `json:"id"`
		}
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		id := usageRequestID(entry.SourceID, entry.ID)
		if len(id) <= 32 && id != "" {
			allowed[id] = true
		}
	}
	return allowed
}

type modelReviewResponseItem struct {
	RuleID   string `json:"ruleId"`
	Status   string `json:"status"`
	Findings []struct {
		Field string `json:"field"`
		Kind  string `json:"kind"`
	} `json:"findings"`
}

// captureModelReviewResponse 用途 保存回包中可公开的规则、字段、状态与发现数。
// 参数 raw 为供应商实际返回的正文，在证据业务校验前提取固定枚举。
// 返回值 无。供应商正文、观察文字和引用不写入跟踪记录。
func (usage *Usage) captureModelReviewResponse(raw []byte) {
	trace := usage.Trace
	if trace == nil || len(raw) == 0 {
		return
	}
	if trace.SemanticBundle != "" {
		trace.captureSemanticReviewResponse(raw)
		return
	}
	var response struct {
		Items       []json.RawMessage `json:"items"`
		Comparisons []json.RawMessage `json:"comparisons"`
		Status      string            `json:"status"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return
	}
	if usage.Stage == ObservingImages && response.Status != "" && len(trace.RuleIDs) == 1 &&
		HasRule(trace.RuleIDs[0]) {
		switch response.Status {
		case "observed", "partial", "unreadable":
			trace.Returned = []ModelReviewReceipt{{RuleID: trace.RuleIDs[0], Status: response.Status}}
		}
		return
	}
	trace.captureReviewItems(response.Items, "", []string{"pass", "fail", "manual", "not_applicable"})
	if usage.Stage == ComparingMaterials {
		trace.captureReviewItems(response.Comparisons, "cross_material", []string{"match", "conflict", "unresolved"})
	}
}

// captureReviewItems 用途 统一筛选单件检查和双边比较的结构化回执。
// 参数 raw、action、statuses 分别为返回条目、其真实协议及允许的状态。
// 返回值 无。忽略本轮规则范围外的任意值。
func (trace *ModelCallTrace) captureReviewItems(raw []json.RawMessage, action string, statuses []string) {
	trace.DetailTruncated = trace.DetailTruncated || len(raw) > 2*len(catalog)
	for _, data := range raw[:min(len(raw), 2*len(catalog))] {
		var item modelReviewResponseItem
		if json.Unmarshal(data, &item) == nil && slices.Contains(trace.RuleIDs, item.RuleID) &&
			slices.Contains(statuses, item.Status) {
			trace.captureReviewItem(item, action)
		}
	}
}

// captureReviewItem 用途 保留实际回包中单条规则和明确送审字段的发现数。
// 参数 item、action 为规则和状态已筛选的回执以及该回执的原始审核职责。
// 返回值 无。未明确送审的字段只用于规则总量。
func (trace *ModelCallTrace) captureReviewItem(item modelReviewResponseItem, action string) {
	if len(trace.Returned) >= maxModelTraceChecks {
		trace.DetailTruncated = true
		return
	}
	count := len(item.Findings)
	trace.Returned = append(trace.Returned, ModelReviewReceipt{
		RuleID: item.RuleID, Status: item.Status, Action: action, FindingCount: &count,
	})
	type key struct{ field, kind string }
	var ordered []key
	counts := make(map[key]int)
	for _, finding := range item.Findings {
		if !slices.Contains([]string{"defect", "cross_defect", "pending", "compare", "checked"}, finding.Kind) ||
			!trace.requestedReviewField(item.RuleID, finding.Field) {
			continue
		}
		entry := key{finding.Field, finding.Kind}
		if counts[entry] == 0 {
			ordered = append(ordered, entry)
		}
		counts[entry]++
	}
	for _, entry := range ordered {
		if len(trace.Returned) >= maxModelTraceChecks {
			trace.DetailTruncated = true
			return
		}
		count := counts[entry]
		trace.Returned = append(trace.Returned, ModelReviewReceipt{RuleID: item.RuleID,
			Field: entry.field, Status: item.Status, Action: action, Kind: entry.kind, FindingCount: &count})
	}
}

// ProvenInitialCrossChecks 用途 获取首次送审前已有原件依据、且可复用的本地双边比较。
// 参数 plan 为该批次首次送审前保存的本地字段计划。
// 返回值 独立结清的跨材料核对，不含待核、模型补充或推断结果。
func ProvenInitialCrossChecks(plan []AuditSubcheck) []AuditSubcheck {
	return slices.DeleteFunc(settledLocalAuditPlan(plan), func(check AuditSubcheck) bool {
		return pendingCheckAction(check.Key) != "cross_material" || !slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.Quote != "" && ref.Location != ""
		})
	})
}

// requestedReviewField 用途 检查回包字段是否已在发送请求时有独立归属。
// 参数 rule、field 为供应商回包中的规则和字段标识。
// 返回值 精确命中请求明细时为真。
func (trace *ModelCallTrace) requestedReviewField(rule, field string) bool {
	if field == "" {
		return false
	}
	if len(trace.RuleIDs) == 1 && trace.RuleIDs[0] == rule && field == trace.FocusField {
		return true
	}
	return slices.ContainsFunc(trace.PendingChecks, func(check ModelPendingCheck) bool {
		return check.RuleID == rule && check.Field == field
	})
}
