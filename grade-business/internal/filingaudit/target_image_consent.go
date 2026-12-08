package filingaudit

import "context"

type targetImageConsentKey struct{}

// WithTargetImageAuthorization 用途 绑定可信批次已经记录的本次完整目标图授权。
// 参数 ctx 为启动或实际执行当前批次的上下文。
// 返回值 已关联本次目标图授权的上下文。
func WithTargetImageAuthorization(ctx context.Context) context.Context {
	return context.WithValue(ctx, targetImageConsentKey{}, true)
}

// TargetImagesAuthorized 用途 确认本次批次有单独记录的目标图外发授权。
// 参数 ctx 为当前批次上下文。
// 返回值 可信批次明确允许两类目标图时为真。
func TargetImagesAuthorized(ctx context.Context) bool {
	ok, _ := ctx.Value(targetImageConsentKey{}).(bool)
	return ok
}
