package filingaudit

import "slices"

// MergeLocalChecks 用途 保留模型结果和本地有原件依据的明确缺陷。
// 参数 reviewed、local 分别为模型核验后的结果和同一材料快照中的本地规则结果。
// 返回值 规则目录内的合并结果，模型本轮缺项时保留本地结论供人工核验。
func MergeLocalChecks(reviewed, local []Result) []Result {
	if len(reviewed) == 0 {
		return local
	}
	byRule := make(map[string]Result, len(reviewed))
	for _, check := range reviewed {
		byRule[check.RuleID] = check
	}
	checks := slices.Clone(local)
	for i, rule := range local {
		model, exists := byRule[rule.RuleID]
		if !exists {
			continue
		}
		checks[i] = model
		if rule.Status != "fail" || len(rule.Evidence) == 0 {
			continue
		}
		if model.Status == "fail" {
			checks[i] = mergeProvenIssues(model, rule)
		} else {
			checks[i] = rule
			if model.Status == "manual" && model.Message != invalidEvidenceMessage {
				model.Message = "【待核实】" + model.Message
				checks[i] = mergeProvenIssues(rule, model)
			}
		}
		checks[i].TopologyStatus = model.TopologyStatus
	}
	return checks
}
