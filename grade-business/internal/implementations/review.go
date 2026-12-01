package implementations

import (
	"context"
	"slices"
	"time"

	"grade-business/internal/access"
)

// regulatorImplementationAction 判断一个命令是否属于辖区报备审核操作。
// 参数 action 为实施报备命令名。
// 返回值 监管员具有该命令的角色权限时为真。
func regulatorImplementationAction(action string) bool {
	switch action {
	case "accept", "approve", "return_for_correction":
		return true
	}
	return false
}

// checkImplementationReview 核对实施报备命令是否符合当前会话的监管权限。
// 参数 ctx 携带实际会话，action 为提交、审核等业务命令。
// 返回值 允许操作时为空，越权时返回权限错误。
func checkImplementationReview(ctx context.Context, action string) error {
	actor, _ := access.Current(ctx)
	if actor.Role == access.Regulator && !regulatorImplementationAction(action) {
		return errPermission
	}
	if action == "approve" && (actor.ID == "" || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator)) {
		return errPermission
	}
	return nil
}

// setReviewActions 生成管理端待办及当前账号可以执行的报备动作。
// 参数 ctx 携带会话，record 为当前报备，operator 为经办标记，now 为业务时刻。
// 返回值 无。
func setReviewActions(ctx context.Context, record *storedRecord, operator string, now time.Time) {
	record.AllowedActions = allowedActions(*record, operator, now)
	record.AllowedActions = slices.DeleteFunc(record.AllowedActions, func(action string) bool {
		return checkImplementationReview(ctx, action) != nil
	})
}
