package precheck

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"grade-business/internal/filingaudit"
)

// auditSnapshotKey 用途 生成与附件排列顺序无关的整案模型回执缓存键。
// 参数 materials、unit、profile、targetImages 为原件、名录、模型档案及本批整图授权。
// 返回值 SHA-256 键。历史附件缺少原件摘要时返回空，沿用细粒度检查点。
func auditSnapshotKey(materials []Material, unit filingaudit.Unit, profile string, targetImages bool) string {
	if len(materials) == 0 {
		return ""
	}
	ordered := slices.Clone(materials)
	slices.SortFunc(ordered, func(a, b Material) int { return cmp.Compare(a.ID, b.ID) })
	for _, item := range ordered {
		if item.ID == "" || len(item.Digest) != 2*sha256.Size {
			return ""
		}
		if _, err := hex.DecodeString(item.Digest); err != nil {
			return ""
		}
	}
	input, _ := json.Marshal([]any{"llm_deterministic_cache_v1", ordered, filingaudit.AuditMatrixDigest(),
		unitFingerprint(unit), profile, targetImages})
	digest := sha256.Sum256(input)
	return hex.EncodeToString(digest[:])
}

// assessAuditSnapshot 用途 持久化整个输入快照的模型回执，不能替代本轮 Go 验证和结果发布。
// 参数 ctx、model、docs、materials、unit 为本批执行环境和输入，progress 为任务进度。
// 返回值 已保存或本次取得的结构化回执及执行错误。
func (run *aiExecution) assessAuditSnapshot(ctx context.Context, model checkpointedAssessor,
	docs []filingaudit.Document, materials []Material, unit filingaudit.Unit, progress filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	key := auditSnapshotKey(materials, unit, run.service.profile(), run.targetImages)
	if key == "" {
		return model.AssessWithCheckpoints(ctx, docs, unit, progress, run)
	}
	cached, hit, err := run.Load(ctx, key)
	if err != nil {
		return cached, err
	}
	if hit {
		return cached, progress(filingaudit.ReviewingMaterials, cached.Materials, len(docs))
	}
	result, err := model.AssessWithCheckpoints(ctx, docs, unit, progress, run)
	if err != nil || result.RecoverableReviewGap() != nil || len(result.Checks) == 0 {
		return result, err
	}
	if err := run.BeforeRequest(ctx); err != nil {
		return result, err
	}
	return result, run.Save(ctx, key, result)
}
