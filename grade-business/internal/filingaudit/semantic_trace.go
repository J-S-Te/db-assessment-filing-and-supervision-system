package filingaudit

import (
	"encoding/hex"
	"encoding/json"
	"slices"
)

type semanticTraceRequest struct {
	Bundle              checkpointBundle         `json:"semanticBundle"`
	ObjectID            string                   `json:"objectId"`
	Checkpoints         []checkpointRegistration `json:"checkpoints"`
	SubsystemCandidates [][2]string              `json:"subsystem_candidates"`
}

// readSemanticRequest 用途 记录已送给模型的章节包、对象和原子动作。
// 参数 request、sources 为实际请求中的检查点及原文索引。
// 返回值 指定章节包及对象有效时为真，无效或未知文种沿用旧协议。
func (trace *ModelCallTrace) readSemanticRequest(request semanticTraceRequest, sources *[]json.RawMessage) bool {
	if _, known := checkpointBundleReportSections[request.Bundle]; !known || len(request.ObjectID) != 17 ||
		request.ObjectID[0] != 'O' {
		return false
	}
	if _, err := hex.DecodeString(request.ObjectID[1:]); err != nil {
		return false
	}
	trace.SemanticBundle, trace.ObjectID = string(request.Bundle), request.ObjectID
	trace.semanticSourceIDs = reviewTraceSourceIDs(sources)
	for _, sent := range request.Checkpoints {
		trace.appendSemanticCheck(request.Bundle, sent.RuleID, sent.CheckpointID, nil)
	}
	if len(request.SubsystemCandidates) != 0 && request.Bundle == bundleC {
		var sourceIDs []string
		for _, pair := range request.SubsystemCandidates {
			sourceIDs = trace.appendSemanticSourceIDs(sourceIDs, pair[0], pair[1])
		}
		trace.appendSemanticCheck(bundleC, "business_description", reportSubsystemRowField, sourceIDs)
	}
	return true
}

// appendSemanticCheck 用途 将实际发送字段关联到对应的已注册规则和章节。
// 参数 bundle、rule、key 为章节包与规则字段，sourceIDs 为请求显式分配的原文候选编号。
// 返回值 无，同字段重复时仅保留一项发送记录。
func (trace *ModelCallTrace) appendSemanticCheck(bundle checkpointBundle, rule, key string, sourceIDs []string) {
	for _, spec := range checkpointRegistry {
		if spec.Bundle != bundle || spec.RuleID != rule || spec.CheckpointID != key || spec.Mode == codeOnly {
			continue
		}
		if slices.Contains(trace.SubcheckIDs, key) {
			return
		}
		if len(trace.PendingChecks) >= maxModelTraceChecks {
			trace.DetailTruncated = true
			return
		}
		if !slices.Contains(trace.RuleIDs, rule) {
			trace.RuleIDs = append(trace.RuleIDs, rule)
		}
		action := "field"
		if spec.Trigger == onPairedObject {
			action = "cross_material"
		}
		trace.PendingChecks = append(trace.PendingChecks, ModelPendingCheck{RuleID: rule, Field: key,
			ScopeKey: trace.ObjectID, Title: key, Action: action, Mode: string(spec.Mode),
			ReportSection: spec.ReportCheck, SourceIDs: sourceIDs})
		trace.SubcheckIDs = append(trace.SubcheckIDs, key)
		return
	}
}

// appendSemanticSourceIDs 用途 从供应商引用中保留已发送且去重的原文来源编号。
// 参数 existing、candidates 为当前列表和新增候选编号，均不会携带引文。
// 返回值 受数量限制的已知来源编号清单，超限会给台账标记截取。
func (trace *ModelCallTrace) appendSemanticSourceIDs(existing []string, candidates ...string) []string {
	for _, id := range candidates {
		if !trace.semanticSourceIDs[id] || slices.Contains(existing, id) {
			continue
		}
		if len(existing) >= 16 {
			trace.DetailTruncated = true
			return existing
		}
		existing = append(existing, id)
	}
	return existing
}

// captureSemanticReviewResponse 用途 记录供应商回包真实出现的字段和引用，独立于业务验收。
// 参数 raw 为实际回包正文，允许用严格协议现有的 JSON 修复能力读取。
// 返回值 无。无回执、未知字段或未发送的原文编号不会被推断。
func (trace *ModelCallTrace) captureSemanticReviewResponse(raw []byte) {
	job := semanticJob{compact: true, bundle: checkpointBundle(trace.SemanticBundle)}
	for _, check := range trace.PendingChecks {
		job.checks = append(job.checks, checkpointRegistration{CheckpointID: check.Field})
	}
	reply, valid := readSemanticBundleReply(raw, job)
	if !valid {
		return
	}
	for _, check := range trace.PendingChecks {
		trace.captureSemanticCheckReply(check, reply)
	}
}

// captureSemanticCheckReply 用途 按单个检查点记录事实、模型判断及通过码的协议类型。
// 参数 check、reply 为实际送审字段和已解码的供应商回包。
// 返回值 无。已返回通过码不作为业务校验通过。
func (trace *ModelCallTrace) captureSemanticCheckReply(check ModelPendingCheck, reply semanticReply) {
	if facts, ok := reply.Facts[check.Field]; ok {
		var sources []string
		for _, raw := range facts {
			var fact semanticFact
			if json.Unmarshal(raw, &fact) == nil {
				sources = trace.appendSemanticSourceIDs(sources, fact.SourceID)
			}
		}
		trace.appendSemanticReviewReceipt(check, "facts", "", sources, nil)
	}
	if item, ok := reply.Checks[check.Field]; ok {
		judgment := item.legacyItem()
		number := len(judgment.Findings)
		trace.appendSemanticReviewReceipt(check, "checks", item.Status, trace.semanticCheckSources(judgment), &number)
	}
	if slices.Contains(reply.PassedCodes, check.Field) {
		trace.appendSemanticReviewReceipt(check, "passed_codes", "pass", nil, nil)
	}
	if check.Field == reportSubsystemRowField && reply.SubsystemRows != nil {
		var sources []string
		for _, row := range reply.SubsystemRows {
			sources = trace.appendSemanticSourceIDs(sources, row...)
		}
		trace.appendSemanticReviewReceipt(check, "subsystem_rows", "", sources, nil)
	}
}

// semanticCheckSources 用途 收集合规编号的判断引文、发现佐证及因果论据。
// 参数 item 为供应商给出的原始判断，尚未进行业务验收。
// 返回值 只含本轮已发送的真实编号，保留原有顺序。
func (trace *ModelCallTrace) semanticCheckSources(item aiItem) []string {
	var ids []string
	for _, ref := range item.Evidence {
		ids = trace.appendSemanticSourceIDs(ids, ref.SourceID)
	}
	for _, finding := range item.Findings {
		for _, ref := range finding.Evidence {
			ids = trace.appendSemanticSourceIDs(ids, ref.SourceID)
		}
	}
	if item.Causal != nil {
		ids = trace.appendSemanticSourceIDs(ids, item.Causal.Subject.SourceID,
			item.Causal.Degree.SourceID, item.Causal.Consequence.SourceID)
	}
	return ids
}

// appendSemanticReviewReceipt 用途 添加有上限的供应商原始回执摘要。
// 参数 check、category、reported、ids、count 为实际发送字段、回包类型、状态、来源与发现数。
// 返回值 无。供应商自报状态单独展示，不能替代后端校验状态。
func (trace *ModelCallTrace) appendSemanticReviewReceipt(check ModelPendingCheck, category, reported string,
	ids []string, count *int,
) {
	if len(trace.Returned) >= maxModelTraceChecks {
		trace.DetailTruncated = true
		return
	}
	if !slices.Contains([]string{"pass", "fail", "manual", "not_applicable"}, reported) {
		reported = ""
	}
	trace.Returned = append(trace.Returned, ModelReviewReceipt{RuleID: check.RuleID, Field: check.Field,
		Status: "returned", ReceiptType: category, ReportedStatus: reported, SourceIDs: ids, FindingCount: count})
}

// RestoreSemanticContent 用途 根据旧调用已有的完整脱敏正文还原发送和供应商回包摘要。
// 参数 content 为同备案、同批次、同物理调用已落库的脱敏正文，允许为空。
// 返回值 在未存在结构化台账且已记录严格语义请求时为真，无原文或验证结论写回。
func (trace *ModelCallTrace) RestoreSemanticContent(content *ModelCallContent) bool {
	if content == nil || content.RequestTruncated || trace.SemanticBundle != "" ||
		len(trace.PendingChecks) != 0 || len(trace.Returned) != 0 {
		return false
	}
	for _, message := range slices.Backward(content.Request) {
		if message.Role != "user" || len(message.Text) > modelCallTextLimit {
			continue
		}
		var request struct {
			semanticTraceRequest
			Sources *[]json.RawMessage `json:"sources"`
		}
		if json.Unmarshal([]byte(message.Text), &request) != nil ||
			!trace.readSemanticRequest(request.semanticTraceRequest, request.Sources) {
			continue
		}
		if content.ResponseTruncated {
			trace.DetailTruncated = true
		} else if len(content.Response) <= modelCallTextLimit {
			trace.captureSemanticReviewResponse([]byte(content.Response))
		}
		return true
	}
	return false
}
