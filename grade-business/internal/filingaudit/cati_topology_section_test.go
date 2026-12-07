package filingaudit

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestCATITopologyOCRTextUsesSameReport 用途 验证未批准图片区域也有独立的本机图文标签核验。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCATITopologyOCRTextUsesSameReport(t *testing.T) {
	d := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: wordLines([]string{
		"R02 定级对象构成", "在安全管理区部署核验服务器和数据库服务器，边界设备为甲路由器。", "R03 承载业务", "旁支服务器",
	}), LocalTopologyText: []TopologyText{{Location: "第 2 段 · 内嵌图像 image1.png",
		Text: "安全管理区\n数据库服务器\n旁支服务器\n联系人：13812345678"}}}
	job := semanticJob{owner: "对象甲", compact: true, bundle: bundleB, docs: []Document{doc}, checks: []checkpointRegistration{
		{"assets", "topology_ocr_labels", aiSemantic, bundleB, onReport, "R02"},
	}}
	job.sources = compactSemanticSources(d.semanticSources(doc, job.owner), job)
	var ocr preparedSource
	for _, src := range job.sources {
		if isTopologyOCRHint(src.Ref) {
			ocr = src
		}
	}
	if !strings.Contains(ocr.Prompt.Text, "数据库服务器") || strings.Contains(ocr.Prompt.Text, "13812345678") {
		t.Fatal("B 包应包含脱敏的实际拓扑标签，无需批准图像区域")
	}
	receipts := semanticJobReceipts(job, semanticReply{})
	if len(receipts) != 1 || receipts[0].result.Status != "pass" {
		t.Fatal("同一报告的已匹配标签应形成独立核验回执")
	}
	r := receipts[0].result
	if len(r.Evidence) < 2 || !strings.Contains(r.Message, "数据库服务器") || strings.Contains(r.Message, "旁支服务器") {
		t.Fatalf("核验应携带两侧真实出处且只包含同章共同标签，实际 %+v", r)
	}
	ocr.Prompt.Metadata.ObjectID = "对象乙"
	if got := semanticJobReceipts(job, semanticReply{}); got[0].result.Status == "pass" {
		t.Fatal("禁止使用其他对象的拓扑转写")
	}
}

// TestCATIReportSubsectionFallback 用途 验证本对象父章节容纳合写段落，明确子节不采兄弟节。
// 参数 t 为测试上下文。
// 返回值 无。
func TestCATIReportSubsectionFallback(t *testing.T) {
	d := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: wordLines([]string{
		"R03 承载业务", "与其他系统不存在互联情况。", "R04 承载数据", "调查问卷均为一般数据。",
		"R04-02 数据类别", "实填数据类别为调查问卷与录音文件。",
		"R04-05 数据级别", "当前记录均为一般数据。", "R05 安全责任", "独立章节",
	})}
	spec := checkpointRegistration{"carried_data", "report_data_classification", aiExtract, bundleE, onReport, "R04-05"}
	job := semanticJob{owner: "对象", compact: true, bundle: bundleE, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	all := d.semanticSources(doc, job.owner)
	job.sources = compactSemanticSources(all, job)
	if slices.ContainsFunc(job.sources, func(src preparedSource) bool {
		return strings.Contains(src.Prompt.Text, "实填数据类别")
	}) {
		t.Fatal("命中精确小节时不投喂兄弟小节")
	}
	doc.Lines = doc.Lines[:4]
	job.docs = []Document{doc}
	job.sources = compactSemanticSources(d.semanticSources(doc, job.owner), job)
	last := slices.IndexFunc(job.sources, func(src preparedSource) bool {
		return src.Prompt.Text == "调查问卷均为一般数据。"
	})
	if last < 0 {
		t.Fatal("未写小标题时回退整段父章节")
	}
	yes := true
	fact, err := json.Marshal(semanticFact{Value: "一般数据", RoleVerified: &yes, Quote: "调查问卷均为一般数据", SourceID: job.sources[last].Prompt.ID})
	if err != nil {
		t.Fatal(err)
	}
	reply := semanticReply{Facts: map[string][]json.RawMessage{spec.CheckpointID: {fact}}}
	if got := semanticJobReceipts(job, reply); got[0].result.Status != "pass" {
		t.Fatalf("合并段落的事实应通过：%+v", got)
	}
}

// TestCATICombinedParagraphReceipts 用途 验证 CATI 原件中合写的数据职责与互联陈述都有真实出处。
// 参数 t 为测试上下文，环境变量指定授权的本地定级报告。
// 返回值 无。
func TestCATICombinedParagraphReceipts(t *testing.T) {
	path := os.Getenv("GRADE_R03_CATI_DOCX")
	if path == "" {
		t.Skip("未指定本地 CATI 定级报告")
	}
	doc := parseLocalCatiFiling(t, path, report)
	d := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
	all := d.semanticSources(doc, "CATI")
	for key, section := range map[string]string{
		"report_data_categories": "R04-02", "report_data_classification": "R04-05",
		"report_data_exchange": "R04-06", "report_interconnection": "R03-05",
	} {
		i := slices.IndexFunc(checkpointRegistry, func(spec checkpointRegistration) bool {
			return spec.CheckpointID == key
		})
		if i < 0 {
			t.Fatalf("未注册 %s", key)
		}
		spec := checkpointRegistry[i]
		job := semanticJob{owner: "CATI", compact: true, bundle: spec.Bundle, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
		job.sources = compactSemanticSources(all, job)
		receipts := semanticJobReceipts(job, semanticReply{})
		result := receipts[0].result
		if result.Status != "pass" || len(result.Evidence) != 1 || result.Evidence[0].WordAnchor.Paragraph == 0 {
			t.Errorf("%s 合写项应有原件事实和坐标：%+v", section, result)
		}
	}
}
