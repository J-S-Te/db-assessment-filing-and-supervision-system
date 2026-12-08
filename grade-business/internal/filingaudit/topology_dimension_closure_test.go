package filingaudit

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestTopologyOriginalDimensionsSurviveInvalidSibling 用途 验证原图请求与各维度的独立凭据。
// 参数 t 为合成报告和视觉回执测试上下文。
// 返回值 无。读取原图失败、已验维度丢失或未验维度被判通过时失败。
func TestTopologyOriginalDimensionsSurviveInvalidSibling(t *testing.T) {
	const location = "第 12 段 · 内嵌图像 image1.png"
	doc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx"}
	image := Image{Topology: true, RuleID: "assets", Location: location, MIME: "image/png",
		Data: []byte("fixture-original")}
	doc.TargetImages = []Image{image}
	job := targetVisionJob{doc: doc, image: image, sources: []preparedSource{
		{Prompt: promptSource{ID: "zones", Text: "系统分为业务区和安全管理区"},
			Ref: doc.evidenceAt("第 9 段", "系统分为业务区和安全管理区")},
		{Prompt: promptSource{ID: "boundary", Text: "业务区与管理区之间使用云防火墙隔离"},
			Ref: doc.evidenceAt("第 10 段", "业务区与管理区之间使用云防火墙隔离")},
	}}
	model := newDeepSeek(DeepSeekConfig{Model: "fixture", VisionModel: "fixture-vision"}, "fixture")
	wire, err := model.targetVisionWire(job)
	if err != nil || !strings.Contains(string(wire),
		"data:image/png;base64,"+base64.StdEncoding.EncodeToString(image.Data)) {
		t.Fatalf("原图未进入多模态请求: %v", err)
	}
	item := func(dimension, status, observed string, source preparedSource) map[string]any {
		return map[string]any{"dimension": dimension, "status": status, "observed": observed,
			"citation": map[string]string{"sourceId": source.Prompt.ID, "quote": source.Prompt.Text}}
	}
	raw, err := json.Marshal(map[string]any{"items": []any{
		item("zones", "match", "图中分为业务区和安全管理区", job.sources[0]),
		item("boundary", "conflict", "图中业务区与管理区直连，未标注云防火墙", job.sources[1]),
		item("links", "match", "图中业务区与管理区直连", job.sources[0]), "无效的部署项",
	}, "assets": []any{map[string]any{"diagram_name": 1}}})
	if err != nil {
		t.Fatal(err)
	}
	out := verifyTargetVision(job, raw)
	coverage := &Coverage{Gaps: []CoverageGap{{
		AttachmentID: doc.AttachmentID, FileName: doc.FileName, Location: location,
		Kind: GapKindVisualUnverified, SubcheckRuleID: "assets", SubcheckKey: "report_topology_scope",
		Reason: topologyTextAttentionMessage,
	}}}
	results := mergeTargetVisionReceipts(nil, coverage, append([]AuditSubcheck{out.AuditSubcheck}, out.details...))
	settleTargetVisionCoverage(coverage, doc)
	if len(results) != 1 || results[0].Status != "fail" || len(coverage.Subchecks) != 2 {
		t.Fatalf("同图已验证维度应独立保留: %+v / %+v", results, coverage.Subchecks)
	}
	for _, name := range []string{"安全域分区", "安全域边界"} {
		if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
			return check.Title == "拓扑图"+name && len(check.Evidence) == 2 &&
				check.Evidence[0].Kind == "image" && check.Evidence[0].Location == location
		}) {
			t.Fatalf("没有保留 %s 的原图和正文双侧依据", name)
		}
	}
	if len(coverage.Gaps) != 1 || strings.Contains(coverage.Gaps[0].Reason, "边界") ||
		!strings.Contains(coverage.Gaps[0].Reason, "连线") || coverage.Gaps[0].Location != location {
		t.Fatalf("只有未核验范围应在原图处保留待核: %+v", coverage.Gaps)
	}
}

// TestCloudImageProofSettlesOnlyItsOwnFallback 用途 防止已核的云证明重新发布看图待核。
// 参数 t 为同表四与另一份表四的隔离核验上下文。
// 返回值 无。已解决占位未清除或其他图像的待核被误删时失败。
func TestCloudImageProofSettlesOnlyItsOwnFallback(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx"}
	image := Image{RuleID: "filing_certificate", CertificateTechnology: "cloud", Location: "第 315 段 · 内嵌图像 image1.jpeg", Data: []byte("original")}
	doc.TargetImages = []Image{image}
	job := semanticJob{docs: []Document{doc}}
	spec := checkpointRegistration{RuleID: image.RuleID, CheckpointID: "cloud_certificate_content"}
	fallback := cloudVisionFallback{spec: spec, gap: CoverageGap{
		AttachmentID: doc.AttachmentID, FileName: doc.FileName, Location: "第 315 段",
		SubcheckRuleID: image.RuleID, SubcheckKey: spec.CheckpointID,
		Kind: GapKindVisualUnverified, Reason: "请核实证明内容",
	}}
	receipt := targetImageReceipt(targetVisionJob{doc: doc, image: image}, spec.CheckpointID, "云平台备案证明",
		"图上信息", "已核对", "", nil, []Evidence{doc.evidenceAt("第 306 段", "合成政务平台")})
	coverage := &Coverage{}
	restoreCloudVisionFallbacks([]semanticJob{job}, coverage, []AuditSubcheck{receipt}, []cloudVisionFallback{fallback})
	if len(coverage.Gaps) != 0 {
		t.Fatal("已核完的云证明又发布了旧提示")
	}
	fallback.gap.Location = "第 400 段"
	jobs := []semanticJob{job}
	restoreCloudVisionFallbacks(jobs, coverage, []AuditSubcheck{receipt}, []cloudVisionFallback{fallback})
	if len(coverage.Gaps) != 1 || len(jobs[0].local) != 1 || jobs[0].local[0].result.Status != "manual" {
		t.Fatal("不可清除其他位置的云证明待核")
	}
}

// TestSemanticReplyAcceptsOneJSONBlockWithNotes 用途 恢复被说明文字包裹的有效章节回执。
// 参数 t 为包含单一代码块、歧义回包与截断回包的测试上下文。
// 返回值 无。合法回执丢失或截断证据被补造时失败。
func TestSemanticReplyAcceptsOneJSONBlockWithNotes(t *testing.T) {
	const block = "```json\n" + `{"checks":{"report_data_processing":{"status":"pass","evidence":[{"block_id":"R04","exact_quote":"数据处理活动涉及存储和使用"}]}}}` + "\n```"
	raw := []byte("本次核验结果如下。\n" + block + "\n审核结束。")
	reply, ok := readSemanticReply(raw, true)
	item := reply.Checks["report_data_processing"]
	if !ok || item.Status != "pass" || len(item.Evidence) != 1 || item.Evidence[0].ExactQuote != "数据处理活动涉及存储和使用" {
		t.Fatalf("完整回执应保持原文: %+v", reply)
	}
	if _, ok := readSemanticReply([]byte(block+"\n"+block), true); ok {
		t.Fatal("不应任取多个候选回执中的任意一份")
	}
	if _, ok := readSemanticReply([]byte(strings.Replace(block, `"}]}}}`, `"}]}`, 1)), true); ok {
		t.Fatal("不能补造未闭合的回执")
	}
}

// TestCATIR02OriginalAndReportFacts 用途 核对同一真实原件的图像、R02 来源和独立实填回执。
// 参数 t 为 CATI 原件离线测试上下文，使用环境变量提供的本机文件。
// 返回值 无。图像、正文、锚点或本地检查点错配时失败。
func TestCATIR02OriginalAndReportFacts(t *testing.T) {
	path := os.Getenv("GRADE_R03_CATI_DOCX")
	if path == "" {
		t.Skip("未指定 CATI 定级报告原件")
	}
	doc := parseLocalCatiFiling(t, path, report)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	image, ok := FilingWordImage(file, info.Size(), "image1.png")
	paragraph := FilingTopologyImageLocation(doc.Lines, "image1.png")
	if !ok || paragraph != "第 12 段" || image.MIME != "image/png" || len(image.Data) == 0 {
		t.Fatalf("CATI 原图未定位到第 12 段: %s / %s", paragraph, image.MIME)
	}
	image.Topology, image.RuleID = true, "assets"
	image.Location = paragraph + " · " + image.Location
	doc.TargetImages = []Image{image}
	object := semanticObjects([]Document{doc})[0]
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	sources := model.semanticSources(doc, object.id)
	jobs := model.planTargetVision(WithTargetImageAuthorization(t.Context()), object, sources)
	if len(jobs) != 1 || len(model.planTargetVision(t.Context(), object, sources)) != 0 {
		t.Fatal("同报告原图任务必须唯一且须有审核授权")
	}
	for _, fact := range []string{"服务器区、安全管理区", "云FW、云WAP", "SBC网关", "与政务外网互通"} {
		if !slices.ContainsFunc(jobs[0].sources, func(src preparedSource) bool {
			return src.Prompt.Metadata.SectionCode == "R02" && strings.Contains(src.Prompt.Text, fact)
		}) {
			t.Errorf("原图任务缺少 R02 正文依据 %s", fact)
		}
	}
	if !validTopologyDimensionEvidence("links", "通过统计局政务云VPN网络，与安全管理区、政务云互通") {
		t.Fatal("CATI R02 的真实网络互通句必须支持连线维度")
	}
	for _, key := range []string{"report_technology_usage", "business_report_grade",
		"service_report_grade", "report_actual_final_grade"} {
		spec := checkpointRegistration{CheckpointID: key}
		receipt, ok := localSemanticReceipt(spec, object)
		if !ok || receipt.result.Status != "pass" || len(receipt.result.Evidence) == 0 {
			t.Errorf("CATI %s 未由本报告实际原文结清", key)
		}
	}
}
