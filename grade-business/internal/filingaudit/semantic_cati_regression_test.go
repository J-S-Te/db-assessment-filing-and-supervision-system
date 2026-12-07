package filingaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestCATIIndependentCoreFields 用途 验证无报告编号时同名同单位的原件可逐字段核对。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCATIIndependentCoreFields(t *testing.T) {
	left := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1", "0", "0", "0"})
	start := len(left.Lines)
	left.Lines = append(left.Lines, Line{Location: "第20段", Text: "单位名称"},
		Line{Location: "第21段", Text: "合成市统计局"},
		Line{Location: "第22段", Text: "定级日期：2025年6月21日"})
	left.Lines[start].FormRow = fixtureFormRow(left, 1, start, start+1)
	right := goldenReport("", "甲业务系统", "第二级", "", false)
	right.Lines[0].Text = "定级对象名称：甲业务系统"
	right.Lines = append(right.Lines, Line{Location: "第20段", Text: "定级报告落款日期：2025年6月22日"},
		Line{Location: "第21段", Text: "定级日期：2025年6月21日"},
		Line{Location: "第22段", Text: "R01 责任主体"},
		Line{Location: "第23段", Text: "定级责任单位：合成市统计局"})
	objects := semanticObjects([]Document{left, right})
	if len(objects) != 1 || len(objects[0].documents) != 2 {
		t.Fatalf("报告无对象编号时同名同单位仍应配对，实际对象数 %d", len(objects))
	}
	matrix := semanticCoreMatrix(objects[0])
	for _, key := range []string{"core_object_name", "core_classifying_unit", "core_classification_date", "core_final_level"} {
		i := slices.IndexFunc(matrix, func(entry AuditSubcheck) bool { return entry.Key == key })
		if i < 0 || matrix[i].Status != "checked" || len(matrix[i].Evidence) != 2 {
			t.Errorf("%s 应独立通过且保留双边坐标，实际 %+v", key, matrix[i])
		}
	}

	wrong := right
	wrong.Lines = slices.Clone(right.Lines)
	wrong.Lines[len(wrong.Lines)-1].Text = "定级责任单位：其他单位"
	if got := semanticObjects([]Document{left, wrong}); len(got) != 2 {
		t.Fatal("同名但责任单位不同的材料不可自动配对")
	}
}

// TestCATINormalizedSemanticCitation 用途 验证当前回执允许排版差异并继续拒绝改字和串台。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCATINormalizedSemanticCitation(t *testing.T) {
	model := &DeepSeek{}
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report,
		Lines: []Line{{Location: "第1段", Text: "R03 承载业务情况"},
			{Location: "第2段", Text: "窗口接收申请：\n提供咨询服务"}}}
	sources := model.semanticSources(doc, "object-a")
	if len(sources) != 2 {
		t.Fatalf("预期包含标题和正文，得到 %d 条", len(sources))
	}
	index := indexPreparedSources(sources)
	spec := checkpointRegistration{"business_description", "report_business_functions", aiSemantic, bundleC, onReport, "R03-02"}
	quote := aiCitation{sources[1].Prompt.ID, "窗口接收申请: 提供咨询服务"}
	job := semanticJob{owner: "object-a", docs: []Document{doc}, compact: true}
	if !semanticCitationsAllowed(spec, job, []aiCitation{quote}, index) {
		t.Fatal("空白和全半角变化不应拒绝原句")
	}
	quote.Quote = "窗口拒收申请: 提供咨询服务"
	if semanticCitationsAllowed(spec, job, []aiCitation{quote}, index) {
		t.Fatal("改写原文的相似引文应被拦截")
	}
}

// TestCATISingleCheckpointRequest 用途 验证生产 JSON 正确带单位名录并只发送本项原件。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCATISingleCheckpointRequest(t *testing.T) {
	model := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	lines := []string{"备案封面", "填表说明"}
	for i := range 65 {
		lines = append(lines, fmt.Sprintf("第%d项填写说明，不是本案填报值", i))
	}
	start := len(lines) + 1
	lines = append(lines, "表一（ / ）单位基本情况", "06 单位负责人：合成人员", "分管网络安全工作",
		"表二（ / ）定级对象情况", "无关业务字段")
	doc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", Lines: wordLines(lines)}
	doc.Lines[start].FormRow = fixtureFormRow(doc, 1, start, start+1)
	rep := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
		Lines: wordLines([]string{"R01 责任主体", "其他报告规则材料", "R14 定级结论", "第二级"})}
	spec := checkpointRegistration{UnitInformationRuleID, unitLeadResponsibilityField, aiSemantic, bundleA, onForm, ""}
	job := semanticJob{compact: true, owner: "A", bundle: bundleA, docs: []Document{doc, rep}, checks: []checkpointRegistration{spec}}
	all := append(model.semanticSources(doc, job.owner), model.semanticSources(rep, job.owner)...)
	wide := semanticBundleSources(all, bundleA)
	job.sources = compactSemanticSources(all, job)
	if len(job.sources) == 0 || len(job.sources) > 3 || len(job.sources)*10 > len(wide)*3 {
		t.Fatalf("单项材料范围没有安全裁剪：旧=%d，新=%d", len(wide), len(job.sources))
	}
	unit := Unit{Name: "合成单位", Code: "91331002MA2TEST00X", District: "331002"}
	raw, err := model.semanticJobWire(job, unit)
	if err != nil {
		t.Fatal(err)
	}
	var wire completionInput
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	prompt, _ := wire.Messages[0].Content.(string)
	body, _ := wire.Messages[1].Content.(string)
	if len(wire.Messages) != 2 || strings.Count(prompt, "逐个处理 checkpoints") != 1 ||
		strings.Contains(prompt, "R01-07") || !strings.Contains(prompt, "<checkpoint_id>") ||
		strings.Contains(body, "填写说明") || strings.Contains(body, "其他报告规则材料") ||
		!strings.Contains(body, "合成单位") || !strings.Contains(body, "91331002MA2TEST00X") ||
		!strings.Contains(body, "331002") {
		t.Fatal("生产送审 JSON 的提示、规则或单位范围不正确")
	}
	src := job.sources[len(job.sources)-1]
	var answer semanticReply
	reply := fmt.Sprintf(`{"checks":{"%s":{"status":"pass","evidence":[{"block_id":"%s","exact_quote":%q}]}}}`,
		spec.CheckpointID, src.Prompt.ID, src.Prompt.Text)
	if err := json.Unmarshal([]byte(reply), &answer); err != nil {
		t.Fatal(err)
	}
	result := semanticJobReceipts(job, answer)[0]
	if result.absent || result.result.Status != "pass" {
		t.Fatalf("合法 checks 不依赖 facts 或重复规则编号：%+v", result)
	}
}

// TestCATICompactSubsystemRows 用途 验证实际报告的 R03 续表通过源编号绑定每行双栏。
// 参数 t 为测试上下文，可通过 GRADE_R03_CATI_DOCX 提供已授权原件。
// 返回值 无。
func TestCATICompactSubsystemRows(t *testing.T) {
	doc := subsystemReportFixture(t)
	if name := os.Getenv("GRADE_R03_CATI_DOCX"); name != "" {
		original, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer original.Close()
		info, err := original.Stat()
		if err != nil {
			t.Fatal(err)
		}
		lines, err := Parse(t.Context(), filepath.Base(name), original, info.Size(), nil)
		if err != nil {
			t.Fatal(err)
		}
		doc = Document{Kind: report, AttachmentID: "local-cati", FileName: filepath.Base(name), Lines: lines}
	}
	spec := checkpointRegistration{"business_description", reportSubsystemRowField, aiExtract, bundleC, onSubsystemRows, "R03-07"}
	job := semanticJob{compact: true, owner: "A", bundle: bundleC, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	job.sources = compactSemanticSources((&DeepSeek{}).semanticSources(doc, job.owner), job)
	_, rows := subsystemTableRows(doc.Lines)
	if len(rows) == 0 {
		t.Fatal("预期解析到子系统实填行")
	}
	ids := make(map[string]string)
	for _, src := range job.sources {
		ids[src.Ref.Location] = src.Prompt.ID
	}
	answer := semanticReply{}
	for _, row := range rows {
		if len(row.name) == 0 || len(row.function) == 0 {
			t.Fatal("测试原件中名称和功能必须各有实填")
		}
		answer.SubsystemRows = append(answer.SubsystemRows, []string{
			ids[doc.Lines[row.name[0]].Location], ids[doc.Lines[row.function[0]].Location]})
	}
	result := semanticJobReceipts(job, answer)[0].result
	if result.Status != "pass" || len(result.findings) != len(rows) {
		t.Fatalf("R03 实填行=%d，校验通过的行=%d，状态=%s", len(rows), len(result.findings), result.Status)
	}
	t.Logf("R03 实填及双栏可定位回执=%d", len(rows))
	answer.SubsystemRows[len(rows)-1][1] = answer.SubsystemRows[0][1]
	if missed := semanticJobReceipts(job, answer)[0].result; missed.Status != "manual" {
		t.Fatal("借用另一物理行的功能不得让续表通过")
	}
}
