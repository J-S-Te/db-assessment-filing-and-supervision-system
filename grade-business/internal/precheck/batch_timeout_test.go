package precheck

import (
	"testing"
	"time"
)

// TestBatchReviewTimeout 验证整批期限按材料数估算并受三十分钟上限约束。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestBatchReviewTimeout(t *testing.T) {
	cases := []struct {
		request time.Duration
		docs    int
		want    time.Duration
	}{
		{180 * time.Second, 1, 15 * time.Minute},
		{180 * time.Second, 2, 24 * time.Minute},
		{180 * time.Second, 3, 30 * time.Minute},
		{60 * time.Second, 1, 5 * time.Minute},
		{180 * time.Second, 0, 15 * time.Minute},
	}
	for _, test := range cases {
		if got := batchReviewTimeout(test.request, test.docs); got != test.want {
			t.Fatalf("batchReviewTimeout(%v, %d) = %v，期望 %v", test.request, test.docs, got, test.want)
		}
	}
}
