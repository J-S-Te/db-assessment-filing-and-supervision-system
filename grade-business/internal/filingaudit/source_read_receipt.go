package filingaudit

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"
)

type sourceReadRecorderKey struct{}

// sourceReadRecorder 记录本批次实际发送给模型的原文文件及位置。
type sourceReadRecorder struct {
	mu   sync.Mutex
	keys map[string]bool
}

// withSourceReadRecorder 用途 在当前批次上下文安装只读来源记录器。
func withSourceReadRecorder(ctx context.Context) (context.Context, *sourceReadRecorder) {
	recorder := &sourceReadRecorder{keys: make(map[string]bool)}
	return context.WithValue(ctx, sourceReadRecorderKey{}, recorder), recorder
}

func sourceReadRecorderFrom(ctx context.Context) *sourceReadRecorder {
	recorder, _ := ctx.Value(sourceReadRecorderKey{}).(*sourceReadRecorder)
	return recorder
}

func (recorder *sourceReadRecorder) add(file, location string) {
	if recorder == nil {
		return
	}
	key := sourceReadKey(file, location)
	if key == "" {
		return
	}
	recorder.mu.Lock()
	recorder.keys[key] = true
	recorder.mu.Unlock()
}

// Keys 用途 返回已观察到的来源键，按稳定顺序输出。
func (recorder *sourceReadRecorder) Keys() []string {
	if recorder == nil {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	keys := make([]string, 0, len(recorder.keys))
	for key := range recorder.keys {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// sourceReadKey 用途 用文件名和原件位置生成必读/实读的统一比对键。
func sourceReadKey(file, location string) string {
	file, location = strings.TrimSpace(file), strings.TrimSpace(location)
	if file == "" && location == "" {
		return ""
	}
	return file + "" + location
}

// recordWireSourceReads 用途 从一次实际 HTTP 请求中记录发送的来源文件及位置。
// 参数 ctx、wire 为批次上下文和实际请求。
// 返回值 无；只记录直接带 sources 的文字请求，图像/未知协议不推断。
func recordWireSourceReads(ctx context.Context, wire []byte) {
	recorder := sourceReadRecorderFrom(ctx)
	if recorder == nil || len(wire) == 0 {
		return
	}
	var request struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(wire, &request) != nil {
		return
	}
	for _, message := range slices.Backward(request.Messages) {
		if message.Role != "user" {
			continue
		}
		text, _ := usageTextInput(message.Content)
		var scope struct {
			Sources []promptSource `json:"sources"`
		}
		if json.Unmarshal([]byte(text), &scope) != nil {
			continue
		}
		for _, source := range scope.Sources {
			recorder.add(source.File, source.Location)
		}
		return
	}
}

// recordRequiredReadGaps 用途 观测计划要求读取但本批实际请求未发送的来源。
// 参数 coverage 为覆盖记录，plan 为子项计划，actual 为实际来源键。
// 返回值 无；只在有实际来源观测时记录，不改变结论或 Gaps。
func recordRequiredReadGaps(coverage *Coverage, plan []AuditSubcheck, actual []string) {
	if coverage == nil || len(actual) == 0 {
		return
	}
	actualSet := make(map[string]bool, len(actual))
	for _, key := range actual {
		actualSet[key] = true
	}
	for _, check := range plan {
		if check.ReadMode != "model" || len(check.RequiredRead) == 0 {
			continue
		}
		if slices.ContainsFunc(check.RequiredRead, func(key string) bool { return actualSet[key] }) {
			continue
		}
		coverage.ReadGaps = append(coverage.ReadGaps, CoverageGap{
			Kind: GapKindModelIncomplete, Location: "审核规则",
			SubcheckRuleID: check.RuleID, SubcheckKey: check.Key, SubcheckScopeKey: check.ScopeKey,
			Reason: "计划要求读取但本批实际请求未发送该来源：" + check.RuleID + "/" + check.Key,
		})
	}
}
