package filingaudit

import (
	"slices"
	"strings"
)

// unsupportedConclusionMessage 说明结论因缺少可直接核对的原件依据而降为待核实。
const unsupportedConclusionMessage = "缺少可直接核对的原件依据，请人工核实。"

// HasDirectQuote 用途 判断单条依据是否带有可直接核对的原件引文。
// 参数 无。
// 返回值 有非空引文且不是纯图像定位时为真。
func (ref Evidence) HasDirectQuote() bool {
	return ref.Kind != "image_location" && strings.TrimSpace(ref.Quote) != ""
}

// HasDirectQuote 用途 判断一组依据里是否至少有一条可直接核对的原件引文。
// 参数 evidence 为结论或问题的来源清单。
// 返回值 至少一条满足单条判定时为真。
func HasDirectQuote(evidence []Evidence) bool {
	return slices.ContainsFunc(evidence, Evidence.HasDirectQuote)
}

// EnforceEvidenceBoundResults 用途 把没有可直接核对原件引文的通过、不通过或不适用结论降为待核实。
// 参数 results 为已合并本地与模型结论的规则结果。
// 返回值 同一批结果；缺少引文的确定性结论改为 manual，并保留原说明。
// 约束：仅图像位置或批准说明不算可直接核对的文字依据。
func EnforceEvidenceBoundResults(results []Result) []Result {
	for index := range results {
		check := &results[index]
		switch check.Status {
		case "pass", "fail", "not_applicable":
		default:
			continue
		}
		if hasAuditProof(*check) {
			continue
		}
		check.Status = "manual"
		message := strings.TrimSpace(strings.TrimRight(check.Message, "。"))
		if message == "" {
			check.Message = unsupportedConclusionMessage
			continue
		}
		if strings.Contains(message, unsupportedConclusionMessage) {
			check.Message = message + "。"
			continue
		}
		check.Message = message + "；" + unsupportedConclusionMessage
	}
	return results
}
