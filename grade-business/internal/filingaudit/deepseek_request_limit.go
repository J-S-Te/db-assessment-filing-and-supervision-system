package filingaudit

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrModelBatchBudget 是调用次数或 token 预留达到当前备案任务额度时的可发布中断原因。
var ErrModelBatchBudget = errors.New("AI 审核达到整案请求次数或 token 预算")

// ErrModelCallBudget 表示本批次已没有可用的模型调用次数。
var ErrModelCallBudget = fmt.Errorf("%w：请求次数已用完", ErrModelBatchBudget)

// ErrModelTokenBudget 表示当前请求放不进剩余额度，更小的请求仍可检查预算。
var ErrModelTokenBudget = fmt.Errorf("%w：剩余额度不足以发送当前请求", ErrModelBatchBudget)

// ModelBatchLimits 设置一条备案预审任务的额度，零表示该项仅观测。
type ModelBatchLimits struct {
	Calls  int64
	Tokens int64
}

type modelReservationKey uint8

type modelRequestGate struct {
	reserve        func(context.Context, int64) error
	mu             sync.Mutex
	inFlightTokens int64
	settled        chan struct{}
	terminal       error
}

const (
	modelRequestGateKey modelReservationKey = iota
	modelReservationTokensKey
	modelBeforeSendKey
)

// 未配置整案额度时使用的安全上限，避免一次预审无限外呼耗尽时间与费用。
const (
	defaultBatchModelCalls int64 = 96
	defaultBatchTokens     int64 = 2_500_000
)

// batchBudgetConfigured 用途 判断部署是否显式配置了整案模型额度。
// 参数 无。
// 返回值 任一额度被显式给出时为真；未配置时由安全上限兜底，仍视为未设预算。
// 约束 阶段交叠只在未设预算时启用，避免提前比对抢占尚未计入的额度。
func (d *DeepSeek) batchBudgetConfigured() bool {
	return d.config.MaxBatchModelCalls != 0 || d.config.MaxBatchTokens != 0
}

// ModelBatchLimits 用途 读取本次审核客户端配置的整案额度。
// 参数 无。
// 返回值 调用次数及 token 上限；配置为 0 时改用安全上限而非不限量。
// 约束 显式正数仍按配置执行，超额中断由调用方发布带缺口的结论。
func (d *DeepSeek) ModelBatchLimits() ModelBatchLimits {
	limits := ModelBatchLimits{Calls: d.config.MaxBatchModelCalls, Tokens: d.config.MaxBatchTokens}
	if limits.Calls == 0 {
		limits.Calls = defaultBatchModelCalls
	}
	if limits.Tokens == 0 {
		limits.Tokens = defaultBatchTokens
	}
	return limits
}

// WithModelRequestGate 用途 把一次实际供应商调用接入任务级持久预算。
// 参数 ctx 为审核上下文，reserve 在发送请求前预留一次请求和估计 token。
// 返回值 供应商调用和回执共享的上下文。
func WithModelRequestGate(ctx context.Context, reserve func(context.Context, int64) error) context.Context {
	gate := &modelRequestGate{reserve: reserve, settled: make(chan struct{})}
	return context.WithValue(ctx, modelRequestGateKey, gate)
}

// reserveModelRequest 用途 发请求前预留额度，并将预留记录交给现有的用量回执。
// 参数 ctx 为审核请求上下文，tokens 为保守估算，OCR 仅计次数时传零。
// 返回值 带本次预留的上下文，或预算不足、租约失效等中断原因。
func reserveModelRequest(ctx context.Context, tokens int64) (context.Context, error) {
	gate, _ := ctx.Value(modelRequestGateKey).(*modelRequestGate)
	if gate == nil || gate.reserve == nil {
		return ctx, nil
	}
	for {
		wait, err := gate.tryReserve(ctx, tokens)
		if wait == nil {
			if err != nil {
				return ctx, err
			}
			return context.WithValue(ctx, modelReservationTokensKey, tokens), nil
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx, ctx.Err()
		}
	}
}

// tryReserve 用途 串行登记预留与在途请求，判断是否需要等候其他回执。
// 参数 ctx、tokens 为请求上下文和本次估算用量。
// 返回值 等待结算的信号或预留结果，调用次数耗尽时终止后续预留。
func (gate *modelRequestGate) tryReserve(ctx context.Context, tokens int64) (<-chan struct{}, error) {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if gate.terminal != nil {
		return nil, gate.terminal
	}
	err := gate.reserve(ctx, tokens)
	switch {
	case err == nil:
		gate.inFlightTokens += tokens
	case errors.Is(err, ErrModelTokenBudget):
		if gate.inFlightTokens > 0 {
			return gate.settled, nil
		}
	case errors.Is(err, ErrModelBatchBudget):
		gate.terminal = err
	}
	return nil, err
}

// canNarrowModelRequest 用途 判断缩小请求范围后是否仍可能取得模型额度。
// 参数 err 为单次请求或多组核验汇总的执行错误。
// 返回值 仅有 Token 不足且调用次数未用尽时为真。
func canNarrowModelRequest(err error) bool {
	return errors.Is(err, ErrModelTokenBudget) && !errors.Is(err, ErrModelCallBudget)
}

// finishModelRequest 用途 在用量结算后移除在途预留并通知预算等待中的请求。
// 参数 ctx 为携带当前请求预留及预算门禁的上下文。
// 返回值 无。数据库用量由请求观察回调结算。
func finishModelRequest(ctx context.Context) {
	tokens, ok := ModelRequestReservation(ctx)
	if !ok || tokens == 0 {
		return
	}
	gate, _ := ctx.Value(modelRequestGateKey).(*modelRequestGate)
	gate.mu.Lock()
	defer gate.mu.Unlock()
	gate.inFlightTokens -= tokens
	close(gate.settled)
	gate.settled = make(chan struct{})
}

// ModelRequestReservation 用途 取得本次请求的预算预留，供用量入库时一次结算。
// 参数 ctx 为随供应商回执传回的请求上下文。
// 返回值 预留 token 和预算门禁是否已经记录本次请求。
func ModelRequestReservation(ctx context.Context) (int64, bool) {
	tokens, reserved := ctx.Value(modelReservationTokensKey).(int64)
	return tokens, reserved
}

// withModelBeforeSend 用途 在预算获准后、外送前执行必要的检查点操作。
// 参数 ctx 为模型上下文，start 保存附加阶段开始的持久标记。
// 返回值 携带外送前操作的模型请求上下文。
func withModelBeforeSend(ctx context.Context, start func() error) context.Context {
	return context.WithValue(ctx, modelBeforeSendKey, start)
}
