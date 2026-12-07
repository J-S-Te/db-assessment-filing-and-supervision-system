package filingaudit

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestExactReviewWorkSharesOnlyInFlightSamePurpose 用途 验证相同在途工作不会重复执行，独立审核和后续重试各自执行。
// 参数 t 为可取消的本地任务并发验证上下文。
// 返回值 无。
func TestExactReviewWorkSharesOnlyInFlightSamePurpose(t *testing.T) {
	var work exactReviewWork[BatchResult]
	started, release := make(chan struct{}), make(chan struct{})
	completed := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	defer close(release)
	go func() {
		_, err := work.run(ctx, "document-window", "same-snapshot", func() (BatchResult, error) {
			close(started)
			select {
			case <-release:
				return BatchResult{}, nil
			case <-ctx.Done():
				return BatchResult{}, ctx.Err()
			}
		})
		completed <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	subscriber, stop := context.WithTimeout(ctx, 35*time.Millisecond)
	defer stop()
	repeated := errors.New("不应执行相同在途窗口")
	_, err := work.run(subscriber, "document-window", "same-snapshot", func() (BatchResult, error) {
		return BatchResult{}, repeated
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("相同任务应等待原在途任务，订阅者可独立取消：%v", err)
	}
	for _, scope := range []struct{ role, snapshot string }{
		{"independent-review", "same-snapshot"},
		{"document-window", "changed-context"},
	} {
		result, err := work.run(ctx, scope.role, scope.snapshot, func() (BatchResult, error) {
			return BatchResult{IndustryType: "另行执行"}, nil
		})
		if err != nil || result.IndustryType != "另行执行" {
			t.Fatalf("不同职责或上下文须独立执行：%+v，%v", result, err)
		}
	}
}

// TestExactReviewWorkRetriesAfterFailure 用途 验证失败的共享任务不占用后续重试。
// 参数 t 为同一任务先失败后成功的测试上下文。
// 返回值 无。
func TestExactReviewWorkRetriesAfterFailure(t *testing.T) {
	var work exactReviewWork[BatchResult]
	if _, err := work.run(t.Context(), "grade-cross-comparison", "current", func() (BatchResult, error) {
		return BatchResult{}, modelTimeout
	}); !errors.Is(err, modelTimeout) {
		t.Fatalf("应保留执行错误：%v", err)
	}
	result, err := work.run(t.Context(), "grade-cross-comparison", "current", func() (BatchResult, error) {
		return BatchResult{IndustryType: "重试成功"}, nil
	})
	if err != nil || result.IndustryType != "重试成功" {
		t.Fatalf("共享的失败不能替代后续重试：%+v，%v", result, err)
	}
}
