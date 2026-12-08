package filingaudit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
)

var ErrReviewCheckpoint = errors.New("审核检查点访问失败")

// ReviewCheckpoints 用途 在同一备案与规则快照内重用经过当前证据校验的审核结果。
type ReviewCheckpoints interface {
	Load(context.Context, string) (BatchResult, bool, error)
	Save(context.Context, string, BatchResult) error
	BeforeRequest(context.Context) error
}

const checkpointProtocol = "filing-precheck-evidence-v14"
const summaryMergeVersion = "local-audit-rule-parity-v24"

// checkpointKeys 用途 按完整输入生成独立的材料及整批指纹。
// 参数 docs 为按原件位置解析的本批材料，unit 为同次读取的名录信息。
// 返回值 整批指纹、按当前材料顺序排列的单件指纹及编码错误。
func (d *DeepSeek) checkpointKeys(docs []Document, unit Unit) (string, []string, error) {
	common, err := fingerprint(checkpointProtocol, d.config.Model, d.config.MaxTokens, d.config.ReportMaxTokens,
		d.config.SummaryMaxTokens, d.config.RetryMaxTokens, auditSystemPrompt, Rules(), unit)
	if err == nil && d.config.maxTokensExplicit && d.config.MaxTokens == defaultDeepSeekConfig().MaxTokens {
		common, err = fingerprint(common, "explicit-output-budget")
	}
	if err == nil && d.config.PruneLocalRules {
		common, err = fingerprint(common, "prune-local-rules")
	}
	if err == nil && d.config.ObjectScopedSources {
		common, err = fingerprint(common, "object-scoped-sources-v1")
	}
	if err == nil && slices.ContainsFunc(docs, func(doc Document) bool {
		return doc.Kind == report && len(reportSubsystemRows(doc)) != 0
	}) {
		common, err = fingerprint(common, "r03-subsystem-row-receipts-v1")
	}
	if err != nil {
		return "", nil, err
	}
	keys := make([]string, len(docs))
	var topologyInputs []any
	for index, doc := range docs {
		keys[index], err = fingerprint("document", common, d.config.DocumentReasoningEffort,
			documentReviewPrompt, documentSpecialtyPrompt(doc.Kind), doc)
		local := slices.DeleteFunc(slices.Clone(d.localAuditPlan), func(check AuditSubcheck) bool {
			return localCrossMaterialCheck(check) ||
				check.Evidence[0].materialKey() != doc.materialKey()
		})
		if err == nil && doc.Kind == report && len(reportProtectionRationale(doc)) != 0 {
			keys[index], err = fingerprint(keys[index], protectionRationaleVersion)
		}
		if err == nil && len(local) != 0 {
			keys[index], err = fingerprint(keys[index], localAuditScopeVersion, local)
		}
		if err != nil {
			return "", nil, err
		}
		if d.imageTextVersion != "" && slices.ContainsFunc(doc.Images, func(image Image) bool {
			return image.Approved && isReportTopology(doc, image)
		}) {
			topologyInputs = append(topologyInputs, index, originalImageTextProtocol, d.imageTextVersion)
		}
		if hints := topologyOCRSources(doc, nil); len(hints) != 0 {
			// 标签只影响图文续审和整批缓存，可继续复用材料独立审核。
			topologyInputs = append(topologyInputs, index, hints)
		}
	}
	batchInputs := []any{"batch", common, d.config.ReasoningEffort, summaryReviewPrompt,
		comparisonCheckpointVersion, summaryMergeVersion, windowCoverageVersion, windowLedgerProtocol, keys}
	if d.config.ReuseVerifiedGradeEvidence {
		batchInputs = append(batchInputs, gradeDependencyVersion, gradePairingVersion)
	}
	if d.config.RequireGradeObligationReceipts || d.config.TrialWindowOutputBudget || d.config.TrialWindowRelationships ||
		d.config.OptimizeTerminalSummary || d.config.RequireTerminalObligationReceipts {
		batchInputs = append(batchInputs, gradeContractVersion, d.Profile())
	}
	if slices.ContainsFunc(docs, func(doc Document) bool {
		return doc.Kind == report && slices.ContainsFunc(doc.Lines, func(line Line) bool {
			section, _ := reportDataHeading(line.Text)
			return section != ""
		})
	}) {
		batchInputs = append(batchInputs, reportDataContextVersion)
	}
	if slices.ContainsFunc(docs, func(doc Document) bool {
		return doc.Kind == form && slices.ContainsFunc(doc.Images, filingCertificateVisualTarget)
	}) {
		batchInputs = append(batchInputs, certificateVisualScopeVersion)
	}
	cross := slices.DeleteFunc(slices.Clone(d.localAuditPlan), func(check AuditSubcheck) bool {
		return !localCrossMaterialCheck(check)
	})
	if len(cross) != 0 {
		batchInputs = append(batchInputs, localCrossAuditScopeVersion, cross)
	}
	batch, err := fingerprint(append(batchInputs, topologyInputs...)...)
	return batch, keys, err
}

// fingerprint 用途 以分隔编码计算审核内容指纹，持久化仅使用摘要。
// 参数 values 为参与匹配的材料、名录或审核协议。
// 返回值 SHA-256 十六进制摘要及输入编码错误。
func fingerprint(values ...any) (string, error) {
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for _, value := range values {
		if err := encoder.Encode(value); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// materialFingerprint 用途为区分合订材料的检查点并兼容历史分件指纹。
// 参数 scopeID 为可选的材料范围标识，values 为原先的核验输入。
// 返回值 所属范围的摘要或输入编码错误。
func materialFingerprint(scopeID string, values ...any) (string, error) {
	if scopeID != "" {
		values = append(values, scopeID)
	}
	return fingerprint(values...)
}

// summaryFingerprint 用途为绑定合订材料终审检查点及其可信原件出处。
// 参数 profile、wire、sources 为审核配置、实际输入及按同一编号提交的出处。
// 返回值 汇总检查点摘要或输入编码错误。
func summaryFingerprint(profile string, wire []byte, sources []preparedSource) (string, error) {
	values := []any{checkpointProtocol, "summary", profile, wire}
	for _, source := range sources {
		if source.Ref.ScopeID != "" {
			values = append(values, source.Ref)
		}
	}
	return fingerprint(values...)
}

// reusableChecks 用途 确认检查项完整，避免复用因模型证据无效而降级的结果。
// 参数 checks 为原有证据检查完成后的逐项结论。
// 返回值 允许持久复用时返回真。
func reusableChecks(checks []Result) bool {
	return reusableRuleChecks(checks, catalog)
}

// reusableRuleChecks 核对检查点结果覆盖当前材料的全部适用规则。
// 参数 checks、rules 为已核验结果和当前适用范围。
// 返回值 规则完整、排序正确且证据未被判无效时为真。
func reusableRuleChecks(checks []Result, rules []Rule) bool {
	if len(checks) != len(rules) {
		return false
	}
	for index, check := range checks {
		if check.RuleID != rules[index].ID || check.Message == invalidEvidenceMessage {
			return false
		}
	}
	return true
}
