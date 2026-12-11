package filingaudit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// usageMetricsKey 保存本轮前置剪枝与预筛的累计估算。
type usageMetricsKey struct{}

// WithUsageMetrics 用途 把本批次的剪枝规则数和预筛节省 Token 注入模型用量记录。
func WithUsageMetrics(ctx context.Context, prunedRules, savedTokens int64) context.Context {
	return context.WithValue(ctx, usageMetricsKey{}, [2]int64{prunedRules, savedTokens})
}

func applyUsageMetrics(ctx context.Context, usage *Usage) {
	metrics, _ := ctx.Value(usageMetricsKey{}).([2]int64)
	if usage == nil || metrics == [2]int64{} {
		return
	}
	usage.PrunedRulesCount, usage.SavedTokensEst = metrics[0], metrics[1]
}

// Usage 保存一次模型 HTTP 调用的状态和可核验计量。
// Reported 指供应商给出了可信的输入与输出总量，CacheReported 表示缓存细分也可用。
type Usage struct {
	Model, RequestID, Stage, Outcome  string
	FinishReason, Validation          string
	ReasoningEffort                   string
	HTTPStatus                        int
	DurationMS                        int64
	Reported, CacheReported           bool
	PromptTokens, CacheHitTokens      int64
	CacheMissTokens, CompletionTokens int64
	ReasoningTokens                   int64
	PrunedRulesCount                  int64
	SavedTokensEst                    int64
	Trace                             *ModelCallTrace
	Content                           *ModelCallContent `json:"-"`
}

// ModelCallTrace 将审核范围、实际 HTTP 调用和重试关联起来，只保存元数据。
type ModelCallTrace struct {
	CallID                string               `json:"callId,omitempty"`
	ScopeKey              string               `json:"scopeKey,omitempty"`
	InputDigest           string               `json:"inputDigest,omitempty"`
	RuleGroup             string               `json:"ruleGroup,omitempty"`
	CallKind              string               `json:"callKind,omitempty"`
	SemanticBundle        string               `json:"semanticBundle,omitempty"`
	ObjectID              string               `json:"objectId,omitempty"`
	Window                int                  `json:"window,omitempty"`
	WindowCount           int                  `json:"windowCount,omitempty"`
	RuleIDs               []string             `json:"ruleIds,omitempty"`
	PendingChecks         []ModelPendingCheck  `json:"pendingChecks,omitempty"`
	Returned              []ModelReviewReceipt `json:"returned,omitempty"`
	DetailTruncated       bool                 `json:"detailTruncated,omitempty"`
	SubcheckIDs           []string             `json:"subcheckIds,omitempty"`
	FocusField            string               `json:"focusField,omitempty"`
	Attempt               int                  `json:"attempt,omitempty"`
	RetryReason           string               `json:"retryReason,omitempty"`
	ValidationReason      string               `json:"validationReason,omitempty"`
	MaxTokens             int                  `json:"maxTokens,omitempty"`
	SlotWaitMS            int64                `json:"slotWaitMs,omitempty"`
	StartedUnixMS         int64                `json:"startedUnixMs,omitempty"`
	RequestSentUnixMS     int64                `json:"requestSentUnixMs,omitempty"`
	TextInputBytes        *int                 `json:"textInputBytes,omitempty"`
	EvidenceSourceCount   *int                 `json:"evidenceSourceCount,omitempty"`
	ImageCount            int                  `json:"imageCount,omitempty"`
	ReasoningReported     bool                 `json:"reasoningReported,omitempty"`
	GradeDependency       string               `json:"gradeDependency,omitempty"`
	DependencyDigest      string               `json:"dependencyDigest,omitempty"`
	LogicalTaskID         string               `json:"logicalTaskId,omitempty"`
	ReadContextDigest     string               `json:"readContextDigest,omitempty"`
	ReadyUnixMS           int64                `json:"readyUnixMs,omitempty"`
	SlotAcquiredUnixMS    int64                `json:"slotAcquiredUnixMs,omitempty"`
	FirstBodyUnixMS       int64                `json:"firstBodyUnixMs,omitempty"`
	ResponseEndedUnixMS   int64                `json:"responseEndedUnixMs,omitempty"`
	ValidationEndedUnixMS int64                `json:"validationEndedUnixMs,omitempty"`
	TerminalDateRoute     string               `json:"terminalDateRoute,omitempty"`
	GlobalWaitMS          int64                `json:"globalWaitMs,omitempty"`
	GlobalAdmissionID     string               `json:"globalAdmissionId,omitempty"`
	GlobalSlotUnixMS      int64                `json:"globalSlotUnixMs,omitempty"`
	MaterialDigest        string               `json:"materialDigest,omitempty"`
	Dependencies          []string             `json:"dependencies,omitempty"`
	EarlyComparison       bool                 `json:"earlyComparison,omitempty"`
	VisualSources         []ModelVisualSource  `json:"visualSources,omitempty"`
	PrunedRulesCount      int64                `json:"prunedRulesCount,omitempty"`
	SavedTokensEst        int64                `json:"savedTokensEst,omitempty"`
	semanticSourceIDs     map[string]bool
}

// recordVisualValidationReason 用途 记录视觉回包的固定校验分类。
// 参数 reason 为后端定义的分类代码，不含供应商回包或原件内容。
// 返回值 无。仅对已有计量跟踪的视觉请求记录。
func (usage *Usage) recordVisualValidationReason(reason string) {
	if usage.Stage == ObservingImages && usage.Trace != nil {
		usage.Trace.ValidationReason = reason
	}
}

// ModelVisualSource 记录动态视觉裁切及本地脱敏结果，不保存图像或原文。
type ModelVisualSource struct {
	RuleID         string `json:"ruleId,omitempty"`
	Location       string `json:"location,omitempty"`
	OriginalDigest string `json:"originalDigest,omitempty"`
	Dynamic        bool   `json:"dynamic,omitempty"`
	PixelRedacted  bool   `json:"pixelRedacted,omitempty"`
	MaskedRegions  int    `json:"maskedRegions,omitempty"`
}

type usageContextKey uint8

const (
	usageObserverKey usageContextKey = iota
	usageStageKey
	usageTraceKey
	usageCallKindKey
	maxUsageTokens = 10_000_000
)

// WithUsageObserver 注册当前审核范围内的模型调用计量观察器。
// 参数 ctx 为审核上下文，observe 为接收调用元数据的同步回调。
// 返回值 携带观察器的上下文。
func WithUsageObserver(ctx context.Context, observe func(context.Context, Usage)) context.Context {
	return context.WithValue(ctx, usageObserverKey, observe)
}

// withUsageStage 标记当前模型调用所属的审核阶段。
// 参数 ctx 为审核上下文，stage 为逐件或汇总阶段。
// 返回值 携带阶段标识的上下文。
func withUsageStage(ctx context.Context, stage string) context.Context {
	return context.WithValue(ctx, usageStageKey, stage)
}

// withUsageCallKind 用途 标记非规则审核的模型调用，供流程详情区分。
// 参数 ctx、kind 为调用上下文及稳定调用类型。
// 返回值 携带调用类型的上下文。
func withUsageCallKind(ctx context.Context, kind string) context.Context {
	return context.WithValue(ctx, usageCallKindKey, kind)
}

// withUsageAttempt 为本次实发请求记录首次请求摘要及当前重试原因。
// 参数 ctx、firstWire、attempt、reason、wait 分别为上下文、首次请求、序号增量、原因及排槽时长。
// 返回值 携带本次请求范围和尝试信息的上下文。
func withUsageAttempt(ctx context.Context, firstWire []byte, attempt int, reason string, wait time.Duration) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	if trace.ScopeKey == "" {
		trace.ScopeKey = usageDigest(firstWire)
	}
	trace.Attempt += attempt
	if reason != "" {
		trace.RetryReason = reason
	}
	trace.SlotWaitMS = wait.Milliseconds()
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withUsageScope 将请求关联到稳定的审核范围或检查点键。
// 参数 ctx 为本次审核上下文，scope 为已有的审核范围摘要，reason 为本次调度原因。
// 返回值 带有范围和调度信息的上下文。
func withUsageScope(ctx context.Context, scope, reason string) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.ScopeKey = scope
	if reason != "" {
		trace.RetryReason = reason
	}
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withGradeDependencyTrace 用途 在现有调用账本标记等级复用的判定，避免保存原文。
// 参数 ctx、status、digest 为任务上下文、固定状态及双方证据摘要。
// 返回值 附加依赖事件元数据的任务上下文。
func withGradeDependencyTrace(ctx context.Context, status, digest string) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.GradeDependency, trace.DependencyDigest = status, digest
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withUsageSlot 用途 分别记录请求进入等待及获得并发名额的客户端时间。
// 参数 ctx、ready、acquired 为任务上下文和名额前后两个事件。
// 返回值 带名额观测时间的任务上下文。
func withUsageSlot(ctx context.Context, ready, acquired time.Time) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.ReadyUnixMS, trace.SlotAcquiredUnixMS = ready.UnixMilli(), acquired.UnixMilli()
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withTerminalSummaryRoute 用途 记录终审日期职责由本地比较或语义复核承担的原因。
// 参数 ctx、route 为本轮上下文和固定的职责路由标识。
// 返回值 携带本次终审路由元数据的上下文。
func withTerminalSummaryRoute(ctx context.Context, route string) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.TerminalDateRoute = route
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withUsageImage 关联同一原图区域的视觉和 OCR 请求，不留下原图或位置明文。
// 参数 ctx、image、group 为当前上下文、送检区域与请求类别。
// 返回值 携带图像范围、规则及图像摘要的上下文。
func withUsageImage(ctx context.Context, image Image, group string) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.InputDigest = usageDigest(image.Data)
	if trace.ScopeKey == "" {
		trace.ScopeKey, _ = fingerprint(image.RuleID, image.Location, trace.InputDigest)
	}
	trace.RuleGroup = group
	trace.RuleIDs = []string{image.RuleID}
	trace.ImageCount = 1
	if image.Dynamic || image.PixelRedacted {
		trace.VisualSources = append(trace.VisualSources, ModelVisualSource{RuleID: image.RuleID,
			Location: image.Location, OriginalDigest: image.OCRImageDigest, Dynamic: image.Dynamic,
			PixelRedacted: image.PixelRedacted, MaskedRegions: image.MaskedRegions})
	}
	return context.WithValue(ctx, usageTraceKey, trace)
}

// usageDigest 生成请求或图像的日志关联摘要。
// 参数 payload 为请求或者图像的完整字节。
// 返回值 可记录的 SHA-256 十六进制摘要。
func usageDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// modelCallTrace 生成一次实际 HTTP 请求的独立标识并读取最终请求参数。
// 参数 ctx、wire、stage、started 为审核范围、实际请求、阶段和请求起点。
// 返回值 不含原文、原图或提示词的用量上下文。
func modelCallTrace(ctx context.Context, wire []byte, stage string, started time.Time) *ModelCallTrace {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.CallID = rand.Text()
	trace.StartedUnixMS = started.UnixMilli()
	if kind, _ := ctx.Value(usageCallKindKey).(string); kind != "" {
		trace.CallKind = kind
	}
	if trace.Attempt == 0 {
		trace.Attempt = 1
	}
	if len(wire) != 0 {
		trace.InputDigest = usageDigest(wire)
	}
	if trace.ScopeKey == "" {
		trace.ScopeKey = trace.InputDigest
	}
	if stage != ObservingImages {
		readUsageRuleScope(wire, &trace)
		recordWireSourceReads(ctx, wire)
	}
	trace.LogicalTaskID, _ = fingerprint(stage, trace.ScopeKey, trace.RuleGroup, trace.RuleIDs,
		trace.SubcheckIDs, trace.Window, trace.FocusField, trace.DependencyDigest)
	addAuditTraceDependencies(ctx, &trace)
	return &trace
}

// readUsageRuleScope 从实际请求累计消息文字字节，读取本轮规则和证据来源数量。
// 参数 wire 为实际请求，trace 为记录这些非原文字段的目标。
// 返回值 无，输入不可读时保留先前已有的范围信息。
func readUsageRuleScope(wire []byte, trace *ModelCallTrace) {
	var request struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(wire, &request) != nil {
		return
	}
	var textBytes int
	var scopeFound bool
	for _, message := range slices.Backward(request.Messages) {
		text, size := usageTextInput(message.Content)
		textBytes += size
		if message.Role == "user" && !scopeFound {
			scopeFound = readUsageEvidenceScope(text, trace)
		}
	}
	trace.TextInputBytes = &textBytes
}

// readUsageEvidenceScope 用途 从实际发送的结构化审核消息登记原文和规则的计量元数据。
// 参数 userInput、trace 为当前用户消息的文字及正在写入的计量记录。
// 返回值 消息属于结构化审核时为真，纠错指令等纯文字继续查找上一条审核消息。
func readUsageEvidenceScope(userInput string, trace *ModelCallTrace) bool {
	var scope struct {
		semanticTraceRequest
		Group      string `json:"ruleGroup"`
		FocusField string `json:"focusField"`
		Window     struct {
			Number  int             `json:"number"`
			Total   int             `json:"total"`
			Context json.RawMessage `json:"tableContext"`
		} `json:"window"`
		Rules []struct {
			ID string `json:"ruleId"`
		} `json:"rules"`
		Sources          *[]json.RawMessage  `json:"sources"`
		GradeFacts       []json.RawMessage   `json:"gradeFacts"`
		GradeObligations []gradeObligation   `json:"gradeObligations"`
		PendingChecks    []ModelPendingCheck `json:"pendingChecks"`
	}
	if json.Unmarshal([]byte(userInput), &scope) != nil || scope.Sources == nil && len(scope.Rules) == 0 {
		return false
	}
	if trace.GradeDependency == "reused" && len(scope.GradeFacts) == 0 {
		trace.GradeDependency = "fallback"
	}
	if scope.Sources != nil {
		count := len(*scope.Sources)
		trace.EvidenceSourceCount = &count
		trace.ReadContextDigest, _ = fingerprint(*scope.Sources, scope.Window.Context)
	}
	if trace.readSemanticRequest(scope.semanticTraceRequest, scope.Sources) {
		return true
	}
	trace.RuleGroup = usageRequestID(scope.Group)
	trace.Window, trace.WindowCount = scope.Window.Number, scope.Window.Total
	for _, rule := range scope.Rules {
		if HasRule(rule.ID) {
			trace.RuleIDs = append(trace.RuleIDs, rule.ID)
		}
	}
	trace.readReviewChecklist(scope.PendingChecks, scope.Sources)
	for _, obligation := range scope.GradeObligations {
		if !obligation.ServerChecked && usageRequestID(obligation.ID) == obligation.ID && obligation.ID != "" {
			trace.SubcheckIDs = append(trace.SubcheckIDs, obligation.ID)
		}
	}
	if len(trace.RuleIDs) == 1 && scope.FocusField != "" {
		if field, ok := matchAssetDataField(trace.RuleIDs[0], scope.FocusField); ok && field.id == scope.FocusField {
			trace.FocusField = field.id
		}
	}
	return true
}

// usageTextInput 对照正文输入使用的两种封装读取结构化请求。
// 参数 raw 为一条消息的 JSON 内容。
// 返回值 第一个文字块与全部文字块的 UTF-8 字节量，忽略图片及其他内容。
func usageTextInput(raw json.RawMessage) (string, int) {
	var content string
	if json.Unmarshal(raw, &content) == nil {
		return content, len(content)
	}
	var parts []aiContent
	var size int
	if json.Unmarshal(raw, &parts) == nil {
		for _, part := range parts {
			if part.Type == "text" {
				if size == 0 {
					content = part.Text
				}
				size += len(part.Text)
			}
		}
	}
	return content, size
}

// usageRequestID 选取格式可控的供应商请求标识。
// 参数 candidates 为按优先顺序排列的响应 ID 和请求头标识。
// 返回值 第一项格式有效的标识，无有效项时为空。
func usageRequestID(candidates ...string) string {
	for _, candidate := range candidates {
		if len(candidate) == 0 || len(candidate) > 128 {
			continue
		}
		if strings.IndexFunc(candidate, func(char rune) bool {
			return !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
				char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.')
		}) < 0 {
			return candidate
		}
	}
	return ""
}

type deepSeekUsagePayload struct {
	PromptTokens      *int64          `json:"prompt_tokens"`
	CompletionTokens  *int64          `json:"completion_tokens"`
	CacheHitTokens    json.RawMessage `json:"prompt_cache_hit_tokens"`
	CacheMissTokens   json.RawMessage `json:"prompt_cache_miss_tokens"`
	PromptDetails     json.RawMessage `json:"prompt_tokens_details"`
	CompletionDetails json.RawMessage `json:"completion_tokens_details"`
}

// validUsageCount 检查供应商返回的计数是否存在且位于有界范围内。
// 参数 count 是可缺省的计数字段。
// 返回值 计数存在、非负且未超出当前统计上限时为真。
func validUsageCount(count *int64) bool {
	return count != nil && *count >= 0 && *count <= maxUsageTokens
}

// optionalUsageCount 用途 解析一项可选计量，隔离单项类型异常。
// 参数 raw 为单项 JSON。
// 返回值 合法计数或空值。
func optionalUsageCount(raw json.RawMessage) *int64 {
	var count *int64
	if json.Unmarshal(raw, &count) != nil || !validUsageCount(count) {
		return nil
	}
	return count
}

// readCounts 独立解码计量数据，保留可信总量及能够核对的缓存细分。
// 参数 raw 为响应中独立的 usage JSON 字段。
// 返回值 无，无效的计量不改变审核正文。
func (usage *Usage) readCounts(raw json.RawMessage) {
	var value deepSeekUsagePayload
	if json.Unmarshal(raw, &value) != nil ||
		!validUsageCount(value.PromptTokens) || !validUsageCount(value.CompletionTokens) {
		return
	}
	usage.Reported = true
	usage.PromptTokens, usage.CompletionTokens = *value.PromptTokens, *value.CompletionTokens
	var completion struct {
		Reasoning json.RawMessage `json:"reasoning_tokens"`
	}
	if json.Unmarshal(value.CompletionDetails, &completion) == nil {
		if count := optionalUsageCount(completion.Reasoning); count != nil && *count <= usage.CompletionTokens {
			usage.ReasoningTokens = *count
			if usage.Trace != nil {
				usage.Trace.ReasoningReported = true
			}
		}
	}
	usage.readCacheCounts(value)
}

// readCacheCounts 用途 读取可与输入总量核对的缓存拆分。
// 参数 value 为已确认总量的供应商计量负载。
// 返回值 无，缺失或无效的拆分继续标记未知。
func (usage *Usage) readCacheCounts(value deepSeekUsagePayload) {
	hit, miss := optionalUsageCount(value.CacheHitTokens), optionalUsageCount(value.CacheMissTokens)
	if hit != nil && miss != nil && *hit+*miss == usage.PromptTokens {
		usage.CacheReported, usage.CacheHitTokens, usage.CacheMissTokens = true, *hit, *miss
		return
	}
	var prompt struct {
		Cached json.RawMessage `json:"cached_tokens"`
	}
	if value.CacheHitTokens == nil && value.CacheMissTokens == nil &&
		json.Unmarshal(value.PromptDetails, &prompt) == nil {
		if hit := optionalUsageCount(prompt.Cached); hit != nil && *hit <= usage.PromptTokens {
			usage.CacheReported, usage.CacheHitTokens, usage.CacheMissTokens = true, *hit, usage.PromptTokens-*hit
		}
	}
}
