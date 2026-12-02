package aireview

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestReviewLeaseRetryStaysWithinLastAcknowledgement 核对超时不能延长租约或覆盖明确撤权。
func TestReviewLeaseRetryStaysWithinLastAcknowledgement(t *testing.T) {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	deadline := start.Add(reviewLeaseTTL)
	timeout := fmt.Errorf("数据库请求：%w", context.DeadlineExceeded)
	for _, test := range []struct {
		name string
		err  error
		wait time.Duration
		want bool
	}{
		{"短暂超时", timeout, 15 * time.Second, true},
		{"租约已到期", timeout, reviewLeaseTTL, false},
		{"明确撤权", errReviewRevoked, 15 * time.Second, false},
		{"任务已失去租约", errReviewLeaseLost, 15 * time.Second, false},
		{"外部取消", context.Canceled, 15 * time.Second, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := canRetryReviewLease(test.err, start.Add(test.wait), deadline); got != test.want {
				t.Fatalf("是否允许复查 = %t，期望 %t", got, test.want)
			}
		})
	}
}
