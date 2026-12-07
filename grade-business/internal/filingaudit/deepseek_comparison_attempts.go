package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
)

type comparisonAttemptMaterialKey struct{}

var errUnchangedComparisonEvidence = errors.New("当前跨材料证据已补查，尚无不同的核验输入")

// comparisonAttemptKey 用途 为同一批次、双边原件和请求正文生成证据拒绝标记。
// 参数 ctx、stage、wire、store 为本批任务、阶段、实际模型负载与现有检查点。
// 返回值 仅持久化批次内可独立补查的单规则请求有键，其他请求仍沿用既有流程。
func comparisonAttemptKey(ctx context.Context, stage string, wire []byte, store ReviewCheckpoints) (string, error) {
	job, _ := ctx.Value(summaryOutputResumeJobKey{}).(string)
	if job == "" || store == nil || stage != ComparingMaterials {
		return "", nil
	}
	var request completionInput
	if json.Unmarshal(wire, &request) != nil || len(request.Messages) != 4 {
		return "", nil
	}
	var input reviewFollowup
	payload, ok := request.Messages[3].Content.(string)
	if !ok || json.Unmarshal([]byte(payload), &input) != nil || len(input.Rules) != 1 {
		return "", nil
	}
	scope, _ := ctx.Value(comparisonAttemptMaterialKey{}).(string)
	return fingerprint(checkpointProtocol, "rejected-comparison-wire-v1", job, scope, wire)
}

// withComparisonAttemptMaterials 用途 按同一批次实际附件和范围绑定请求去重。
// 参数 ctx、report、forms 为当前任务、报告和实际候选备案表。
// 返回值 携带稳定材料范围的上下文，不使用可能因续领变动的组检查点键。
func withComparisonAttemptMaterials(ctx context.Context, report Document, forms []reviewedDocument) context.Context {
	identities := []string{auditTraceMaterial(report)}
	for _, form := range forms {
		identities = append(identities, auditTraceMaterial(form.doc))
	}
	key, _ := fingerprint(identities)
	return context.WithValue(ctx, comparisonAttemptMaterialKey{}, key)
}

// exhaustedComparisonAttemptKey 用途 保存同一首发已完成证据纠正但仍未通过的标记。
// 参数 firstKey 为原请求持久化指纹。
// 返回值 可供后续领取直接保留技术缺项的标记，原请求无指纹时为空。
func exhaustedComparisonAttemptKey(firstKey string) string {
	if firstKey == "" {
		return ""
	}
	return usageDigest([]byte("comparison-evidence-exhausted:" + firstKey))
}

// comparisonCanStillRetry 用途 当只有相同跨材料请求已拒绝时结束自动续领。
// 参数 err 为整批阶段错误，可能同时存在其他可恢复的缺项。
// 返回值 仍存在其他可改变的恢复路径时为真。
func comparisonCanStillRetry(err error) bool {
	return !errors.Is(err, errUnchangedComparisonEvidence) || errors.Is(err, modelIncomplete) ||
		errors.Is(err, modelInvalid) || errors.Is(err, modelOutputLimit) ||
		errors.Is(err, modelUnavailable) || errors.Is(err, modelRateLimited)
}

// loadComparisonAttempt 用途 识别已经收到但被证据校验拒绝的相同请求。
// 参数 ctx、key、store 为任务、实际请求身份和持久化检查点。
// 返回值 命中表示不得再发相同正文，存储错误交由原有租约处理。
func loadComparisonAttempt(ctx context.Context, key string, store ReviewCheckpoints) (bool, error) {
	if key == "" {
		return false, nil
	}
	_, hit, err := store.Load(ctx, key)
	if err != nil {
		return false, errors.Join(ErrReviewCheckpoint, err)
	}
	return hit, nil
}

// saveRejectedComparisonAttempt 用途 保存已收到的确定性证据校验拒绝。
// 参数 ctx、key、store 为任务、实际请求身份和检查点。
// 返回值 存储错误。标记不含模型回包或业务结论。
func saveRejectedComparisonAttempt(ctx context.Context, key string, store ReviewCheckpoints) error {
	if key == "" || ctx.Err() != nil {
		return nil
	}
	if err := store.Save(ctx, key, BatchResult{}); err != nil {
		return errors.Join(ErrReviewCheckpoint, err)
	}
	return nil
}
