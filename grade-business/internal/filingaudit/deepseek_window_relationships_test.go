package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type testWindowMergeContext struct {
	Table      int
	AnchorRow  int
	Column     int
	ColumnSpan int
	Rows       []int
	Text       []string
}

type testWindowMergeWire struct {
	windowCoverageFixture
	Window *struct {
		MergedTableContext    []testWindowMergeContext
		MissingTableRelations int
	}
}

// TestWindowContinuedRowsReceivePhysicalMergeAnchor 用途 验证续表同列多行共用的实填语境完整发出且恢复时绑定原件和关系。
// 参数 t 为包含同一物理表续行及另一物理表的回环审核测试。
// 返回值 无。
func TestWindowContinuedRowsReceivePhysicalMergeAnchor(t *testing.T) {
	doc, windowLines, meta := syntheticContinuedWindow()
	windowLines = append(windowLines, doc.Lines[len(doc.Lines)-1])
	meta.Last = windowLines[len(windowLines)-1].Location
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var calls atomic.Int32
	var mu sync.Mutex
	var seen []testWindowMergeWire
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := readWindowMergeWire(t, r)
		calls.Add(1)
		mu.Lock()
		seen = append(seen, payload)
		mu.Unlock()
		writeWindowCoverageFixture(w, payload.windowCoverageFixture)
	}))
	defer server.Close()

	run := func(trial bool, material Document) WindowReviewCoverage {
		config := defaultDeepSeekConfig()
		if err := json.Unmarshal([]byte(fmt.Sprintf(`{"trial_window_relationships":%t}`, trial)), &config); err != nil {
			t.Fatal(err)
		}
		model := newDeepSeek(config, "fixture-key")
		model.endpoint = server.URL
		result, incomplete, err := model.assessDocumentWindow(t.Context(), material, windowLines, meta, Unit{}, store, nil)
		if err != nil || incomplete || len(result.WindowLedger) != 1 {
			t.Fatalf("应保留完整窗口审核和回执：未完 %t，错误 %v，台账 %+v", incomplete, err, result.WindowLedger)
		}
		return result.WindowLedger[0]
	}
	baseline := run(false, doc)
	baselineCalls := calls.Load()
	if baselineCalls == 0 {
		t.Fatal("默认路线应实际发出窗口请求")
	}
	trial := run(true, doc)
	trialCalls := calls.Load()
	if trialCalls <= baselineCalls || trial.RelationsDigest == baseline.RelationsDigest {
		t.Fatal("试验应实际发出并记录新关系，不复用关闭试验时的检查点")
	}
	data, err := json.Marshal(store.results)
	if err != nil {
		t.Fatal(err)
	}
	store.results = nil
	if err := json.Unmarshal(data, &store.results); err != nil {
		t.Fatal(err)
	}
	resumed := run(true, doc)
	if calls.Load() != trialCalls || resumed.SentTableRelations != 3 || resumed.NeededTableRelations != 3 ||
		resumed.MissingTableRelations != 0 {
		t.Fatalf("原件和关系相同应从旧检查点恢复完整共同阅读回执：%+v", resumed)
	}
	changed := doc
	changed.Lines = slices.Clone(doc.Lines)
	changed.Lines[1].Text = "仅限演练用途"
	changedReceipt := run(true, changed)
	if calls.Load() <= trialCalls || changedReceipt.RelationsDigest == trial.RelationsDigest {
		t.Fatal("同窗口显示行之外的实际合并格修改后应重新审核")
	}

	mu.Lock()
	defer mu.Unlock()
	expected := []testWindowMergeContext{
		{Table: 1, AnchorRow: 2, Column: 1, ColumnSpan: 2, Rows: []int{3, 4}, Text: []string{"真实跨地市标签", "含内部档案"}},
		{Table: 2, AnchorRow: 2, Column: 1, ColumnSpan: 2, Rows: []int{3}, Text: []string{"另一张表独立锚点"}},
	}
	for index, payload := range seen {
		if payload.Window == nil || payload.Window.MissingTableRelations != 0 {
			t.Fatalf("实际续表出现无预期缺口：%+v", payload.Window)
		}
		if index < int(baselineCalls) {
			if len(payload.Window.MergedTableContext) != 0 {
				t.Error("关闭试验不应增加原有请求的辅助语境")
			}
			continue
		}
		want := expected
		if index >= int(trialCalls) {
			modified := expected[0]
			modified.Text = []string{"真实跨地市标签", "仅限演练用途"}
			want = []testWindowMergeContext{modified, expected[1]}
		}
		if !reflect.DeepEqual(payload.Window.MergedTableContext, want) {
			t.Errorf("必须原样保留同表物理锚点、后续行和完整文字：实际 %+v，预期 %+v",
				payload.Window.MergedTableContext, want)
		}
		for _, source := range payload.Sources {
			if strings.Contains(source.Text, "真实跨地市标签") || strings.Contains(source.Text, "另一张表独立锚点") {
				t.Error("窗外实填只用作关系语境，当前行不能以其作为可引用原文")
			}
		}
	}
	data, _ = json.Marshal(trial)
	if trial.AttachmentID != doc.AttachmentID || trial.ScopeID != doc.ScopeID || trial.FileName != doc.FileName ||
		trial.First != meta.First || trial.Last != meta.Last {
		t.Fatalf("窗口台账应带有原件定位：%+v", trial)
	}
	if strings.Contains(string(data), "真实跨地市标签") || strings.Contains(string(data), "含内部档案") {
		t.Fatal("窗口台账应仅保存共同阅读的摘要和状态")
	}
}

// TestWindowMergeSpanConflictStaysPartial 用途 验证列跨度冲突时不推断续行标签且不宣告窗口完成。
// 参数 t 为不同跨度的原件合并格与实际出站请求的回环测试。
// 返回值 无。
func TestWindowMergeSpanConflictStaysPartial(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(Document)
	}{
		{"跨度冲突", func(doc Document) { doc.Lines[2].Structure.ColumnSpan = 1 }},
		{"超过辅助语境上限", func(doc Document) { doc.Lines[1].Text = strings.Repeat("长字段内容", 900) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc, windowLines, meta := syntheticContinuedWindow()
			test.change(doc)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload := readWindowMergeWire(t, r)
				if payload.Window == nil || len(payload.Window.MergedTableContext) != 0 ||
					payload.Window.MissingTableRelations != 2 {
					t.Errorf("无法全文核验的两行需要留出缺口且不拼接或裁剪文字：%+v", payload.Window)
				}
				writeWindowCoverageFixture(w, payload.windowCoverageFixture)
			}))
			defer server.Close()
			config := defaultDeepSeekConfig()
			config.TrialWindowRelationships = true
			model := newDeepSeek(config, "fixture-key")
			model.endpoint = server.URL
			result, incomplete, err := model.assessDocumentWindow(t.Context(), doc, windowLines, meta, Unit{}, nil, nil)
			if err != nil || !incomplete || len(result.WindowLedger) != 1 {
				t.Fatalf("关系不可核验仍应保留原有审核并报告缺口：未完 %t，错误 %v", incomplete, err)
			}
			receipt := result.WindowLedger[0]
			if receipt.NeededTableRelations != 2 || receipt.SentTableRelations != 0 || receipt.MissingTableRelations != 2 {
				t.Fatalf("台账应区分两条应读关系与实际未发：%+v", receipt)
			}
			for _, obligation := range receipt.Obligations {
				if obligation.ContextSent || !obligation.Parsed || obligation.Verified || obligation.PartialContexts == 0 {
					t.Errorf("回包可解析，但上下文关系仍有缺口：%+v", obligation)
				}
			}
		})
	}
}

// TestWindowContinuedRowsFromParsedDocx 用途 验证真实 Word 解析后跨窗口的续表使用同表实填锚点。
// 参数 t 为合成 DOCX 和实际分窗、回环模型的测试上下文。
// 返回值 无。
func TestWindowContinuedRowsFromParsedDocx(t *testing.T) {
	var rows strings.Builder
	rows.WriteString(`<w:tr><w:tc><w:p><w:r><w:t>类别</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>实填</w:t></w:r></w:p></w:tc></w:tr>
		<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>真实续表业务</w:t></w:r></w:p></w:tc>
		<w:tc><w:p><w:r><w:t>原件首项内容</w:t></w:r></w:p></w:tc></w:tr>`)
	for index := range 30 {
		fmt.Fprintf(&rows, `<w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc>
			<w:tc><w:p><w:r><w:t>真实续表实填%d%s</w:t></w:r></w:p></w:tc></w:tr>`,
			index, strings.Repeat("档案记录", 68))
	}
	doc := parseSyntheticFilingDocx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
		<w:body><w:tbl>`+rows.String()+`</w:tbl></w:body></w:document>`)
	var relatedWindows atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := readWindowMergeWire(t, r)
		if payload.Window != nil && len(payload.Window.MergedTableContext) > 0 {
			relatedWindows.Add(1)
			anchor := payload.Window.MergedTableContext[0]
			if anchor.Table != 1 || anchor.AnchorRow != 2 || anchor.Column != 1 ||
				!slices.Equal(anchor.Text, []string{"真实续表业务"}) || len(anchor.Rows) == 0 {
				t.Errorf("应读取 Word 解析得到的实际同表锚点和续行：%+v", anchor)
			}
		}
		writeWindowCoverageFixture(w, payload.windowCoverageFixture)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.TrialWindowRelationships = true
	model := newDeepSeek(config, "fixture-key")
	model.endpoint = server.URL
	file := reviewedDocument{doc: doc}
	batch := BatchResult{Materials: []MaterialReview{{AttachmentID: doc.AttachmentID}}}
	progress := func(string, []MaterialReview, int) error { return nil }
	if err := model.reviewFileWindows(t.Context(), &file, 0, Unit{}, progress, &batch, nil); err != nil {
		t.Fatal(err)
	}
	if relatedWindows.Load() == 0 || len(batch.WindowLedger) < 2 || batch.Coverage.Status != "complete" {
		t.Fatalf("长表应在原有分窗下成功发送续表语境并记入覆盖：调用 %d，窗口 %d，覆盖 %+v",
			relatedWindows.Load(), len(batch.WindowLedger), batch.Coverage)
	}
}

// syntheticContinuedWindow 用途 构造与 Word 解析等价的实体行和被分窗器略过的空合并格。
// 参数 无。
// 返回值 合成原件、后续窗口正文及保留的原有表首行语境。
func syntheticContinuedWindow() (Document, []Line, reviewWindow) {
	doc := Document{AttachmentID: "continued-table", ScopeID: "fixture-scope", FileName: "合成定级报告.docx", Kind: report, Lines: []Line{
		{Location: "表一第2行1列第1段", Text: "真实跨地市标签", Structure: &wordLocation{Table: 1, Row: 2, Column: 1, ColumnSpan: 2, VerticalMerge: "restart"}},
		{Location: "表一第2行1列第2段", Text: "含内部档案", Structure: &wordLocation{Table: 1, Row: 2, Column: 1, ColumnSpan: 2, VerticalMerge: "restart"}},
		{Location: "表一第3行1列", Structure: &wordLocation{Table: 1, Row: 3, Column: 1, ColumnSpan: 2, VerticalMerge: "continue"}},
		{Location: "表一第3行3列", Text: "电子档案管理", Structure: &wordLocation{Table: 1, Row: 3, Column: 3}},
		{Location: "表一第4行1列", Structure: &wordLocation{Table: 1, Row: 4, Column: 1, ColumnSpan: 2, VerticalMerge: "continue"}},
		{Location: "表一第4行3列", Text: "受理服务", Structure: &wordLocation{Table: 1, Row: 4, Column: 3}},
		{Location: "表二第2行1列", Text: "另一张表独立锚点", Structure: &wordLocation{Table: 2, Row: 2, Column: 1, ColumnSpan: 2, VerticalMerge: "restart"}},
		{Location: "表二第3行1列", Structure: &wordLocation{Table: 2, Row: 3, Column: 1, ColumnSpan: 2, VerticalMerge: "continue"}},
	}}
	lines := []Line{doc.Lines[3], doc.Lines[5]}
	meta := reviewWindow{Number: 2, Total: 3, First: lines[0].Location, Last: lines[1].Location, Table: 1,
		TableContext: []tableContextCell{{Column: 1, Text: "类别"}, {Column: 3, Text: "填报值"}}}
	return doc, lines, meta
}

// readWindowMergeWire 用途 按 HTTP 请求真实消息提取窗口和附带物理关系。
// 参数 t、r 为回环测试及本轮 HTTP 请求。
// 返回值 主证据和共同阅读范围的模型输入。
func readWindowMergeWire(t *testing.T, r *http.Request) testWindowMergeWire {
	t.Helper()
	var request struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
		t.Errorf("窗口请求无法解码：%v", err)
		return testWindowMergeWire{}
	}
	var parts []aiContent
	if err := json.Unmarshal(request.Messages[1].Content, &parts); err != nil || len(parts) != 1 {
		t.Errorf("窗口用户消息无法解码：%v", err)
		return testWindowMergeWire{}
	}
	var payload testWindowMergeWire
	payload.windowCoverageFixture = readWindowCoverageFixture(t, request.Messages[1].Content)
	if err := json.Unmarshal([]byte(parts[0].Text), &payload); err != nil {
		t.Errorf("窗口关系无法解码：%v", err)
	}
	return payload
}
