package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
)

// TestStableApprovalParseCacheReusesAndIsolates 原始内容相同且归属未变时只解析一次。
// 参数 t 为可计数的本地 PDF 解析器和虚构备案的验证上下文。
// 返回值 无。
func TestStableApprovalParseCacheReusesAndIsolates(t *testing.T) {
	config := defaultDeepSeekConfig()
	if err := json.Unmarshal([]byte(`{"reuse_stable_artifacts":true}`), &config); err != nil {
		t.Fatal(err)
	}
	model := newDeepSeek(config, "fixture-key")
	calls := 0
	pdf := func(_ context.Context, source io.ReadSeeker) ([]string, error) {
		calls++
		data, err := io.ReadAll(source)
		return []string{string(data)}, err
	}
	run := func(filing, content string) []Line {
		lines, err := model.ParseReviewMaterial(t.Context(), filing, "材料.pdf",
			bytes.NewReader([]byte(content)), int64(len(content)), pdf)
		if err != nil || len(lines) == 0 {
			t.Fatalf("合成原件未解析：%+v，%v", lines, err)
		}
		return lines
	}
	first := run("filing-a", "原件甲")
	first[0].Text = "调用方修改"
	if second := run("filing-a", "原件甲"); second[0].Text != "原件甲" || calls != 1 {
		t.Fatalf("同版原件应复用且返回独立内容：%+v，调用 %d 次", second, calls)
	}
	_ = run("filing-a", "原件乙")
	_ = run("filing-b", "原件甲")
	if calls != 3 {
		t.Fatalf("新版本或不同备案应分别解析，实际调用 %d 次", calls)
	}
}

// TestStableTopologyOCRResumesOnlySameApprovalScope 用途 核对 OCR 恢复依赖原图字节和批准范围。
// 参数 t 为已批准合成图片、可计数识别器和检查点恢复验证上下文。
// 返回值 无。
func TestStableTopologyOCRResumesOnlySameApprovalScope(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.ReuseStableArtifacts = true
	model := newDeepSeek(config, "fixture-key")
	calls := 0
	model, err := model.WithImageTextRecognizer("fixture-v1", func(_ context.Context, data []byte) (string, error) {
		calls++
		return "设备" + string(data), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	image := Image{Approved: true, RuleID: "assets", Location: "图一", originalOCRImage: []byte("甲")}
	knownSource := withUsageScope(t.Context(), "original-image-snapshot-and-region", "")
	if text, err := model.readTopologyOCR(knownSource, image, store); err != nil || text != "设备甲" || calls != 1 {
		t.Fatalf("初次已批准 OCR 应取得实际文字：%q，%v，调用 %d", text, err, calls)
	}
	wire, err := json.Marshal(store.results)
	if err != nil {
		t.Fatal(err)
	}
	restored := memoryReviewCheckpoints{}
	if err := json.Unmarshal(wire, &restored.results); err != nil {
		t.Fatal(err)
	}
	if text, err := model.readTopologyOCR(knownSource, image, restored); err != nil || text != "设备甲" || calls != 1 {
		t.Fatalf("相同批准范围应恢复稳定文字：%q，%v，调用 %d", text, err, calls)
	}
	newSource := withUsageScope(t.Context(), "changed-approved-region", "")
	if _, err := model.readTopologyOCR(newSource, image, restored); err != nil || calls != 2 {
		t.Fatalf("其它批准区域须单独读取：%v，调用 %d", err, calls)
	}
	image.originalOCRImage = []byte("乙")
	if text, err := model.readTopologyOCR(knownSource, image, restored); err != nil || text != "设备乙" || calls != 3 {
		t.Fatalf("新图像内容必须重新读取：%q，%v，调用 %d", text, err, calls)
	}
	image.Approved = false
	if text, err := model.readTopologyOCR(knownSource, image, restored); err != nil || text != "" || calls != 3 {
		t.Fatalf("取消批准后不得复用或外送：%q，%v，调用 %d", text, err, calls)
	}
}
