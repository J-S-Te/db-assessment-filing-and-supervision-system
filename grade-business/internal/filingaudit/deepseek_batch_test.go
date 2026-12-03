package filingaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestFilingFormReviewCovers2025Template 用途 检查真实模板最后一张表能完整进入备案表审核。
// 参数 t 为测试上下文，FILING_WORD_TEST_DOC 指定已提供的旧版 Word 模板。
// 返回值 无。
func TestFilingFormReviewCovers2025Template(t *testing.T) {
	name := os.Getenv("FILING_WORD_TEST_DOC")
	if name == "" {
		t.Skip("未提供备案表模板")
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), name, file, info.Size(), nil)
	if err != nil {
		t.Fatal(err)
	}
	sources, truncated := prepareAISources(Document{Kind: form, Lines: lines})
	if truncated {
		t.Fatalf("2025 备案表模板有 %d 个原始段落，仅送审 %d 条来源", len(lines), len(sources))
	}
	for _, source := range sources {
		if strings.Contains(strings.ReplaceAll(source.Prompt.Text, " ", ""), "数据存储位置") {
			return
		}
	}
	t.Fatal("审核来源缺少表六最后的存储位置字段")
}

// TestDeepSeekReviewsFilesBeforeSummary 用途 验证原件独立审核、分段分组和已核验依据的汇总。
// 参数 t 提供本地模型替身和两份合成材料。
// 返回值 无。
func TestDeepSeekReviewsFilesBeforeSummary(t *testing.T) {
	const formText = "备案表独有字段"
	const reportText = "定级报告独有字段"
	const filingUnit = "合成备案填报单位"
	const partlyFilled = "安全主管部门为合成安全管理部，直接负责的主管人员为XXX。"
	const unused = "从未被引用的正文"
	const outsideScopeText = "范围外附件的合成正文"
	var calls, documents, windows atomic.Int32
	var checkedWindowRules sync.Mutex
	windowRules := make(map[string]bool, len(Rules()))
	bothStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			ReasoningEffort string `json:"reasoning_effort"`
			Messages        []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := calls.Add(1)
		if len(input.Messages) == 4 {
			instructions := string(input.Messages[0].Content)
			history := string(input.Messages[2].Content)
			next := string(input.Messages[3].Content)
			if n != 5 || windows.Load() != 2 ||
				input.Messages[2].Role != "assistant" || input.Messages[3].Role != "user" ||
				!strings.Contains(instructions, "comparisons") || !strings.Contains(history, reportText) ||
				!strings.Contains(next, formText) || !strings.Contains(next, reportText) {
				t.Error("定级报告续审缺少已核验的上轮结果或备案表出处")
			}
			writeCheckpointCompletion(w, "S1", reportText)
			return
		}
		if len(input.Messages) != 2 || input.Messages[0].Role != "system" || input.Messages[1].Role != "user" {
			t.Error("单次请求应只有本轮指令和输入")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := string(input.Messages[1].Content)
		instructions := string(input.Messages[0].Content)
		if strings.Contains(payload, `\"window\"`) {
			windows.Add(1)
			if n < 3 || n > 4 || !strings.Contains(payload, reportText) || strings.Contains(payload, formText) {
				t.Error("截断的报告应先独立补查原文分段，再跨材料续审")
			}
			var parts []aiContent
			var window struct{ Rules []Rule }
			if err := json.Unmarshal(input.Messages[1].Content, &parts); err != nil ||
				len(parts) != 1 || parts[0].Type != "text" ||
				json.Unmarshal([]byte(parts[0].Text), &window) != nil || len(window.Rules) == 0 {
				t.Error("原文分段没有明确待核对的规则")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			checkedWindowRules.Lock()
			for _, rule := range window.Rules {
				if windowRules[rule.ID] {
					t.Errorf("原文分段重复送审规则 %s", rule.ID)
				}
				windowRules[rule.ID] = true
			}
			checkedWindowRules.Unlock()
			writeScopedFixture(w, window.Rules, false)
			return
		}
		if strings.Contains(payload, outsideScopeText) || strings.Contains(payload, "范围外合成附件") ||
			containsOne(payload, []string{"专家意见", "委托书"}) {
			t.Error("模型请求不得携带范围外附件或要求审核其内容")
		}
		for _, requirement := range []string{
			"审核范围仅限定级报告和备案表",
			"缺少对比材料时，先审核现有证据", "语意是否通顺", "前后表述是否对应",
			"关联是否成立", "仅将证据不足的部分列为待复核",
		} {
			if !strings.Contains(instructions, requirement) {
				t.Errorf("第 %d 轮系统消息缺少 %q", n, requirement)
			}
		}
		if n < 3 && !strings.Contains(instructions, "单件结论为 manual 时也保留已核对字段的原文") {
			t.Error("逐件审核应为终审保留已有可核对字段的证据")
		}
		if !strings.Contains(payload, "fileReviews") {
			if input.ReasoningEffort != "high" {
				t.Errorf("单件审核应默认使用 high，实际 %q", input.ReasoningEffort)
			}
			if documents.Add(1) == 2 {
				close(bothStarted)
			}
			select {
			case <-bothStarted:
			case <-time.After(2 * time.Second):
				t.Error("两份材料必须同时发出请求")
			}
		}
		switch {
		case strings.Contains(payload, formText) && !strings.Contains(payload, "fileReviews"):
			if !strings.Contains(payload, formText) || strings.Contains(payload, reportText) {
				t.Error("备案表请求混入另一份原件")
			}
			if strings.Contains(instructions, "附件1 网络安全等级保护定级报告模版（2025版）") ||
				strings.Contains(payload, "textExcerptTruncated") {
				t.Error("定级报告专项规则及截断标识不应传给备案表")
			}
			for _, requirement := range []string{"附件2 网络安全等级保护备案表（2025版）",
				"表一 15", "部级单位", "选项左侧", "表四", "表五", "表六", "数据分类的最小单元",
				"模板依据定位", "填写框架，需确认后使用", "条件不成立的证据", "建议完善不计入缺陷",
				"完整读取相关范围", "尚未提供待审核的备案表",
				"表六由第二级及以上网络运营使用单位填写", "区分封面备案表编号与表二定级对象编号",
				"前两位是备案年份的后两位", "260001", "四位顺序号是 0001",
				filingObjectCountRule, "本次备案的定级对象总数必须为 1", "累计包含本次和同单位已备案对象",
				"表二 03 的对象类型可多选", "国家安全或地区安全、国计民生（四、五、五）",
				"未采用的技术分支不判缺项", filingDataExchangeRule,
			} {
				if !strings.Contains(instructions, requirement) {
					t.Errorf("备案表系统消息缺少 %q", requirement)
				}
			}
			writeBatchCompletion(w, "S1", formText)
		case strings.Contains(payload, reportText) && !strings.Contains(payload, "fileReviews"):
			if strings.Contains(instructions, "附件2 网络安全等级保护备案表（2025版）") {
				t.Error("定级报告单件审核不应接收备案表专项规则")
			}
			if !strings.Contains(payload, reportText) || strings.Contains(payload, formText) {
				t.Error("定级报告请求混入另一份原件")
			}
			if !strings.Contains(payload, partlyFilled) {
				t.Error("同段含占位符时，仍需送审该段已填写的事实")
			}
			for _, requirement := range []string{
				"附件1 网络安全等级保护定级报告模版（2025版）", "网络安全和数据安全保护责任",
				"R01-01 建设时间", "R01-02 建设主体", "R01-03 运行维护主体",
				"R01-04 安全主管部门", "R01-05 定级责任单位", "R01-06 保护责任声明",
				"R01-07 系统填报单位一致性", "unit.Name", "上级单位全称",
				"R02-01 定级对象名称 → system_information", "R02-02 物理环境", "R02-03 网络结构", "R02-04 网络边界",
				"R02-05 安全措施", "R02-06 设备部署", "R02-07 网络拓扑图", "R02-08 新技术和新应用",
				topologyAssetReviewRule, "拓扑图无法核验",
				"R03-01 业务独立性", "R03-02 主要功能", "R03-03 服务对象", "R03-04 系统规模",
				"R03-05 系统互联", "R03-07 正文与子系统表一致性",
				"明确声明本系统或其业务相对独立时",
				"R04-01 系统范围", "R04-02 数据类别", "R04-03 存储位置", "R04-04 数据责任",
				"R04-05 数据级别", "R04-06 数据使用范围与流转", "R04-07 数据处理环节",
				"个人信息和其他业务数据", "定级范围内的系统间交换", "与定级范围外的系统交换",
				"数据摆渡设备", "云服务模式", "数据处理环节", "未找到", "可替换句",
				"1、2、2", "2、3、4", "4、5、5", "重要数据至少第三级", "核心数据至少第四级", "较高者",
				"R01", "R14", "明确要求、条件要求、模板一致性、参考示例和模板建议",
				"身份证号码缺失不得扣分", "不把建议作为强制要求",
				"条件是否成立不明", "不擅定多客体汇总算法", "模板依据定位",
				"填写框架，需确认后使用", "涂黑情况无法核验", "同列表头正下方的实填单元格",
			} {
				if !strings.Contains(instructions, requirement) {
					t.Errorf("定级报告系统消息缺少审核要求 %q", requirement)
				}
			}
			if strings.Contains(instructions, "R03-06 数据调用") || strings.Contains(instructions, "与 R04 所述数据流转对照") {
				t.Error("定级报告模型不应再检查 R03-06 数据调用或与 R04 对照")
			}
			if !strings.Contains(payload, `\"textExcerptTruncated\":true`) {
				t.Error("定级报告的正文摘录被截断时应通知模型")
			}
			if !strings.Contains(payload, filingUnit) {
				t.Error("定级报告单件审核缺少本备案绑定的系统填报单位名称")
			}
			writeBatchCompletion(w, "S1", reportText)
		case strings.Contains(payload, "fileReviews"):
			if n != 6 || input.ReasoningEffort != "high" {
				t.Errorf("终审必须最后请求并默认使用 high，实际第 %d 次、%q", n, input.ReasoningEffort)
			}
			if !strings.Contains(payload, formText) || !strings.Contains(payload, reportText) ||
				strings.Contains(payload, unused) || !strings.Contains(payload, "fileReviews") {
				t.Error("终审输入缺少逐件核验结果或包含未引用的原件正文")
			}
			if !strings.Contains(instructions, "保留定级报告的章节定位、缺项和可替换句") ||
				!strings.Contains(instructions, "建议完善不得升级为缺陷") {
				t.Error("终审指令应保留定级报告的问题、修改建议及其依据性质")
			}
			if !strings.Contains(instructions, "保留备案表的模板依据定位") {
				t.Error("终审指令应保留备案表意见对应的模板依据")
			}
			if !strings.Contains(instructions, "按同一定级对象关联表二、表三和定级报告") {
				t.Error("终审指令应按对象关联备案表和定级报告")
			}
			if !strings.Contains(instructions, "定级责任单位、系统绑定单位 unit.Name") ||
				!strings.Contains(payload, filingUnit) {
				t.Error("终审缺少系统填报单位或定级责任单位一致性检查要求")
			}
			if !strings.Contains(instructions, topologyAssetReviewRule) {
				t.Error("终审指令应按同一定级对象核对拓扑图文的资产名称和数量")
			}
			if !strings.Contains(instructions, "对 R03 保留业务独立性的判断依据") {
				t.Error("终审指令应保留承载业务的独立性判断依据")
			}
			if !strings.Contains(instructions, "对 R04 保留数据类别、存储位置、数据责任、级别及使用和流转范围的核对结果") {
				t.Error("终审指令应保留承载数据的专项检查结果")
			}
			for _, requirement := range []string{
				"附件同名不能证明是同一个对象", "两份材料的原文依据",
				"同一规则存在已证实缺陷时使用 fail", "单件通过不能代替跨材料核对",
				"正文等级与结论表分项", "本次对象数、历史累计数和数据表张数",
				"不可根据顺序号推算数量", "同列表头正下方的实填单元格",
				filingObjectCountRule, "本次备案的定级对象总数必须为 1", "累计总数不得小于本次数",
				"表六（10）单位间数据流转", "每项 message 最多 800 字",
			} {
				if !strings.Contains(instructions, requirement) {
					t.Errorf("终审指令缺少 %q", requirement)
				}
			}
			writeBatchCompletion(w, "S2", reportText)
		default:
			t.Errorf("不应调用模型第 %d 次", n)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	form := auditFixture("filing_form", "备案表.docx", formText, unused)
	report := auditFixture("classification_report", "定级报告.docx",
		reportText, partlyFilled, strings.Repeat("甲", 1001))
	form.AttachmentID, report.AttachmentID = "form-id", "report-id"
	batch, err := model.AssessBatch(t.Context(), []Document{
		auditFixture("supporting", "范围外合成附件.docx", outsideScopeText),
		auditFixture(ExpertOpinion, "专家意见.docx", "不应送入模型的专家意见"),
		auditFixture(AuthorizationLetter, "委托书.docx", "不应送入模型的委托书"),
		form, {Kind: "supporting", FileName: "范围外合成附件.pdf"}, report,
	}, Unit{Name: filingUnit}, nil)
	results := batch.Checks
	if err != nil || calls.Load() != 6 || len(results) != len(Rules()) {
		t.Fatalf("应完成两份单件、原文分段、续审和终审，实际调用 %d 次，结果 %d，错误 %v", calls.Load(), len(results), err)
	}
	checkedWindowRules.Lock()
	for _, rule := range documentRules("classification_report") {
		if !windowRules[rule.ID] {
			t.Errorf("原文分段缺少规则 %s", rule.ID)
		}
	}
	checkedWindowRules.Unlock()
	if len(batch.Materials) != 2 || batch.Materials[0].AttachmentID != "form-id" ||
		batch.Materials[1].AttachmentID != "report-id" {
		t.Fatalf("逐份审核只应记录备案表和定级报告：%+v", batch.Materials)
	}
	if evidence := results[0].Evidence; len(evidence) != 1 || evidence[0].AttachmentID != "report-id" {
		t.Fatalf("终审引用未还原到正确附件：%+v", evidence)
	}
}

// TestDeepSeekSkipsBatchWithoutReviewDocuments 用途 验证只上传辅助材料时跳过模型请求。
// 参数 t 为本地模型替身及合成辅助附件的测试上下文。
// 返回值 无。
func TestDeepSeekSkipsBatchWithoutReviewDocuments(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeBatchCompletion(w, "", "")
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), []Document{
		auditFixture("filing_certificate", "合成证明.pdf", "合成证明正文"),
	}, Unit{}, nil)
	if !errors.Is(err, ErrNoReviewMaterials) || calls.Load() != 0 || len(batch.Materials) != 0 {
		t.Fatalf("只有范围外附件时应跳过 AI 审核，调用 %d 次，批次 %+v，错误 %v", calls.Load(), batch, err)
	}
}

// TestPreserveClassificationReportIssue 用途 验证终审与单件结论冲突时保留定级报告补写建议。
// 参数 t 用于核对最终条目的状态、说明和原件定位。
// 返回值 无。
func TestPreserveClassificationReportIssue(t *testing.T) {
	const suggestion = "一、（一）责任主体第2段，安全主管部门未找到。建议补写：由XX单位XX部门主管安全。"
	check := Result{
		RuleID: "responsible_entity", Status: "fail", Message: suggestion,
		Evidence: []Evidence{{AttachmentID: "report-id", Location: "第 2 段", Quote: "（一）责任主体"}},
	}
	results := []Result{{RuleID: check.RuleID, Status: "pass"}}
	preserveDocumentIssues(results, []reviewedDocument{
		{doc: Document{Kind: "filing_form"}, checks: []Result{{
			RuleID: check.RuleID, Status: "fail", Message: "备案表责任单位存在明确差异。",
		}}},
		{doc: Document{Kind: "classification_report"}, checks: []Result{check}},
	})
	got := results[0]
	if got.Status != "manual" || got.Message != suggestion ||
		len(got.Evidence) != 1 || got.Evidence[0] != check.Evidence[0] {
		t.Fatalf("终审应保留待复核的具体建议及其原件依据：%+v", got)
	}
}

// TestDeepSeekSummarizesReadableMaterial 验证保留可读材料的结论并记录其他材料无法读取。
// 参数 t 提供合成原件和本地 HTTP 模型替身。
// 返回值 无。
func TestDeepSeekSummarizesReadableMaterial(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeBatchCompletion(w, "S1", "独立原件")
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", MaxTokens: 4096, TimeoutSeconds: 5}, "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), []Document{
		auditFixture("filing_form", "备案表.docx", "独立原件"),
		{FileName: "损坏的定级报告.docx", Kind: "classification_report"},
	}, Unit{}, nil)
	if err != nil || calls.Load() != 2 || len(batch.Checks) != len(Rules()) ||
		len(batch.Materials) != 2 || batch.Materials[0].Status != "reviewed" ||
		batch.Materials[1].Status != "unreadable" {
		t.Fatalf("不可读材料应单独记录，同时汇总可读材料已有的检查结果：调用 %d 次，批次 %+v，错误 %v", calls.Load(), batch, err)
	}
}

// TestDeepSeekSummarizesManualFindings 验证原件都已审核但依据不足时仍完成 AI 终审。
// 参数 t 提供合成原件和两轮模型替身。
// 返回值 无。
func TestDeepSeekSummarizesManualFindings(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeBatchCompletion(w, "", "")
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", MaxTokens: 4096, TimeoutSeconds: 5}, "fixture-key")
	model.endpoint = server.URL
	results, err := model.Assess(t.Context(), []Document{
		auditFixture("filing_form", "备案表.docx", "备案表原文"),
	}, Unit{})
	if err != nil || calls.Load() != 2 || len(results) != len(Rules()) || results[0].Status != "manual" {
		t.Fatalf("原件都已审核时应汇总为待核实结论：调用 %d 次、结果 %d 项、错误 %v", calls.Load(), len(results), err)
	}
}

// writeBatchCompletion 以合成证据写入一份正式规则响应。
// 参数 w、source、quote 分别为响应、出处标识和本次核对的摘录。
// 返回值 无。
func writeBatchCompletion(w http.ResponseWriter, source, quote string) {
	items := make([]aiItem, 0, len(Rules()))
	for _, rule := range Rules() {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "需人工核实"}
		if rule.ID == "object_number" && source != "" && quote != "" {
			item.Status, item.Message, item.Evidence = "pass", "原件已核对", []aiCitation{{SourceID: source, Quote: quote}}
		}
		items = append(items, item)
	}
	body, _ := json.Marshal(map[string]any{"items": items})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}

// writeCheckpointCompletion 用途为返回续审阶段的单件结果与完整待核对照。
// 参数 w 为响应，id 和 quote 为一条经过验证的来源和摘录。
// 返回值 无。
func writeCheckpointCompletion(w http.ResponseWriter, id, quote string) {
	items := make([]aiItem, 0, len(Rules()))
	for _, rule := range Rules() {
		items = append(items, aiItem{RuleID: rule.ID, Status: "manual", Message: "待核实", Evidence: []aiCitation{{id, quote}}})
	}
	raw, _ := json.Marshal(map[string]any{"items": items, "comparisons": unresolvedComparisonFixtures(Rules())})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, raw)
}
