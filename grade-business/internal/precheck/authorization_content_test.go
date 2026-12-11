package precheck

import (
	"context"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestCheckContentsPassesTargetImageAuthorizationToParser 用途 验证解析阶段能看到本次目标图授权，避免动态图被提前丢弃。
// 参数 t 为无数据库合成服务测试上下文。
// 返回值 无。
func TestCheckContentsPassesTargetImageAuthorizationToParser(t *testing.T) {
	seen := false
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(ctx context.Context, _ string, _ []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		seen = filingaudit.TargetImagesAuthorized(ctx)
		return nil, filingaudit.Unit{}, nil
	})
	run := &aiExecution{authorized: true, targetImages: true}
	if _, err := service.checkContents(t.Context(), "fixture", 1, nil, run, func(string, []filingaudit.MaterialReview, int) error {
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !seen {
		t.Fatal("材料解析阶段未收到目标图授权，动态 TargetImages 会被丢弃")
	}
}
