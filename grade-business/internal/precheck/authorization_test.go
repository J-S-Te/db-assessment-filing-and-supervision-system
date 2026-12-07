package precheck

import (
	"context"
	"testing"
)

// TestModelReviewAllowed 验证未授权或未配置模型时不进入模型链路。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestModelReviewAllowed(t *testing.T) {
	assessor := &passingReview{}
	if modelReviewAllowed(nil, &aiExecution{authorized: true}) {
		t.Fatal("未配置模型时不应允许模型审核")
	}
	if !modelReviewAllowed(assessor, nil) {
		t.Fatal("无领取记录的内部调用应保持原行为")
	}
	if modelReviewAllowed(assessor, &aiExecution{authorized: false}) {
		t.Fatal("未授权批次不应调用模型")
	}
	if !modelReviewAllowed(assessor, &aiExecution{authorized: true}) {
		t.Fatal("已授权批次应调用模型")
	}
}

// TestClaimReadsAuthorization 验证领取记录带出批次授权状态。
// 参数 t 为隔离 PostgreSQL 验证上下文。
// 返回值 无。
func TestClaimReadsAuthorization(t *testing.T) {
	pool := isolatedPool(t)
	ctx := context.Background()
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	const plain = "00000000-0000-4000-8000-0000000000a1"
	const authorized = "00000000-0000-4000-8000-0000000000a2"
	if _, err := service.startWithAuthorization(ctx, plain, false, ""); err != nil {
		t.Fatalf("发起未授权批次失败：%v", err)
	}
	if _, err := service.startWithAuthorization(ctx, authorized, false, "actor-1"); err != nil {
		t.Fatalf("发起授权批次失败：%v", err)
	}
	plainClaim, err := service.claimFiling(ctx, plain)
	if err != nil {
		t.Fatalf("领取未授权批次失败：%v", err)
	}
	if plainClaim.run.authorized {
		t.Fatal("未传授权的批次不应带出授权标记")
	}
	authorizedClaim, err := service.claimFiling(ctx, authorized)
	if err != nil {
		t.Fatalf("领取授权批次失败：%v", err)
	}
	if !authorizedClaim.run.authorized {
		t.Fatal("已授权的批次应带出授权标记")
	}
}
