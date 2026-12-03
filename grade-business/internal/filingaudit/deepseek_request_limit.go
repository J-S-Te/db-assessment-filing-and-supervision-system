package filingaudit

import (
	"context"
	"errors"
	"sync/atomic"
)

// ErrModelBatchBudget 是调用次数或 token 预留达到当前备案任务额度时的可发布中断原因。
var ErrModelBatchBudget = errors.New("AI 审核达到整案请求次数或 token 预算")

// ModelBatchLimits 设置一条备案预审任务的额度，零表示该项仅观测。
type ModelBatchLimits struct {
	Calls  int64
	Tokens int64
}

type modelReservationKey uint8

type modelRequestGate struct {
	reserve   func(context.Context, int64) error
	exhausted atomic.Bool
}

const (
	modelRequestGateKey modelReservationKey = iota
	modelReservationTokensKey
	modelBeforeSendKey
)

// ModelBatchLimits 用途 读取本次审核客户端配置的整案额度。
// 参数 无。
// 返回值 调用次数及 token 上限，零表示对应项目仅观测。
func (d *DeepSeek) ModelBatchLimits() ModelBatchLimits {
	return ModelBatchLimits{Calls: d.config.MaxBatchModelCalls, Tokens: d.config.MaxBatchTokens}
}

// WithModelRequestGate 用途 把一次实际供应商调用接入任务级持久预算。
// 参数 ctx 为审核上下文，reserve 在发送请求前预留一次请求和估计 token。
// 返回值 供应商调用和回执共享的上下文。
func WithModelRequestGate(ctx context.Context, reserve func(context.Context, int64) error) context.Context {
	return context.WithValue(ctx, modelRequestGateKey, &modelRequestGate{reserve: reserve})
}

// reserveModelRequest 用途 发请求前预留额度，并将预留记录交给现有的用量回执。
// 参数 ctx 为审核请求上下文，tokens 为保守估算，OCR 仅计次数时传零。
// 返回值 带本次预留的上下文，或预算不足、租约失效等中断原因。
func reserveModelRequest(ctx context.Context, tokens int64) (context.Context, error) {
	gate, _ := ctx.Value(modelRequestGateKey).(*modelRequestGate)
	if gate == nil || gate.reserve == nil {
		return ctx, nil
	}
	if gate.exhausted.Load() {
		return ctx, ErrModelBatchBudget
	}
	if err := gate.reserve(ctx, tokens); err != nil {
		if errors.Is(err, ErrModelBatchBudget) {
			// 让其他组继续读取检查点，且不再占额度或发出新的模型请求。
			gate.exhausted.Store(true)
		}
		return ctx, err
	}
	return context.WithValue(ctx, modelReservationTokensKey, tokens), nil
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
