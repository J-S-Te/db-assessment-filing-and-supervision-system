package precheck

import (
	"context"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestPrecheckKeepsTopologyOCRLocal 验证拓扑标签进入最终结论并保留原图位置。
// 参数 t 为不连接网络或数据库的备案预审测试上下文。
// 返回值 无。
func TestPrecheckKeepsTopologyOCRLocal(t *testing.T) {
	const label = "内部网络区 核心交换机"
	const location = "第 11 段 · 内嵌图像 image1.png"
	doc := filingaudit.Document{
		AttachmentID: "report-attachment", FileName: "备案材料.zip / 定级报告.docx", Kind: "classification_report",
		Lines:             []filingaudit.Line{{Location: "第 11 段", TopologyImages: []string{"image1.png"}}},
		LocalTopologyText: []filingaudit.TopologyText{{Location: location, Text: label}},
	}
	for _, mode := range []string{"local_rules", "deepseek"} {
		t.Run(mode, func(t *testing.T) {
			service := New(nil, func(context.Context, string) (Snapshot, error) {
				return Snapshot{Revision: 1}, nil
			}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
				return []filingaudit.Document{doc}, filingaudit.Unit{}, nil
			})
			if mode == "deepseek" {
				service.WithAssessor(&topologyIsolationProbe{t: t})
			}
			result, err := service.checkContents(t.Context(), "filing", 1, nil, nil,
				func(string, []filingaudit.MaterialReview, int) error { return nil })
			if err != nil || result.source != mode {
				t.Fatalf("预审路径不符：%s，错误 %v", result.source, err)
			}
			assertTopologyLabels(t, result.checks, doc.AttachmentID, doc.FileName, location, label)
		})
	}
}

type topologyIsolationProbe struct {
	assessmentStub
	t *testing.T
}

// Assess 模拟一条模型核验结论，同时检查本机拓扑标签未进入模型输入。
// 参数 ctx、docs、unit 分别为执行上下文、模型可用材料和单位名录。
// 返回值 缺少视觉观察的资产结论，错误为空。
func (probe *topologyIsolationProbe) Assess(_ context.Context, docs []filingaudit.Document,
	_ filingaudit.Unit,
) ([]filingaudit.Result, error) {
	if len(docs) != 1 || len(docs[0].LocalTopologyText) != 0 {
		probe.t.Error("本机拓扑文字进入了模型输入")
	}
	return []filingaudit.Result{{RuleID: "assets", Status: "manual", Message: "图文关系待核实。"}}, nil
}

// assertTopologyLabels 检查资产结论只将 OCR 标签作为可打开的原图证据。
// 参数 t、checks 为测试上下文和结论，attachment、file、location、label 为原件和图中文字。
// 返回值 无，若拓扑状态或证据有误则测试失败。
func assertTopologyLabels(t *testing.T, checks []filingaudit.Result, attachment, file, location, label string) {
	t.Helper()
	index := slices.IndexFunc(checks, func(item filingaudit.Result) bool { return item.RuleID == "assets" })
	if index < 0 {
		t.Fatal("缺少资产结论")
	}
	check := checks[index]
	if check.Status != "manual" || check.TopologyStatus != "pending" ||
		!strings.Contains(check.Message, "资产名称和数量") || strings.Contains(check.Message, "连线和边界") {
		t.Fatalf("本机文字不得把未核验的拓扑判为通过：%+v", check)
	}
	if !slices.ContainsFunc(check.Evidence, func(item filingaudit.Evidence) bool {
		return item.AttachmentID == attachment && item.FileName == file && item.Location == location &&
			item.Kind == "image_location" && strings.Contains(item.Quote, label)
	}) {
		t.Fatalf("本机拓扑文字缺少可打开的原图证据：%+v", check.Evidence)
	}
}
