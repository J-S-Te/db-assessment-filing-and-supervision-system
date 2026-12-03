package filingaudit

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestPausedSupplementalMaterialsDoNotReachModel 用途 验证本期仅审核主材且辅助材料不会计为缺口。
// 参数 t 为含主材和暂停辅助材料的回环审核上下文。
// 返回值 无。
func TestPausedSupplementalMaterialsDoNotReachModel(t *testing.T) {
	const opinion = "仅本地保留的专家意见"
	const authorization = "仅本地保留的委托说明"
	var requests, fixtureCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		for _, excluded := range []string{opinion, authorization, ExpertOpinion, AuthorizationLetter} {
			if bytes.Contains(raw, []byte(excluded)) {
				t.Errorf("暂停材料进入模型请求：%q", excluded)
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := writeCheckpointFixture(w, r, &fixtureCalls); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	docs := append(checkpointDocuments()[:2],
		auditFixture(ExpertOpinion, "合成专家意见书.pdf", opinion),
		auditFixture(AuthorizationLetter, "合成委托书.docx", authorization))
	docs[3].UnreadableReason = "辅助附件没有可读取文字"
	store := &memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	got, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if err != nil || requests.Load() == 0 || len(got.Materials) != 2 || len(got.Checks) != len(Rules()) {
		t.Fatalf("暂停材料不得阻塞两份主材审核：材料 %d，规则 %d，错误 %v", len(got.Materials), len(got.Checks), err)
	}
	for _, gap := range AuditCoverage(docs, got, got.Checks, true).Gaps {
		if strings.Contains(gap.FileName, "专家意见") || strings.Contains(gap.FileName, "委托书") {
			t.Errorf("暂停的辅助材料仍被计为覆盖缺口：%+v", gap)
		}
	}
}
