package filingaudit

import (
	"slices"
	"time"
)

// PruneObservation 是一次本地规则求值得到的全部剪枝观测，供计量与灰度使用。
// 参数 无；由 ObservePruneCandidates 填充。
// 返回值 仅作为值对象，不改变任何模型调用或发布结果。
type PruneObservation struct {
	Determined []PruneCandidate
	Strict     []PruneCandidate
	Candidates []PruneCandidate
}

// callSitePrunable 用途 调用前剪枝门槛：只接受不依赖另一份材料配对的规则。
// 参数 result 为本地规则结论。
// 返回值 严格可剪枝且属于本批允许本地结清的规则时为真；跨材料规则即使双边有据也保留模型复核。
func callSitePrunable(result Result) bool {
	return slices.Contains(localDeterministicRules, result.RuleID) && strictlyPrunable(result)
}

// ObservePruneCandidates 用途 单次求值同时产出「已结清」「可调用前剪枝」「可本地结清」三组观测。
// 参数 docs、unit、asOf 与 Evaluate 相同。
// 返回值 三组候选，顺序均与规则目录一致；语义与三个独立导出函数完全一致。
func ObservePruneCandidates(docs []Document, unit Unit, asOf time.Time) PruneObservation {
	results := Evaluate(docs, unit, asOf)
	var observation PruneObservation
	for _, result := range results {
		candidate := PruneCandidate{RuleID: result.RuleID, Result: result}
		if locallyDetermined(result) {
			observation.Determined = append(observation.Determined, candidate)
		}
		if callSitePrunable(result) {
			observation.Strict = append(observation.Strict, candidate)
		}
		if slices.Contains(localDeterministicRules, result.RuleID) && locallyDetermined(result) {
			observation.Candidates = append(observation.Candidates, candidate)
		}
	}
	return observation
}
