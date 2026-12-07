package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const windowLedgerProtocol = "text-window-ledger-v2"
const documentWindowDuty = "independent_window_review"

// WindowReviewCoverage 保存一个分块的原文、共同阅读关系及审核义务的脱敏回执。
type WindowReviewCoverage struct {
	WindowID              string                   `json:"windowId"`
	MaterialDigest        string                   `json:"materialDigest"`
	MainContextDigest     string                   `json:"mainContextDigest"`
	RelationsDigest       string                   `json:"relationsDigest"`
	WindowNumber          int                      `json:"windowNumber"`
	Duty                  string                   `json:"duty"`
	AttachmentID          string                   `json:"attachmentId,omitempty"`
	FileName              string                   `json:"fileName,omitempty"`
	ScopeID               string                   `json:"scopeId,omitempty"`
	First                 string                   `json:"first,omitempty"`
	Last                  string                   `json:"last,omitempty"`
	NeededTableRelations  int                      `json:"neededTableRelations,omitempty"`
	SentTableRelations    int                      `json:"sentTableRelations,omitempty"`
	MissingTableRelations int                      `json:"missingTableRelations,omitempty"`
	Obligations           []WindowReviewObligation `json:"obligations"`
}

// WindowReviewObligation 保存一个实际请求协议中的必审项以及独立的执行和业务状态。
type WindowReviewObligation struct {
	RuleID           string `json:"ruleId"`
	SubcheckID       string `json:"subcheckId,omitempty"`
	ScopeDigest      string `json:"scopeDigest,omitempty"`
	Planned          bool   `json:"planned"`
	ContextSent      bool   `json:"contextSent"`
	Parsed           bool   `json:"parsed"`
	Verified         bool   `json:"verified"`
	Outcome          string `json:"outcome,omitempty"`
	SentAttempts     int    `json:"sentAttempts,omitempty"`
	PartialContexts  int    `json:"partialContexts,omitempty"`
	LegacyCheckpoint bool   `json:"legacyCheckpoint,omitempty"`
}

type windowLedgerPayload struct {
	Rules            []Rule                  `json:"rules"`
	Unit             Unit                    `json:"unit"`
	Sources          []promptSource          `json:"sources"`
	Window           *reviewWindow           `json:"window"`
	LocalChecks      []localAuditPromptCheck `json:"localChecks"`
	PendingChecks    []ModelPendingCheck     `json:"pendingChecks"`
	GradeObligations []gradeObligation       `json:"gradeObligations"`
}

type windowLedgerTracker struct {
	mu            sync.Mutex
	coverage      WindowReviewCoverage
	unit          Unit
	meta          reviewWindow
	sources       []preparedSource
	truncated     bool
	grades        []windowGradeObligation
	gradeFindings []reviewFinding
}

type windowLedgerRequestKey struct{}
type windowLedgerHTTPKey struct{}

type windowLedgerRequest struct {
	tracker *windowLedgerTracker
	rules   []Rule
	local   []localAuditPromptCheck
	pending []ModelPendingCheck
}

type windowLedgerHTTP struct {
	call     *windowLedgerRequest
	written  bool
	matched  bool
	complete bool
}

// newWindowLedgerTracker 用途 从原件和原有窗口路由登记必审项及其同时阅读范围。
// 参数 snapshot、lines、sources、meta 为原件版本、原文主范围、预期出处及共同阅读语境，unit、rules、truncated 为名录、待审项和裁剪状态。
// 返回值 当前窗口的台账记录器和摘要计算错误。
func newWindowLedgerTracker(snapshot string, lines []Line, sources []preparedSource, meta reviewWindow,
	unit Unit, rules []Rule, grades []windowGradeObligation, truncated bool,
) (*windowLedgerTracker, error) {
	mainDigest, err := fingerprint(lines)
	if err != nil {
		return nil, err
	}
	relationInput := []any{meta.Table, meta.TableContext}
	if meta.hasTableRelationships() {
		relationInput = append(relationInput, windowTableRelationsProtocol, meta.MergedTableContext, meta.MissingTableRelations)
	}
	relations, err := fingerprint(relationInput...)
	if err != nil {
		return nil, err
	}
	windowID, err := fingerprint(windowLedgerProtocol, documentWindowDuty, snapshot, mainDigest,
		relations, meta, maskedUnit(unit), sourcePrompts(sources))
	if err != nil {
		return nil, err
	}
	tracker := &windowLedgerTracker{unit: maskedUnit(unit), meta: meta, sources: sources, truncated: truncated,
		coverage: WindowReviewCoverage{WindowID: windowID, MaterialDigest: snapshot,
			MainContextDigest: mainDigest, RelationsDigest: relations, WindowNumber: meta.Number, Duty: documentWindowDuty,
			NeededTableRelations:  meta.mergedTableRelationCount() + meta.MissingTableRelations,
			MissingTableRelations: meta.MissingTableRelations}}
	for _, rule := range rules {
		tracker.coverage.Obligations = append(tracker.coverage.Obligations,
			WindowReviewObligation{RuleID: rule.ID, Planned: true})
	}
	if len(windowGradeSpecs(grades, rules)) != 0 {
		tracker.grades = grades
		for _, grade := range grades {
			digest, err := fingerprint(grade.anchors)
			if err != nil {
				return nil, err
			}
			tracker.coverage.Obligations = append(tracker.coverage.Obligations, WindowReviewObligation{
				RuleID: "protection_level", SubcheckID: grade.spec.ID, ScopeDigest: digest, Planned: true,
			})
		}
	}
	return tracker, nil
}

// withWindowLedgerRequest 用途 关联本次首发或补查的独立规则范围和应同时发出的本地职责提示。
// 参数 ctx、tracker、rules、local、pending 为上下文、窗口台账、规则及代码已核和 AI 待核动作。
// 返回值 可由实际 HTTP 请求和回包更新的调用上下文。
func withWindowLedgerRequest(ctx context.Context, tracker *windowLedgerTracker, rules []Rule,
	local []localAuditPromptCheck, pending []ModelPendingCheck,
) context.Context {
	return context.WithValue(ctx, windowLedgerRequestKey{}, &windowLedgerRequest{tracker: tracker, rules: rules, local: local, pending: pending})
}

// observeDocumentWindowRequest 用途 在 HTTP 成功写出请求后登记实际发出的规则、原文和共同阅读语境。
// 参数 ctx、request、wire 为当前审核任务、实际 HTTP 请求及首发或纠错后的完整请求体。
// 返回值 带发送观察器的原请求，等待租约或额度失败时不会产生已送审记录。
func observeDocumentWindowRequest(ctx context.Context, request *http.Request, wire []byte) *http.Request {
	call, _ := ctx.Value(windowLedgerRequestKey{}).(*windowLedgerRequest)
	if call == nil {
		return request
	}
	payload, ok := windowLedgerWirePayload(wire)
	matched := ok && call.matches(payload)
	attempt := &windowLedgerHTTP{call: call, matched: matched,
		complete: matched && call.tracker.meta.MissingTableRelations == 0}
	trace := httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil && ok {
			attempt.recordSend(payload.Rules)
		}
	}}
	requestContext := context.WithValue(request.Context(), windowLedgerHTTPKey{}, attempt)
	return request.WithContext(httptrace.WithClientTrace(requestContext, &trace))
}

// windowLedgerWirePayload 用途 读取首发及纠错请求中实际发送的窗口审核消息。
// 参数 wire 为 Chat Completions 请求体。
// 返回值 已解码的窗口消息及是否能够定位完整初始消息。
func windowLedgerWirePayload(wire []byte) (windowLedgerPayload, bool) {
	var request struct {
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
	}
	if json.Unmarshal(wire, &request) != nil || len(request.Messages) < 2 || request.Messages[1].Role != "user" {
		return windowLedgerPayload{}, false
	}
	var parts []aiContent
	if json.Unmarshal(request.Messages[1].Content, &parts) != nil || len(parts) != 1 || parts[0].Type != "text" {
		return windowLedgerPayload{}, false
	}
	var payload windowLedgerPayload
	err := json.Unmarshal([]byte(parts[0].Text), &payload)
	return payload, err == nil && payload.Window != nil
}

// matches 用途 对照本轮实际发送的原文、表头、名录、规则和本地职责清单。
// 参数 payload 为实际 HTTP 消息中的脱敏输入，call 为本轮事先规划的同组义务。
// 返回值 完整共同阅读范围已经以相同方式发送时为真。
func (call *windowLedgerRequest) matches(payload windowLedgerPayload) bool {
	tracker := call.tracker
	if tracker.truncated || !slices.Equal(call.rules, payload.Rules) {
		return false
	}
	want, _ := fingerprint(tracker.meta, tracker.unit, sourcePrompts(tracker.sources), call.local, call.pending,
		windowGradeSpecs(tracker.grades, call.rules))
	got, _ := fingerprint(payload.Window, payload.Unit, payload.Sources, payload.LocalChecks,
		payload.PendingChecks, payload.GradeObligations)
	return want != "" && want == got
}

// recordSend 用途 在实际 HTTP 出站时登记各项的完整或不完整上下文及发送次数。
// 参数 rules 为实际发送的规则，attempt 为当前 HTTP 尝试及其共同阅读范围。
// 返回值 无。
func (attempt *windowLedgerHTTP) recordSend(rules []Rule) {
	tracker := attempt.call.tracker
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	attempt.written = true
	if attempt.matched {
		tracker.coverage.SentTableRelations = tracker.meta.mergedTableRelationCount()
	}
	for index := range tracker.coverage.Obligations {
		entry := &tracker.coverage.Obligations[index]
		if !slices.ContainsFunc(rules, func(rule Rule) bool { return entry.RuleID == rule.ID }) {
			continue
		}
		entry.SentAttempts++
		if attempt.complete {
			entry.ContextSent = true
		} else {
			entry.PartialContexts++
		}
	}
}

// observeDocumentWindowResponse 用途 将实际回包的结构完整性与证据核验分别写入窗口台账。
// 参数 ctx、raw 为当前模型请求上下文和原始 JSON 回包。
// 返回值 无。回包、原件文本和业务对象名不进入台账。
func observeDocumentWindowResponse(ctx context.Context, raw []byte) {
	attempt, _ := ctx.Value(windowLedgerHTTPKey{}).(*windowLedgerHTTP)
	if attempt == nil {
		return
	}
	call := attempt.call
	tracker := call.tracker
	parsed, unexpected := parsedWindowObligations(raw, call.rules)
	checks, _ := validateScopedItems(raw, tracker.sources, call.rules)
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if !attempt.written {
		return
	}
	tracker.observeGradeReceipts(raw, call.rules, attempt.complete)
	for _, check := range checks {
		index := slices.IndexFunc(tracker.coverage.Obligations, func(entry WindowReviewObligation) bool {
			return entry.RuleID == check.RuleID && entry.SubcheckID == ""
		})
		item, ok := parsed[check.RuleID]
		if index < 0 || !ok {
			continue
		}
		entry := &tracker.coverage.Obligations[index]
		entry.Parsed = true
		outcome := windowVerifiedOutcome(check, tracker.sources)
		if attempt.complete && !unexpected && outcome != "" && windowResponseClaimsInScope(item, tracker.sources) {
			entry.Verified, entry.Outcome = true, outcome
		}
	}
}

// parsedWindowObligations 用途 只登记实际回包中规则标识唯一且具有合法状态和说明的条目。
// 参数 raw、rules 为模型原始 JSON 及本次规则。
// 返回值 可独立解析的必审项及是否出现无归属的条目。重复条目全部移出。
func parsedWindowObligations(raw []byte, rules []Rule) (map[string]aiItem, bool) {
	var response struct{ Items []json.RawMessage }
	if json.Unmarshal(raw, &response) != nil || len(response.Items) > 2*len(catalog) {
		return nil, true
	}
	items := make(map[string]aiItem, len(response.Items))
	seen := make(map[string]bool, len(response.Items))
	unexpected := false
	for _, entry := range response.Items {
		var item aiItem
		if json.Unmarshal(entry, &item) != nil ||
			!slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == item.RuleID }) {
			unexpected = true
			continue
		}
		if seen[item.RuleID] {
			delete(items, item.RuleID)
			continue
		}
		seen[item.RuleID] = true
		validStatus := item.Status == "manual" || item.Status == "pass" || item.Status == "fail" ||
			item.Status == "not_applicable" && item.RuleID == "filing_certificate"
		message := strings.TrimSpace(item.Message)
		if validStatus && message != "" && utf8.RuneCountInString(message) <= 800 {
			items[item.RuleID] = item
		}
	}
	return items, unexpected
}

// windowResponseClaimsInScope 用途 用正式发布的归属校验核对窗口主结论和独立发现。
// 参数 item、sources 为结构化回包条目与本轮发送的原文和定位。
// 返回值 回执全部使用本窗口可用引文且独立发现可由相应规则处理时为真。
func windowResponseClaimsInScope(item aiItem, sources []preparedSource) bool {
	if len(item.Findings) > 64 {
		return false
	}
	index := indexPreparedSources(sources)
	routedCitations := make(map[aiCitation]bool)
	for _, finding := range item.Findings {
		fillGroupShortQuotes(finding.Evidence, index)
		if routed, handled := verifyRoutedAuditFact(item.RuleID, finding, index); handled {
			if routed.ForRule == "" || !windowFindingCitationsInScope(item.RuleID, routed.ForRule, finding.Evidence, index) {
				return false
			}
			for _, citation := range finding.Evidence {
				routedCitations[citation] = true
			}
			continue
		}
		if !windowFindingCitationsInScope(item.RuleID, item.RuleID, finding.Evidence, index) {
			return false
		}
		if _, verified := verifiedFinding(item.RuleID, finding, index); !verified {
			return false
		}
	}
	fillGroupShortQuotes(item.Evidence, index)
	return !slices.ContainsFunc(item.Evidence, func(citation aiCitation) bool {
		return !routedCitations[citation] && !modelCitationInRule(item.RuleID, citation, index[citation.SourceID])
	})
}

// windowFindingCitationsInScope 用途 排除错引文并允许已归属事项引用其主责提供的同窗口出处。
// 参数 rule、owner 为回包规则和实际主责，citations、index 为发现引文及本窗送审出处。
// 返回值 每条引文将在回包规则或其已验证归属内时为真。
func windowFindingCitationsInScope(rule, owner string, citations []aiCitation,
	index map[string]preparedSource,
) bool {
	return !slices.ContainsFunc(citations, func(citation aiCitation) bool {
		source, found := index[citation.SourceID]
		return !found || !modelCitationInRule(rule, citation, source) &&
			!modelCitationInRule(owner, citation, source)
	})
}

// windowVerifiedOutcome 用途 应用窗口证据作用域核查并区分有效业务待核及技术结果缺项。
// 参数 check、sources 为候选结论及同一窗口实际供应的原文范围。
// 返回值 可保留的业务状态，无法验证当前窗口依据时为空。
func windowVerifiedOutcome(check Result, sources []preparedSource) string {
	if check.RuleID == "" || strings.TrimSpace(check.Message) == "" ||
		IsIncompleteRuleMessage(check.Message) || check.Message == invalidEvidenceMessage {
		return ""
	}
	for _, ref := range check.Evidence {
		if !slices.ContainsFunc(sources, func(source preparedSource) bool {
			if source.Prompt.RuleID != "" && !source.Prompt.supportsRule(check.RuleID) {
				return false
			}
			displayed := ref
			displayed.Quote = strings.TrimSuffix(ref.Quote, "…")
			return comparisonSourceContains(displayed)(source)
		}) {
			return ""
		}
	}
	switch check.Status {
	case "manual":
		return "business_pending"
	case "pass", "fail", "not_applicable":
		if hasAuditProof(check) {
			return check.Status
		}
	}
	return ""
}

// receipts 用途 生成窗口台账的稳定副本，便于存储分组、材料和批次结果。
// 参数 rules 为当前检查点涉及的规则，nil 表示整个窗口。
// 返回值 只包含摘要、标识、状态与次数的窗口台账。
func (tracker *windowLedgerTracker) receipts(rules []Rule) []WindowReviewCoverage {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	coverage := tracker.coverage
	coverage.Obligations = slices.Clone(coverage.Obligations)
	if rules != nil {
		coverage.Obligations = slices.DeleteFunc(coverage.Obligations, func(entry WindowReviewObligation) bool {
			return !slices.ContainsFunc(rules, func(rule Rule) bool { return entry.RuleID == rule.ID })
		})
	}
	return []WindowReviewCoverage{coverage}
}

// complete 用途 判断当前窗口计划内的义务是否都完成实际上下文和结果核验。
// 参数 无，tracker 为分块运行中的台账。
// 返回值 此窗没有未履行的模型义务时为真。
func (tracker *windowLedgerTracker) complete() bool {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	return !tracker.truncated && tracker.meta.MissingTableRelations == 0 &&
		!slices.ContainsFunc(tracker.coverage.Obligations, func(entry WindowReviewObligation) bool {
			return !entry.Verified
		})
}

// verifiedRuleCoverage 用途 只将本窗已完整校验的规则记入下一窗的复用范围。
// 参数 checks 为窗口合并的规则结果，可能包含已验证项和局部结论。
// 返回值 可复用的原文结论。某条规则的缺项不影响其他规则。
func (tracker *windowLedgerTracker) verifiedRuleCoverage(checks []Result) []Result {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	verified := make(map[string]bool, len(checks))
	for _, entry := range tracker.coverage.Obligations {
		if windowDutyGap(entry) != "" {
			verified[entry.RuleID] = false
		} else if _, exists := verified[entry.RuleID]; !exists {
			verified[entry.RuleID] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(checks), func(check Result) bool {
		return !verified[check.RuleID]
	})
}

// restore 用途 核对同一窗口的检查点来源和有效结果，并恢复历史已实际发送状态。
// 参数 saved、rules 为检查点及其预期规则，历史检查点无台账时只接受同窗口可重新核验的结论。
// 返回值 可以继续沿用的规则结论及与当前窗口是否匹配。
func (tracker *windowLedgerTracker) restore(saved BatchResult, rules []Rule) ([]Result, bool) {
	var stored WindowReviewCoverage
	if len(saved.WindowLedger) != 0 {
		stored = saved.WindowLedger[0]
		if len(saved.WindowLedger) != 1 || stored.WindowID != tracker.coverage.WindowID {
			return nil, false
		}
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	tracker.coverage.SentTableRelations = max(tracker.coverage.SentTableRelations, stored.SentTableRelations)
	for i := range tracker.coverage.Obligations {
		entry := &tracker.coverage.Obligations[i]
		if index := slices.IndexFunc(stored.Obligations, func(previous WindowReviewObligation) bool {
			return previous.RuleID == entry.RuleID && previous.SubcheckID == entry.SubcheckID
		}); index >= 0 {
			previous := stored.Obligations[index]
			if entry.ScopeDigest == previous.ScopeDigest {
				*entry = previous
				if entry.SubcheckID != "" && entry.Verified {
					tracker.restoreGradeFinding(entry, saved.Checks)
				}
			}
		}
	}
	var accepted []Result
	for _, check := range saved.Checks {
		if !slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == check.RuleID }) {
			continue
		}
		outcome := windowVerifiedOutcome(check, tracker.sources)
		if outcome == "" || tracker.truncated || tracker.meta.MissingTableRelations != 0 {
			continue
		}
		index := slices.IndexFunc(stored.Obligations, func(entry WindowReviewObligation) bool {
			return entry.RuleID == check.RuleID && entry.SubcheckID == ""
		})
		legacy := len(saved.WindowLedger) == 0
		if !legacy && (index < 0 || !stored.Obligations[index].Verified) {
			continue
		}
		if check.RuleID == "protection_level" && slices.ContainsFunc(tracker.coverage.Obligations, func(entry WindowReviewObligation) bool {
			return entry.SubcheckID != "" && !entry.Verified
		}) {
			continue
		}
		accepted = append(accepted, check)
		if legacy {
			tracker.restoreLegacyObligation(check.RuleID, outcome)
		}
	}
	return accepted, true
}

// restoreLegacyObligation 用途 对没有新台账的旧检查点保留已完成义务和可区分的历史溯源。
// 参数 ruleID、outcome 为根据旧检查点的本窗口逻辑键和结果复核的规则及状态，调用时已持锁。
// 返回值 无。
func (tracker *windowLedgerTracker) restoreLegacyObligation(ruleID, outcome string) {
	for i := range tracker.coverage.Obligations {
		entry := &tracker.coverage.Obligations[i]
		if entry.RuleID == ruleID && entry.SubcheckID == "" {
			entry.LegacyCheckpoint = true
			entry.ContextSent, entry.Parsed, entry.Verified = true, true, true
			entry.Outcome = outcome
		}
	}
}

type windowLedgerCheckpoint struct {
	rules    []Rule
	previous []WindowReviewObligation
}

type windowLedgerGroupStore struct {
	ReviewCheckpoints
	tracker     *windowLedgerTracker
	checkpoints map[string]*windowLedgerCheckpoint
}

// newWindowLedgerGroupStore 用途 给窗口半组和预算不足时使用的逐规则检查点绑定同一原文台账。
// 参数 store、scope、group、rules、tracker 为原有存储、窗口指纹、半组、全组规则及运行台账。
// 返回值 可验证对应半组及单项检查点的存储包装和键计算错误。
func newWindowLedgerGroupStore(store ReviewCheckpoints, scope string, group ruleGroup, rules []Rule,
	tracker *windowLedgerTracker,
) (*windowLedgerGroupStore, error) {
	key, err := ruleGroupCheckpointKey(scope, group)
	if err != nil {
		return nil, err
	}
	checkpoints := map[string]*windowLedgerCheckpoint{key: {rules: rules}}
	for index, rule := range rules {
		single := group
		single.rules = []string{rule.ID}
		key, err := ruleGroupCheckpointKey(scope, single)
		if err != nil {
			return nil, err
		}
		checkpoints[key] = &windowLedgerCheckpoint{rules: rules[index : index+1]}
	}
	return &windowLedgerGroupStore{ReviewCheckpoints: store, tracker: tracker, checkpoints: checkpoints}, nil
}

// Load 用途 从半组或单项检查点复用范围一致的结果，并恢复各项执行状态。
// 参数 ctx、key 为当前审核上下文和检查点键。
// 返回值 可在同一上下文复用的检查点、命中状态和存储错误。
func (store *windowLedgerGroupStore) Load(ctx context.Context, key string) (BatchResult, bool, error) {
	saved, hit, err := store.ReviewCheckpoints.Load(ctx, key)
	checkpoint := store.checkpoints[key]
	if err != nil || !hit || checkpoint == nil {
		return saved, hit, err
	}
	checks, same := store.tracker.restore(saved, checkpoint.rules)
	if same && len(saved.WindowLedger) == 1 {
		checkpoint.previous = saved.WindowLedger[0].Obligations
	}
	saved.Checks = checks
	return saved, same, nil
}

// Save 用途 在已有半组和单项检查点同步保存对应台账，不增加持久化请求。
// 参数 ctx、key、result 为审核上下文、检查点键及审核结果。
// 返回值 检查点存储错误。
func (store *windowLedgerGroupStore) Save(ctx context.Context, key string, result BatchResult) error {
	if checkpoint := store.checkpoints[key]; checkpoint != nil {
		if len(windowGradeSpecs(store.tracker.grades, checkpoint.rules)) != 0 {
			result.Checks = store.tracker.appendGradeFindings(result.Checks)
		}
		result.WindowLedger = store.tracker.receipts(checkpoint.rules)
		ledger := &result.WindowLedger[0]
		for _, previous := range checkpoint.previous {
			if !slices.ContainsFunc(ledger.Obligations, func(entry WindowReviewObligation) bool {
				return previous.RuleID == entry.RuleID && previous.SubcheckID == entry.SubcheckID
			}) {
				ledger.Obligations = append(ledger.Obligations, previous)
			}
		}
	}
	return store.ReviewCheckpoints.Save(ctx, key, result)
}
