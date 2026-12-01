package filingaudit

import "encoding/json"

// outputBudget 用途为按阶段读取显式输出额度，未设置时沿用通用配置。
// 参数 phase 为材料类别或汇总阶段。
// 返回值 本次调用的最大输出 token 数。
func (d *DeepSeek) outputBudget(phase string) int {
	switch phase {
	case report:
		if d.config.ReportMaxTokens > 0 {
			return d.config.ReportMaxTokens
		}
	case SummarizingReview:
		if d.config.SummaryMaxTokens > 0 {
			return d.config.SummaryMaxTokens
		}
	}
	return d.config.MaxTokens
}

// increaseOutputBudget 用途为重试一次输出截断，保留原件及校验协议并精简生成内容。
// 参数 wire 为首次已构建的 Chat Completions 请求。
// 返回值 增加输出额度的请求，或请求序列化错误。
func (d *DeepSeek) increaseOutputBudget(wire []byte) ([]byte, error) {
	var request completionInput
	if err := json.Unmarshal(wire, &request); err != nil {
		return nil, err
	}
	limit := d.config.RetryMaxTokens
	if limit == 0 {
		limit = 65536
	}
	request.MaxTokens = max(request.MaxTokens, limit)
	if prompt, ok := request.Messages[0].Content.(string); ok {
		request.Messages[0].Content = prompt + "\n重试输出：保留要求的完整 JSON 和规则项，理由只写结论、关键依据与待复核事项。证据只引用必要短句，省略重复说明。"
	}
	return json.Marshal(request)
}
