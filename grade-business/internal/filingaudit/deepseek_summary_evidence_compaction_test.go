package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestSummaryCompactsRepeatedExcerpts 用途 验证终审共用同处原文，并按原引用内容核验回包。
// 参数 t 为同附件不同材料范围、两个不同摘录和回环模型的测试上下文。
// 返回值 无。
func TestSummaryCompactsRepeatedExcerpts(t *testing.T) {
	const short = "备用节点保存历史工单"
	const whole = short + "，主库位于单位机房。"
	doc := auditFixture(report, "合订材料.docx", whole)
	doc.AttachmentID, doc.ScopeID = "combined-fixture", "report-a"
	sibling := doc
	sibling.ScopeID = "report-b"
	preceding := []reviewedDocument{
		{doc: doc, checks: []Result{
			{RuleID: "carried_data", Status: "manual", Message: "尚待核对主库", Evidence: []Evidence{
				doc.evidenceAt(doc.Lines[0].Location, short), doc.evidenceAt(doc.Lines[0].Location, whole),
				doc.evidenceAt(doc.Lines[0].Location, short),
			}},
		}},
		{doc: sibling, checks: []Result{
			{RuleID: "carried_data", Status: "manual", Message: "另一对象待核", Evidence: []Evidence{
				sibling.evidenceAt(sibling.Lines[0].Location, whole),
			}},
		}},
	}
	reviews, sources := summarySources(preceding)
	rules := summaryEvidenceRules("carried_data")
	baseline, err := json.Marshal(newSummaryInput("", rules, Unit{}, reviews, sources, nil))
	if err != nil || len(sources) != 3 {
		t.Fatalf("应建立包含三条原始来源的基线，实际 %d 条，错误 %v", len(sources), err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, payload := readSummaryEvidenceInput(t, r)
		if len(input.Sources) != 2 || len(payload) >= len(baseline) {
			t.Errorf("终审应仅发送两处物理来源，请求 %d 条、%d 字节，基线 %d 字节",
				len(input.Sources), len(payload), len(baseline))
		}
		if len(input.Files) != 2 || len(input.Files[0].Checks) != 1 || len(input.Files[1].Checks) != 1 {
			t.Errorf("终审应保留两份原件的审核意见：%+v", input.Files)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		first, other := input.Files[0].Checks[0].Evidence, input.Files[1].Checks[0].Evidence
		if len(first) != 2 || len(other) != 1 || first[0].SourceID != first[1].SourceID ||
			first[0].Quote != short || first[0].SourceID == other[0].SourceID {
			t.Errorf("同位置共用来源，原摘录和不同材料范围须保留：%+v，%+v", first, other)
		}
		t.Logf("终审输入由 %d 降至 %d 字节，来源由 %d 降至 %d 条",
			len(baseline), len(payload), len(sources), len(input.Sources))
		item := aiItem{RuleID: "carried_data", Status: "pass", Message: "已核对主库及备份位置"}
		for _, source := range input.Sources {
			if source.Text == whole && len(item.Evidence) == 0 {
				item.Evidence = []aiCitation{{SourceID: source.ID, Quote: short}}
			}
		}
		writeSummaryEvidenceOutput(t, w, item)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	result, err := model.requestSummary(t.Context(), reviews, sources, rules, nil, Unit{}, nil)
	if err != nil || len(result) != 1 || result[0].Status != "pass" || len(result[0].Evidence) != 1 ||
		result[0].Evidence[0].ScopeID != doc.ScopeID || result[0].Evidence[0].Quote != short {
		t.Fatalf("回包必须仍能反查目标范围及原句：%+v，%v", result, err)
	}
	if len(reviews[0].Checks[0].Evidence) != 3 || reviews[0].Checks[0].Evidence[0].Quote != "" {
		t.Fatalf("送审裁剪改写了前序审核结果：%+v", reviews)
	}
}

// TestSummaryAssetsKeepsScopedCloudRoleContext 用途 验证资产终审分组仍可读取和引用 R10 云角色原文。
// 参数 t 为含同一报告的相关及无关服务描述的回环测试上下文。
// 返回值 无。
func TestSummaryAssetsKeepsScopedCloudRoleContext(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		name := "单规则"
		if grouped {
			name = "证据密集的多材料分组"
		}
		t.Run(name, func(t *testing.T) {
			checkSummaryCloudRole(t, grouped)
		})
	}
}

// checkSummaryCloudRole 用途 复放单规则或有大量前序证据的分组终审。
// 参数 t、grouped 为回环测试上下文及是否启用多材料分组场景。
// 返回值 无。
func checkSummaryCloudRole(t *testing.T, grouped bool) {
	t.Helper()
	const cloud = "本对象以云服务客户身份使用合成政务云平台。"
	const unrelated = "窗口提供咨询和材料预约服务。"
	doc := auditFixture(report, "合成报告.docx", "1、系统服务描述", unrelated, cloud)
	doc.AttachmentID = "report-a"
	preceding, rules := summaryCloudRoleScope(doc, grouped)
	reviews, sources := summarySources(preceding)
	var assetCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, _ := readSummaryEvidenceInput(t, r)
		if grouped && input.Group == "" {
			t.Error("多材料终审应走分组路径")
		}
		var items []aiItem
		for _, rule := range input.Rules {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "请核对本项剩余字段"}
			if rule.ID == "assets" {
				assetCalls.Add(1)
				if source, ok := scopedSummaryCloudSource(t, input.Sources, cloud, unrelated); ok {
					item.Status, item.Message = "pass", "已核对报告记录的云部署角色"
					item.Evidence = []aiCitation{{SourceID: source.ID, Quote: source.Text}}
				} else {
					t.Error("资产终审缺少报告 R10 的云角色证据")
				}
			}
			items = append(items, item)
		}
		writeSummaryEvidenceOutput(t, w, items...)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	result, err := model.requestSummary(t.Context(), reviews, sources, rules, nil, Unit{}, nil)
	assets := filingRuleResult(t, result, "assets")
	if err != nil || assetCalls.Load() != 1 || assets.Status != "pass" ||
		len(assets.Evidence) != 1 || assets.Evidence[0].Quote != cloud {
		t.Fatalf("R10 真实原文应作为可核验的资产角色证据：%+v，%v", assets, err)
	}
}

// summaryCloudRoleScope 用途 构造可直接审核或需要分组的云部署终审输入。
// 参数 doc、grouped 为当前定级报告及是否使用超过通用来源额度的合成批次。
// 返回值 前序材料结果和本轮请求规则。
func summaryCloudRoleScope(doc Document, grouped bool) ([]reviewedDocument, []Rule) {
	preceding := []reviewedDocument{{doc: doc}}
	rules := summaryEvidenceRules("assets")
	if !grouped {
		return preceding, rules
	}
	filing := auditFixture(form, "合成备案表.docx")
	filing.AttachmentID = "form-a"
	var refs []Evidence
	for i := range 200 {
		location := fmt.Sprintf("前序第 %d 段", i+1)
		const quote = "这里保留已核验的前序文字"
		filing.Lines = append(filing.Lines, Line{Location: location, Text: quote})
		refs = append(refs, filing.evidenceAt(location, quote))
	}
	other := auditFixture(report, "另一合成报告.docx")
	other.AttachmentID = "report-b"
	preceding = append(preceding, reviewedDocument{doc: filing, checks: []Result{{
		RuleID: "responsible_entity", Status: "manual", Message: "需核对责任主体", Evidence: refs,
	}}}, reviewedDocument{doc: other})
	rules = slices.DeleteFunc(Rules(), func(rule Rule) bool {
		return !slices.Contains([]string{"assets", "responsible_entity", "object_number", "seals"}, rule.ID)
	})
	return preceding, rules
}

// scopedSummaryCloudSource 用途 核验资产组只补入 R10 中与云角色有关的段落。
// 参数 t、sources、cloud、unrelated 为测试上下文、请求来源及预设的相关和无关原文。
// 返回值 本轮云角色原文及是否已找到。
func scopedSummaryCloudSource(t *testing.T, sources []promptSource,
	cloud, unrelated string,
) (promptSource, bool) {
	t.Helper()
	var result promptSource
	for _, source := range sources {
		switch source.Text {
		case cloud:
			result = source
		case unrelated:
			t.Errorf("资产组不应附送无关服务原文：%+v", source)
		}
	}
	return result, result.ID != ""
}

// summaryEvidenceRules 用途 从正式规则目录选取本次终审需要核验的单项。
// 参数 id 为实际审核规则的标识。
// 返回值 只包含请求规则的目录。
func summaryEvidenceRules(id string) []Rule {
	return slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != id })
}

// readSummaryEvidenceInput 用途 读取真实终审 HTTP 请求中的范围及字节数。
// 参数 t、r 为回环测试上下文和请求。
// 返回值 终审请求体和模型接收到的 JSON。
func readSummaryEvidenceInput(t *testing.T, r *http.Request) (summaryInput, string) {
	t.Helper()
	var wire completionInput
	var input summaryInput
	if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 {
		t.Errorf("终审请求不可读：%v", err)
		return input, ""
	}
	payload, _ := wire.Messages[1].Content.(string)
	if err := json.NewDecoder(strings.NewReader(payload)).Decode(&input); err != nil {
		t.Errorf("终审输入不可读：%v", err)
	}
	return input, payload
}

// writeSummaryEvidenceOutput 用途 回传模型替身对本轮真实来源的判定。
// 参数 t、w、items 为回环测试上下文、响应和本轮审核结论。
// 返回值 无。
func writeSummaryEvidenceOutput(t *testing.T, w http.ResponseWriter, items ...aiItem) {
	t.Helper()
	payload, err := json.Marshal(map[string][]aiItem{"items": items})
	if err == nil {
		_, err = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, payload)
	}
	if err != nil {
		t.Errorf("无法返回合成终审回包：%v", err)
	}
}
