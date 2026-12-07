package filingaudit

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
)

const serverItemPrompt = "\n若有 serverItems，所列规则的报告单件结果已由服务端核验。" +
	"items 仅返回其余规则，全部已核验时返回空数组。" +
	"仍须按 rules 及 serverComparisons 完成尚未核验的跨材料比较。"

type followupReportReuseKey struct{}

type followupReportReuse struct {
	mu     sync.Mutex
	report materialKey
	items  map[string]Result
	dirty  bool
}

// loadFollowupReportReuse 用途 按本轮双边原件及规则范围恢复缺少比较的独立报告结果。
// 参数 ctx、store、scope、doc 为执行上下文、检查点存储、会话指纹和当前报告。
// 返回值 带可复用报告结果的上下文、检查点键及读取错误。
func loadFollowupReportReuse(ctx context.Context, store ReviewCheckpoints, scope string,
	doc Document,
) (context.Context, string, error) {
	reuse := &followupReportReuse{report: doc.materialKey(), items: make(map[string]Result)}
	ctx = context.WithValue(ctx, followupReportReuseKey{}, reuse)
	if store == nil {
		return ctx, "", nil
	}
	key, err := fingerprint(comparisonCheckpointVersion, scope, "independent-report-results")
	if err != nil {
		return ctx, "", err
	}
	saved, found, err := store.Load(ctx, key)
	if err != nil || !found {
		return ctx, key, err
	}
	for _, item := range saved.Checks {
		if reusableIndependentReport(item, reuse.report) {
			reuse.items[item.RuleID] = item
		}
	}
	return ctx, key, nil
}

// scopeFollowupReportReuse 用途 将可复用的报告结果从模型单件待审范围移出。
// 参数 ctx、input 为当前会话上下文和实际发送范围。
// 返回值 与该请求逐项对应的既有报告结果。
func scopeFollowupReportReuse(ctx context.Context, input *reviewFollowup) []Result {
	reuse, _ := ctx.Value(followupReportReuseKey{}).(*followupReportReuse)
	if reuse == nil || input.Stage != "cross_check" {
		return nil
	}
	reuse.mu.Lock()
	defer reuse.mu.Unlock()
	items := orderedRules(reuse.items, input.Rules)
	input.ServerItems = nil
	for _, item := range items {
		input.ServerItems = append(input.ServerItems, item.RuleID)
	}
	return items
}

// rememberUnpairedReportResults 用途 在比较缺项时保留已经有可信原件的独立报告结论。
// 参数 ctx、items、comparisons 为续审上下文、当次模型单件结果和有效的比较结果。
// 返回值 无。报告和比较均完成的规则继续由原有完整规则检查点管理。
func rememberUnpairedReportResults(ctx context.Context, items []Result, comparisons map[string]Result) {
	reuse, _ := ctx.Value(followupReportReuseKey{}).(*followupReportReuse)
	if reuse == nil {
		return
	}
	reuse.mu.Lock()
	defer reuse.mu.Unlock()
	for _, item := range items {
		comparison := comparisons[item.RuleID]
		if (comparison.RuleID == "" || comparison.Message == invalidEvidenceMessage) &&
			reuse.items[item.RuleID].RuleID == "" && reusableIndependentReport(item, reuse.report) {
			reuse.items[item.RuleID] = item
			reuse.dirty = true
		}
	}
}

// saveFollowupReportReuse 用途 在跨材料续审中断时持久化已核的报告结果。
// 参数 ctx、store、key 为当前会话、检查点存储及原件指纹绑定的报告检查点键。
// 返回值 存储错误；没有新增报告结果时直接返回。
func saveFollowupReportReuse(ctx context.Context, store ReviewCheckpoints, key string) error {
	reuse, _ := ctx.Value(followupReportReuseKey{}).(*followupReportReuse)
	if reuse == nil || store == nil || key == "" {
		return nil
	}
	reuse.mu.Lock()
	if !reuse.dirty {
		reuse.mu.Unlock()
		return nil
	}
	items := orderedRules(reuse.items, catalog)
	reuse.mu.Unlock()
	return store.Save(ctx, key, BatchResult{Checks: items})
}

// reusableIndependentReport 用途 验证结果有当前报告的独立证据，视觉与尚未核清事项继续正常审核。
// 参数 result、doc 为已校验的候选报告结论及该件原件身份。
// 返回值 有实质报告证据且没有未结事项时为真。
func reusableIndependentReport(result Result, doc materialKey) bool {
	if result.CrossMaterial || result.Status != "pass" && result.Status != "fail" ||
		!hasModelRuleDecision(result) ||
		containsOne(result.Message, []string{"待核", "待复核", "需人工", "仍需核实"}) ||
		result.RuleID == "assets" || result.RuleID == "seals" ||
		result.RuleID == "filing_certificate" || result.RuleID == "classification_date" {
		return false
	}
	return !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
		return ref.Kind != "" || ref.materialKey() != doc || ref.Location == ""
	}) && !slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
		return finding.Kind == "pending" || finding.Kind == "compare"
	})
}

// repairMissingComparison 用途 在单规则纠错时只询问缺失比较，复用本轮刚核验的报告结果。
// 参数 ctx、wire、sources 为当前会话、原请求与可引用原文，comparisons、results 为本地比较和结果。
// 返回值 只变更已核验范围的纠错方案，没有新增报告证据时为空。
func repairMissingComparison(ctx context.Context, wire []byte, sources []preparedSource,
	comparisons []Result, results *[]Result,
) *followupEvidenceRepair {
	var request completionInput
	if json.Unmarshal(wire, &request) != nil || len(request.Messages) != 4 {
		return nil
	}
	var scope reviewFollowup
	body, _ := request.Messages[3].Content.(string)
	if json.Unmarshal([]byte(body), &scope) != nil || len(scope.Rules) != 1 {
		return nil
	}
	prior := len(scope.ServerItems)
	reused := scopeFollowupReportReuse(ctx, &scope)
	if len(reused) <= prior {
		return nil
	}
	scope.PendingChecks = slices.DeleteFunc(scope.PendingChecks, func(check ModelPendingCheck) bool {
		return check.Action != "cross_material" && slices.Contains(scope.ServerItems, check.RuleID)
	})
	encoded, err := json.Marshal(scope)
	if err != nil {
		return nil
	}
	request.Messages[3].Content = string(encoded)
	wire, err = json.Marshal(request)
	if err != nil {
		return nil
	}
	wire, err = correctiveFollowupWire(wire, false)
	if err != nil || len(wire) == 0 {
		return nil
	}
	return &followupEvidenceRepair{wire: wire, validate: func(raw []byte) (bool, error) {
		var err error
		*results, err = validateFollowupWithServerResults(ctx, raw, sources, true,
			scope.Rules, reused, comparisons)
		return hasInvalidReviewEvidence(*results), err
	}}
}

// scopeFollowupVerifiedReportItems 用途 为已有双边单位比较的请求补入已确证的独立报告单位核对。
// 参数 ctx、input、doc、unit、sources 为续审上下文、模型范围、同版报告、绑定单位和当前证据。
// 返回值 可以直接复用的报告结果，其他规则仍使用原有的模型与检查点。
func scopeFollowupVerifiedReportItems(ctx context.Context, input *reviewFollowup, doc Document,
	unit Unit, sources []preparedSource) []Result {
	items := scopeFollowupReportReuse(ctx, input)
	if !slices.Contains(input.ServerComparisons, UnitInformationRuleID) ||
		slices.Contains(input.ServerItems, UnitInformationRuleID) {
		return items
	}
	if item, ok := plannedUnitReportCheck(doc, unit, sources); ok {
		input.ServerItems = append(input.ServerItems, item.RuleID)
		return append(items, item)
	}
	return items
}
