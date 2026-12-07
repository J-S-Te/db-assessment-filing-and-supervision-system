package filingaudit

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const certificateFixtureDefect = "云平台安全保护等级：未填写"
const certificateFixtureObservation = "图中可读大数据平台名称、备案编号和第三级"

// TestCertificateFailureKeepsIndependentVisualFollowup 用途 验证现有缺陷无法覆盖独立证明图的待核事项。
// 参数 t 为使用合成原件和回环模型的测试上下文。
// 返回值 无。
func TestCertificateFailureKeepsIndependentVisualFollowup(t *testing.T) {
	for _, malformed := range []bool{false, true} {
		name := "图像与文字续审成功"
		if malformed {
			name = "文字续审回包缺项"
		}
		t.Run(name, func(t *testing.T) {
			checkCertificateFailureVisualRoute(t, malformed)
		})
	}
}

// checkCertificateFailureVisualRoute 用途 验证实际出站范围和已确认缺陷、图像观察的回填。
// 参数 t 为测试上下文，malformed 控制文字续审是否缺返回项。
// 返回值 无。
func checkCertificateFailureVisualRoute(t *testing.T, malformed bool) {
	t.Helper()
	file := certificateFailureVisualFixture(t)
	var visionCalls, followupCalls atomic.Int32
	active := file.doc.Images[1]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCertificateFollowupFixture(t, w, r, active, malformed, &visionCalls, &followupCalls)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	checks, err := model.followupDocument(t.Context(), file, nil, Unit{}, nil, func(string) error { return nil })
	wantFollowups := int32(1)
	if malformed {
		wantFollowups = 2
	}
	if visionCalls.Load() != 1 || followupCalls.Load() != wantFollowups ||
		(!malformed && err != nil) || (malformed && !errors.Is(err, modelIncomplete)) {
		t.Errorf("应只核对一张证明图和一个文字规则，模型请求实际 %d 次和 %d 次，错误 %v",
			visionCalls.Load(), followupCalls.Load(), err)
	}
	after := filingRuleResult(t, checks, "filing_certificate")
	if after.Status != "fail" || !strings.Contains(after.Message, certificateFixtureDefect) ||
		!hasApprovedImageEvidence(file.doc, active, checks) || len(checks) != len(file.checks) ||
		filingRuleResult(t, checks, "seals").Message != filingRuleResult(t, file.checks, "seals").Message {
		t.Fatalf("应保留原缺陷、无关规则和新增同栏观察，实际 %+v", after)
	}
	file.checks = checks
	summary := []Result{{RuleID: "filing_certificate", Status: "manual", Message: "汇总未确认原缺陷"}}
	preserveDocumentIssues(summary, []reviewedDocument{file})
	if summary[0].Status != "fail" || !strings.Contains(summary[0].Message, certificateFixtureDefect) ||
		!hasApprovedImageEvidence(file.doc, active, summary) {
		t.Fatalf("终审不能覆盖已核的独立缺陷或图像观察：%+v", summary[0])
	}
	if pending := pendingVisualImages(file); len(pending) != 0 {
		t.Fatalf("有同版实际观察后再领任务不应重送该图，实际 %d 张", len(pending))
	}
}

// writeCertificateFollowupFixture 用途 仅接受指定的裁切图和备案证明范围。
// 参数 t、w、r 为回环测试、响应和请求，active 为预期图像，malformed 控制缺项，
// visionCalls 与 followupCalls 分别统计视觉和文字续审请求。
// 返回值 无。
func writeCertificateFollowupFixture(t *testing.T, w http.ResponseWriter, r *http.Request, active Image,
	malformed bool, visionCalls, followupCalls *atomic.Int32,
) {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
		return
	}
	if strings.Contains(string(raw), "data:image/png;base64,") {
		visionCalls.Add(1)
		if !strings.Contains(string(raw), base64.StdEncoding.EncodeToString(active.Data)) {
			t.Error("只允许发出待核的大数据批准图")
		}
		body, _ := json.Marshal(visualObservation{Status: topologyObserved, Value: certificateFixtureObservation})
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
		return
	}
	var wire completionInput
	if json.Unmarshal(raw, &wire) != nil || len(wire.Messages) != 4 {
		t.Error("证明确证图需进入单件定向续审")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	followupCalls.Add(1)
	var followup reviewFollowup
	body, _ := wire.Messages[3].Content.(string)
	if json.Unmarshal([]byte(body), &followup) != nil || followup.Stage != "visual_followup" ||
		len(followup.Rules) != 1 || followup.Rules[0].ID != "filing_certificate" ||
		!strings.Contains(body, certificateFixtureObservation) {
		t.Errorf("图像关联续审只应包含备案证明规则和实际观察，实际 %+v", followup.Rules)
	}
	items := []aiItem{}
	if !malformed {
		items = append(items, aiItem{RuleID: "filing_certificate", Status: "manual", Message: "仍需核对证明归属"})
	}
	payload, _ := json.Marshal(map[string][]aiItem{"items": items, "comparisons": {}})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, payload)
}

// TestCertificateFailureDoesNotUseForeignOrStaleImage 用途 验证补审必须引用当前表和当前批准图。
// 参数 t 为不同材料范围和不同图像内容的测试上下文。
// 返回值 无。
func TestCertificateFailureDoesNotUseForeignOrStaleImage(t *testing.T) {
	file := certificateFailureVisualFixture(t)
	index := slices.IndexFunc(file.checks, func(check Result) bool { return check.RuleID == "filing_certificate" })
	pending := &file.checks[index].findings[1].Evidence[0]
	pending.ScopeID = "other-material"
	if got := pendingVisualImages(file); len(got) != 0 {
		t.Fatal("另一合订范围的待核记录不能触发视觉请求")
	}
	pending.ScopeID = file.doc.ScopeID
	active := file.doc.Images[1]
	observed := imageObservationSource(file.doc, active, 0, visualObservation{Status: topologyObserved, Value: certificateFixtureObservation})
	file.checks[index].Evidence = append(file.checks[index].Evidence, observed.Ref)
	if got := pendingVisualImages(file); len(got) != 0 {
		t.Fatal("同内容已读清的批准图不重复送审")
	}
	file.doc.Images[1].Data = []byte("changed-approved-image")
	if got := pendingVisualImages(file); len(got) != 1 || got[0].Location != active.Location {
		t.Fatal("同坐标图像已更新时必须重核")
	}
}

// certificateFailureVisualFixture 用途 提供已有云平台缺陷与另一证明图待核的合成材料。
// 参数 t 为原件定位测试上下文。
// 返回值 同一备案表已核验的规则结果和当前批准图。
func certificateFailureVisualFixture(t *testing.T) reviewedDocument {
	t.Helper()
	doc := certificateVisualFixture(t, "☑是 □否", "☑是 □否")
	doc.ScopeID = "form-a"
	doc.Lines = append(doc.Lines, Line{Location: "补填字段位置", Text: certificateFixtureDefect})
	proof := doc.evidenceAt(doc.Lines[6].Location, "大数据平台的备案证明栏已附内嵌图片。")
	proof.Kind = certificateImageKind + "bigdata"
	defect := doc.evidenceAt("补填字段位置", certificateFixtureDefect)
	var checks []Result
	for _, rule := range Rules() {
		item := Result{RuleID: rule.ID, Status: "manual", Message: "已有单件核验结果"}
		if rule.ID == "filing_certificate" {
			item.Status, item.Message = "fail", certificateFixtureDefect
			item.Evidence = []Evidence{defect, proof}
			item.findings = []reviewFinding{
				{Kind: "defect", Field: "cloud_platform_level", Text: certificateFixtureDefect, Evidence: []Evidence{defect}},
				{Kind: "pending", Field: "bigdata_certificate_content", Text: certificateImageReviewMessage("bigdata"), Evidence: []Evidence{proof}},
			}
		}
		checks = append(checks, item)
	}
	return reviewedDocument{doc: doc, checks: checks}
}
