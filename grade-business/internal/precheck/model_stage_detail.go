package precheck

import (
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
)

// modelStageItems 用途 按实际发出的规则、动作、字段及原件范围累计物理请求。
// 参数 calls 为本节点筛出的所有有发送证据的请求。
// 返回值 按首次发送顺序排列的独立动作。
func modelStageItems(calls []stageDetailCall) []StageDetailItem {
	items := []StageDetailItem{}
	index := make(map[string]int)
	for _, call := range calls {
		exact := make(map[string]bool, len(call.PendingChecks))
		for _, check := range call.PendingChecks {
			exact[check.RuleID] = true
			appendModelStageItem(&items, index, call, check)
		}
		for _, rule := range call.RuleIDs {
			if !exact[rule] {
				appendModelStageItem(&items, index, call, filingaudit.ModelPendingCheck{RuleID: rule})
			}
		}
	}
	return items
}

// appendModelStageItem 用途 向已有动作追加一次独立的实际请求。
// 参数 items、index 为结果及索引，call、check 为可复核的调用和该调用的一项动作。
// 返回值 无。同一物理请求的重复动作只计一次。
func appendModelStageItem(items *[]StageDetailItem, index map[string]int,
	call stageDetailCall, check filingaudit.ModelPendingCheck,
) {
	id := strings.Join([]string{"ai", check.RuleID, check.Field, check.ScopeKey, check.Action}, "/")
	i, exists := index[id]
	if !exists {
		item := StageDetailItem{ID: id, RuleID: check.RuleID, Field: check.Field, ScopeKey: check.ScopeKey,
			Action: check.Action, Title: publicDetailMessage(check.Title), Executor: "ai", Status: "sent"}
		if item.Title == "" {
			item.Title = detailRuleTitle(check.RuleID, check.Field)
		}
		i = len(*items)
		index[id] = i
		*items = append(*items, item)
	}
	item := &(*items)[i]
	if !slices.Contains(item.CallIDs, call.ID) {
		item.CallIDs = append(item.CallIDs, call.ID)
		count := len(item.CallIDs)
		item.RequestCount = &count
	}
}

// publishedRuleItems 用途 展示现有公开结论，按已保存的业务来源标注可判定的发布结果。
// 参数 job 为批次终态结论，独立于供应商的回包记录。
// 返回值 公开结果。整案使用 AI 时，规则来源仍需字段问题记录证明。
func publishedRuleItems(job Job) []StageDetailItem {
	items := make([]StageDetailItem, 0, len(job.Checks)+len(job.Issues))
	for _, check := range job.Checks {
		item := StageDetailItem{ID: "result/" + check.RuleID, RuleID: check.RuleID,
			Title: detailRuleTitle(check.RuleID, ""), Executor: "unknown",
			Status: check.Status, Message: publicDetailMessage(check.Message)}
		if job.Source == "local_rules" {
			item = codeDetailItem(item.ID, item.RuleID, "", "", item.Title, item.Status, item.Message)
		}
		items = append(items, item)
	}
	for _, issue := range job.Issues {
		item := StageDetailItem{ID: "issue/" + issue.ID, RuleID: issue.RuleID, Field: issue.Field,
			Title: detailRuleTitle(issue.RuleID, ""), Executor: "unknown",
			Status: issue.Status, Message: publicDetailMessage(issue.Message)}
		switch issue.Source {
		case "local_rules":
			item = codeDetailItem(item.ID, item.RuleID, item.Field, "", item.Title, item.Status, item.Message)
		case "deepseek":
			item.Executor = "ai"
		}
		items = append(items, item)
	}
	return items
}

// linkPublishedStageMessages 用途 给终审字段展示证据能独立定位的已发布说明。
// 参数 items、calls、job 为同一终审节点的动作、模型回执及已发布批次。
// 返回值 无。只有已校验的返回字段和唯一原件范围能关联公开说明。
func linkPublishedStageMessages(items []StageDetailItem, calls []stageDetailCall, job Job) {
	if job.Coverage == nil || len(job.Issues) == 0 {
		return
	}
	for i := range items {
		item := &items[i]
		if item.Field == "" || item.ScopeKey == "" {
			continue
		}
		var messages []string
		for _, issue := range job.Issues {
			if issue.Source != "deepseek" || issue.Message == "" || issue.RuleID != item.RuleID ||
				issue.Field != item.Field || !matchesPublishedScope(*item, issue, job.Coverage.Subchecks) {
				continue
			}
			if slices.ContainsFunc(calls, func(call stageDetailCall) bool {
				return hasValidatedStageReceipt(call, *item, issue.Kind)
			}) {
				message := publicDetailMessage(issue.Message)
				if !slices.Contains(messages, message) {
					messages = append(messages, message)
				}
			}
		}
		item.Message = strings.Join(messages, "\n")
	}
}

// matchesPublishedScope 用途 借助字段的正式原件依据匹配唯一已发布范围。
// 参数 item、issue、checks 为已发送的字段、已发布问题及发布时的逐字段证据。
// 返回值 问题只能对应到当前字段的同一原件范围时为真。
func matchesPublishedScope(item StageDetailItem, issue filingaudit.Issue, checks []filingaudit.AuditSubcheck) bool {
	found := false
	for _, check := range checks {
		if check.RuleID != item.RuleID || check.Key != item.Field ||
			!slices.ContainsFunc(check.Evidence, func(ref filingaudit.Evidence) bool {
				return ref.AttachmentID != "" && ref.Location != "" && ref.Quote != "" &&
					slices.Contains(issue.Evidence, ref)
			}) {
			continue
		}
		if check.ScopeKey != item.ScopeKey {
			return false
		}
		found = true
	}
	return found
}

// hasValidatedStageReceipt 用途 验证同一调用中实际返回了唯一范围的该字段和发现分类。
// 参数 call、item、kind 为实际调用、被关联字段及发布后保留的问题分类。
// 返回值 调用通过校验、归于当前动作且返回相同字段分类时为真。
func hasValidatedStageReceipt(call stageDetailCall, item StageDetailItem, kind string) bool {
	if call.Validation != "valid" || !slices.Contains(item.CallIDs, call.ID) {
		return false
	}
	if slices.ContainsFunc(call.PendingChecks, func(check filingaudit.ModelPendingCheck) bool {
		return check.RuleID == item.RuleID && check.Field == item.Field && check.ScopeKey != item.ScopeKey
	}) {
		return false
	}
	return slices.ContainsFunc(call.Returned, func(receipt filingaudit.ModelReviewReceipt) bool {
		return receipt.RuleID == item.RuleID && receipt.Field == item.Field && receipt.Kind == kind
	})
}

// detailRuleTitle 用途 用公开规则目录给已有请求或回执补充可读标题。
// 参数 rule、field 是来自业务台账的规则和可选字段标识。
// 返回值 公开规则的标题，历史未知规则沿用规则标识。
func detailRuleTitle(rule, field string) string {
	if field != "" {
		return field
	}
	if rule == filingaudit.LegacyIdentityRuleID {
		return filingaudit.LegacyIdentityRuleTitle
	}
	for _, entry := range filingaudit.Rules() {
		if entry.ID == rule {
			return entry.Title
		}
	}
	if rule == "" {
		return "公开审核结果"
	}
	return rule
}

// publicDetailMessage 用途 复用现行发布脱敏，避免详情转发完整个人号码。
// 参数 value 为已经通过业务发布或本地审核形成的文本。
// 返回值 适合现有备案审核界面展示的文字。
func publicDetailMessage(value string) string {
	return filingaudit.RedactIssue(filingaudit.Issue{Message: value}).Message
}
