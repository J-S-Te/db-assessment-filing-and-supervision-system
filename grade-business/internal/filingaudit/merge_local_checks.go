package filingaudit

import (
	"slices"
	"strings"
)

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
		if model.RuleID == "assets" {
			preserveMergedTopology(&checks[i], model)
		}
	}
	return checks
}

// preserveMergedTopology 用途 保留局部资产缺陷以外已经取得的图像和图文核对结果。
// 参数 merged、model 为采用本地缺陷的结果和经过校验的模型资产结论。
// 返回值 无，只有同份报告的图文共同支持时才保留已核对说明。
func preserveMergedTopology(merged *Result, model Result) {
	evidence := slices.Clone(merged.Evidence)
	observed := make(map[materialKey]bool)
	for _, ref := range model.Evidence {
		if (ref.Kind == "image" || ref.Kind == "image_location") && !slices.Contains(evidence, ref) {
			evidence = append(evidence, ref)
		}
		if ref.Kind == "image" && ref.Quote != "" {
			observed[ref.materialKey()] = true
		}
	}
	merged.Evidence = evidence
	text := slices.DeleteFunc(slices.Clone(model.Evidence), func(ref Evidence) bool {
		return ref.Kind != "" || ref.Quote == "" || !observed[ref.materialKey()]
	})
	if len(text) == 0 {
		return
	}
	lines := strings.Split(merged.Message, "\n")
	for _, line := range protectionMessageLines(model.Message) {
		if strings.HasPrefix(line, "【已核对】") && strings.Contains(line, "拓扑") && !slices.Contains(lines, line) {
			lines = append(lines, line)
			for _, ref := range text {
				if !slices.Contains(evidence, ref) {
					evidence = append(evidence, ref)
				}
			}
		}
	}
	merged.Message, merged.Evidence = strings.Join(lines, "\n"), evidence
}
