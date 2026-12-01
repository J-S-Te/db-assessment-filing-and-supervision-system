package implementations

import (
	"strings"
	"time"
	_ "time/tzdata"
)

var shanghai = shanghaiLocation()

// shanghaiLocation 读取嵌入时区数据中的中国上海时区。
// 参数 无。
// 返回值 业务报备所采用的时区。
func shanghaiLocation() *time.Location {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	return location
}

// quotaYear 计算变更提交所属的上海自然年。
// 参数 now 为服务器接受提交的时刻。
// 返回值 中国上海自然年。
func quotaYear(now time.Time) int { return now.In(shanghai).Year() }

// changeQuotaYear 用途为确定变更报备所用的额度年度，补正沿用占用，撤销后按重新提交时计算。
// 参数 now 为本次判断额度的时刻，接收者为已保存的报备。
// 返回值 上海自然年及该报备在该年度是否已经占用额度。
func (record storedRecord) changeQuotaYear(now time.Time) (int, bool) {
	if record.QuotaYear != nil && record.Status != draft && record.Status != withdrawn {
		return *record.QuotaYear, true
	}
	return quotaYear(now), false
}

// planEditDeadline 获取原计划测评开始日期的上海零点。
// 参数 record 为已保存的报备。
// 返回值 计划修订的截止时刻，存量日期无法解析时为空。
func planEditDeadline(record storedRecord) *time.Time {
	start, err := time.ParseInLocation(time.DateOnly, record.PlannedStart, shanghai)
	if err != nil {
		return nil
	}
	return &start
}

// planStarted 判断当前时刻是否达到已保存计划的测评开始日零点。
// 参数 record 为已保存报备，now 为当前业务时刻。
// 返回值 已到开始日时为真。
func planStarted(record storedRecord, now time.Time) bool {
	deadline := planEditDeadline(record)
	return deadline != nil && !now.Before(*deadline)
}

// matchesFilingIdentity 用途 核对已保存报备的备案信息是否与当前关联记录一致。
// 参数 record 为报备快照，filing 为关联备案的当前信息。
// 返回值 备案编号、系统名称和所属单位均一致时为真。
func matchesFilingIdentity(record storedRecord, filing choice) bool {
	return record.FilingNumber == filing.Number && record.SystemName == filing.SystemName &&
		record.OrganizationName == filing.OrganizationName
}

// canAmendSubmittedPlan 检查发起人是否可以修订从未受理的已提交计划。
// 参数 record 为当前记录，operator 为经校验的经办人。
// 返回值 当前状态和发起人满足修订前置条件时为真。
func canAmendSubmittedPlan(record storedRecord, operator string) bool {
	return record.Status == submitted && record.AcceptedAt == nil && record.CreatedBy == operator
}

// canWithdraw 用途为核对发起人、当前报备阶段及撤回时限。
// 参数 record 为当前报备，operator 为当前操作者，now 为操作时刻，institutional 表示机构端办理。
// 返回值 符合撤销条件时为真。
func canWithdraw(record storedRecord, operator string, now time.Time, institutional bool) bool {
	if operator != record.CreatedBy || record.SubmittedAt == nil || now.Before(*record.SubmittedAt) {
		return false
	}
	if institutional {
		// 退回后由发起机构决定是否继续。再次提交开启新一轮受理。
		return record.Status == submitted || record.Status == returned
	}
	if planStarted(record, now) {
		switch record.Status {
		case submitted, initial, final, supervision, returned:
			return true
		}
		return false
	}
	return record.Status == submitted && record.AcceptedAt == nil && now.Before(record.SubmittedAt.Add(withdrawWindow))
}

// correctionPlanClosed 用途为判断退回补正是否受原测评计划开始日期限制。
// 参数 record 为当前报备，now 为操作时刻，institutional 表示机构端办理。
// 返回值 原计划已经开始且当前入口仍受该时限限制时为真。
func correctionPlanClosed(record storedRecord, now time.Time, institutional bool) bool {
	return !institutional && record.Status == returned && planStarted(record, now)
}

// canInstitutionEdit 判断当前机构可否编辑自建草稿、已撤销或退回的报备。
// 参数 record 为已通过归属校验的报备，operator 为服务端确定的机构经办人标记。
// 返回值 报备可编辑并提交时为真。
func canInstitutionEdit(record storedRecord, operator string) bool {
	return (record.Status == returned && !operatorInitiated(record)) ||
		((record.Status == draft || record.Status == withdrawn) && record.CreatedBy == operator)
}

// institutionActions 用途为返回当前机构可执行的动作。
// 参数 record 为已通过归属校验的报备，operator 为机构经办人标记，now 为当前业务时刻。
// 返回值 可在该报备上执行的操作代码。
func institutionActions(record storedRecord, operator string, now time.Time) []string {
	return applicantActions(record, operator, now, canInstitutionEdit(record, operator), true)
}

// applicantActions 用途为汇总报备发起及补正阶段的编辑、提交和撤回动作。
// 参数 record、operator、now 为报备、经办人和办理时刻，editable 表示可编辑草稿或补正，
// institutional 表示机构端办理。
// 返回值 与当前状态、时限和身份一致的可执行操作。
func applicantActions(record storedRecord, operator string, now time.Time, editable, institutional bool) []string {
	actions := []string{}
	if editable && !correctionPlanClosed(record, now, institutional) {
		actions = append(actions, "edit", "submit")
	} else if canAmendSubmittedPlan(record, operator) && !planStarted(record, now) {
		actions = append(actions, "edit")
	}
	if canWithdraw(record, operator, now, institutional) {
		actions = append(actions, "withdraw")
	}
	return actions
}

// canArchive 判断实施报备是否已审核通过且尚未归档。
// 参数 record 为当前实施报备记录。
// 返回值 允许归档时为真。
func canArchive(record storedRecord) bool {
	return record.Status == approved && record.ArchivedAt == nil
}

// nextStatus 用途为按当前审核节点计算操作后的状态，归档沿用已有审核结论。
// 参数 record 为数据库当前记录，action、comment 为命令，operator 和 now 为操作者和时刻，
// institutional 表示机构端办理。
// 返回值 新状态或领域拒绝原因。
func nextStatus(record storedRecord, action, comment, operator string, now time.Time, institutional bool) (string, error) {
	switch action {
	case "submit":
		if correctionPlanClosed(record, now, institutional) {
			return "", errPlanClosed
		}
		if record.Status == draft || record.Status == returned || (institutional && record.Status == withdrawn) {
			return submitted, nil
		}
	case "accept":
		if record.Status == submitted {
			return initial, nil
		}
	case "approve", "return_for_correction":
		if record.Status != initial && record.Status != final && record.Status != supervision {
			return "", errConflict
		}
		if action == "approve" {
			return approved, nil
		}
		if strings.TrimSpace(comment) == "" {
			return "", errComment
		}
		return returned, nil
	case "withdraw":
		if !canWithdraw(record, operator, now, institutional) {
			return "", errWithdrawal
		}
		return withdrawn, nil
	case "archive":
		if canArchive(record) {
			return approved, nil
		}
	default:
		return "", errInvalid
	}
	return "", errConflict
}

// allowedActions 用途为根据记录和服务端时刻提供管理端页面可操作项。
// 参数 record 为数据库当前记录，operator 和 now 为操作人和时刻。
// 返回值 页面操作代码，空结果为非空数组。
func allowedActions(record storedRecord, operator string, now time.Time) []string {
	switch record.Status {
	case draft, returned:
		return applicantActions(record, operator, now, true, false)
	case submitted:
		return append([]string{"accept"}, applicantActions(record, operator, now, false, false)...)
	case initial, final, supervision:
		return append([]string{"approve", "return_for_correction"}, applicantActions(record, operator, now, false, false)...)
	case approved:
		if canArchive(record) {
			return []string{"archive"}
		}
	}
	return []string{}
}
