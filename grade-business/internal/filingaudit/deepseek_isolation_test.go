package filingaudit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestDeepSeekConcurrentBatchesKeepOwnSlots 用途 验证慢批次占满两个调用名额后另一批仍可完成。
// 参数 t 为本地模型替身、独立批次和超时控制的上下文。
// 返回值 无。
func TestDeepSeekConcurrentBatchesKeepOwnSlots(t *testing.T) {
	const slow = "合成慢审核单位"
	const fast = "合成快审核单位"
	held := make(chan struct{}, 2)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		isSlow, isFast := strings.Contains(string(body), slow), strings.Contains(string(body), fast)
		if isSlow == isFast {
			t.Error("请求必须只携带当前批次的上下文")
		}
		if isSlow {
			select {
			case held <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		writeBatchCompletion(w, "S1", fast)
	}))
	defer server.Close()
	defer close(release)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = model.AssessBatch(ctx, []Document{
			auditFixture(form, "慢备案表.docx", slow),
			auditFixture(report, "慢定级报告.docx", slow),
		}, Unit{Name: slow}, nil)
	}()
	defer func() { cancel(); <-done }()
	for range 2 {
		select {
		case <-held:
		case <-time.After(2 * time.Second):
			t.Fatal("慢批次未占用两个请求名额")
		}
	}

	bounded, finish := context.WithTimeout(t.Context(), 2*time.Second)
	defer finish()
	result, err := model.AssessBatch(bounded, []Document{auditFixture(form, "快备案表.docx", fast)},
		Unit{Name: fast}, nil)
	if err != nil || len(result.Materials) != 1 || result.Materials[0].FileName != "快备案表.docx" {
		t.Fatalf("独立批次应完成并只包含自己的材料：%v，材料 %v", err, result.Materials)
	}
}
