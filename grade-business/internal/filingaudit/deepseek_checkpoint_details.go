package filingaudit

import "encoding/json"

type checkpointPublicBatch BatchResult

type checkpointBatch struct {
	checkpointPublicBatch
	Details map[string][]reviewFinding `json:"details,omitempty"`
}

// MarshalJSON 用途 将既有审核摘要和完整的逐条发现写入内部检查点。
// 参数 无。
// 返回值 可恢复发现的内部 JSON 及编码错误。
func (batch BatchResult) MarshalJSON() ([]byte, error) {
	stored := checkpointBatch{checkpointPublicBatch: checkpointPublicBatch(batch)}
	for _, check := range batch.Checks {
		if len(check.findings) == 0 {
			continue
		}
		if stored.Details == nil {
			stored.Details = make(map[string][]reviewFinding)
		}
		stored.Details[check.RuleID] = check.findings
	}
	return json.Marshal(stored)
}

// UnmarshalJSON 用途 从内部检查点恢复摘要和完整发现。
// 参数 data 为数据库读取的检查点 JSON。
// 返回值 解码错误，历史无详情检查点保留原摘要。
func (batch *BatchResult) UnmarshalJSON(data []byte) error {
	var stored checkpointBatch
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	*batch = BatchResult(stored.checkpointPublicBatch)
	for i := range batch.Checks {
		item := &batch.Checks[i]
		item.findings = stored.Details[item.RuleID]
	}
	return nil
}
