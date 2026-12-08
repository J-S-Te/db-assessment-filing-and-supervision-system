package filingaudit

import "encoding/json"

type checkpointPublicBatch BatchResult

type checkpointBatch struct {
	checkpointPublicBatch
	Details            map[string][]reviewFinding `json:"details,omitempty"`
	VisualRefocus      topologyRefocusState       `json:"visualRefocus,omitempty"`
	OCRText            string                     `json:"ocrText,omitempty"`
	ComparisonFinished bool                       `json:"comparisonFinished,omitempty"`
	StructuredOnly     []int                      `json:"structuredOnly,omitempty"`
	CheckObservations  map[int][]Evidence         `json:"checkObservations,omitempty"`
	SubcheckDetails    []checkpointSubcheckDetail `json:"subcheckDetails,omitempty"`
	GradeDetails       []checkpointSubcheckDetail `json:"gradeDetails,omitempty"`
	GapDetails         []checkpointGapDetail      `json:"gapDetails,omitempty"`
}

// checkpointSubcheckDetail 保留发布时需要、公开 JSON 无需披露的内部原件范围。
type checkpointSubcheckDetail struct {
	Index              int           `json:"index"`
	Target             Evidence      `json:"target,omitzero"`
	Finding            reviewFinding `json:"finding,omitzero"`
	Partial            bool          `json:"partial,omitempty"`
	CertificateReading string        `json:"certificateReading,omitempty"`
}

type checkpointGapDetail struct {
	Index  int    `json:"index"`
	Rule   string `json:"rule,omitempty"`
	Region string `json:"region,omitempty"`
}

// MarshalJSON 用途 将审核摘要、逐条发现和单图定焦进度写入检查点。
// 参数 无。
// 返回值 可恢复发现的内部 JSON 及编码错误。
func (batch BatchResult) MarshalJSON() ([]byte, error) {
	stored := checkpointBatch{checkpointPublicBatch: checkpointPublicBatch(batch), OCRText: batch.ocrText,
		ComparisonFinished: batch.comparisonFinished, GradeDetails: storeSubcheckDetails(batch.GradeSubchecks)}
	if batch.Coverage != nil {
		stored.SubcheckDetails = storeSubcheckDetails(batch.Coverage.Subchecks)
		for i, gap := range batch.Coverage.Gaps {
			if gap.visualRule != "" || gap.visualRegion != "" {
				stored.GapDetails = append(stored.GapDetails, checkpointGapDetail{i, gap.visualRule, gap.visualRegion})
			}
		}
	}
	if len(batch.Checks) == 1 {
		stored.VisualRefocus = batch.Checks[0].visualRefocus
	}
	for i, check := range batch.Checks {
		if check.structuredOnly {
			stored.StructuredOnly = append(stored.StructuredOnly, i)
		}
		if len(check.topologyObservations) != 0 {
			if stored.CheckObservations == nil {
				stored.CheckObservations = make(map[int][]Evidence)
			}
			stored.CheckObservations[i] = check.topologyObservations
		}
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

// UnmarshalJSON 用途 从内部检查点恢复摘要、逐条发现及单图定焦进度。
// 参数 data 为数据库读取的检查点 JSON。
// 返回值 解码错误，历史无详情检查点保留原摘要。
func (batch *BatchResult) UnmarshalJSON(data []byte) error {
	var stored checkpointBatch
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	*batch = BatchResult(stored.checkpointPublicBatch)
	batch.ocrText = stored.OCRText
	batch.comparisonFinished = stored.ComparisonFinished
	restoreSubcheckDetails(batch.GradeSubchecks, stored.GradeDetails)
	if batch.Coverage != nil {
		restoreSubcheckDetails(batch.Coverage.Subchecks, stored.SubcheckDetails)
		for _, detail := range stored.GapDetails {
			if detail.Index >= 0 && detail.Index < len(batch.Coverage.Gaps) {
				gap := &batch.Coverage.Gaps[detail.Index]
				gap.visualRule, gap.visualRegion = detail.Rule, detail.Region
			}
		}
	}
	for _, i := range stored.StructuredOnly {
		if i >= 0 && i < len(batch.Checks) {
			batch.Checks[i].structuredOnly = true
		}
	}
	if len(batch.Checks) == 1 {
		batch.Checks[0].visualRefocus = stored.VisualRefocus
	}
	for i := range batch.Checks {
		item := &batch.Checks[i]
		item.findings = stored.Details[item.RuleID]
		item.topologyObservations = stored.CheckObservations[i]
	}
	return nil
}

// storeSubcheckDetails 用途 保留影响回执归并的内部字段。
// 参数 checks 为原件核验及模型子项回执。
// 返回值 按原位置索引的内部字段。
func storeSubcheckDetails(checks []AuditSubcheck) []checkpointSubcheckDetail {
	var result []checkpointSubcheckDetail
	for i, check := range checks {
		if check.target != (Evidence{}) || check.finding.Kind != "" || check.partial || check.certificateReading != "" {
			result = append(result, checkpointSubcheckDetail{i, check.target, check.finding,
				check.partial, check.certificateReading})
		}
	}
	return result
}

// restoreSubcheckDetails 用途 恢复发布阶段判断字段归属和适用性的上下文。
// 参数 checks、details 为已反序列化的回执及其内部字段索引。
// 返回值 无。旧记录缺少内部字段时保留原数据。
func restoreSubcheckDetails(checks []AuditSubcheck, details []checkpointSubcheckDetail) {
	for _, entry := range details {
		if entry.Index >= 0 && entry.Index < len(checks) {
			check := &checks[entry.Index]
			check.target, check.finding = entry.Target, entry.Finding
			check.partial, check.certificateReading = entry.Partial, entry.CertificateReading
		}
	}
}
