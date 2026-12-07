package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestProtectionReviewRetainsRelatedNarrative 用途 验证等级审核保留数据和服务论证需要的实际上下文。
// 参数 t 为包含无关键词正文、实际章节边界和无关附件的测试上下文。
// 返回值 无。
func TestProtectionReviewRetainsRelatedNarrative(t *testing.T) {
	const data = "档案主库收录近三年的办件材料。"
	const consequence = "窗口接收后须逐案人工登记，积压当日无法清除。"
	const service = "窗口值班人员通过柜台受理群众申请。"
	const unrelated = "封底联系地址另记。"
	doc := Document{Kind: report, AttachmentID: "report", FileName: "report.docx",
		Lines: wordLines([]string{
			"1、业务信息描述", data,
			"2、业务信息受到破坏时所侵害客体的确定", "社会秩序和公共利益。",
			"3、业务信息受到破坏时的侵害程度", "判定为严重损害。", consequence,
			"1、系统服务描述", service,
			"2、系统服务受到破坏时所侵害客体的确定", "社会秩序和公共利益。",
			"（四）附件", unrelated,
		})}
	var protection Rule
	for _, candidate := range Rules() {
		if candidate.ID == "protection_level" {
			protection = candidate
		}
	}
	group := selectedAuditRuleGroups([]Rule{protection})[0]
	_, summaryEvidence := summarySources([]reviewedDocument{{doc: doc}})
	grouped, _ := prepareDocumentSources(doc, &group)
	for label, sources := range map[string][]preparedSource{
		"逐件分组": grouped, "终审分组": selectGroupSources(summaryEvidence, group, nil),
	} {
		for _, text := range []string{data, consequence, service} {
			if !slices.ContainsFunc(sources, func(source preparedSource) bool {
				return source.Prompt.Text == text && source.Ref.Location != ""
			}) {
				t.Errorf("%s 缺少定级上下文 %q", label, text)
			}
		}
		if slices.ContainsFunc(sources, func(source preparedSource) bool { return source.Prompt.Text == unrelated }) {
			t.Errorf("%s 不应将下一无关章节纳入等级论证", label)
		}
	}
	prompt := reportPromptForGroup(group)
	if !strings.Contains(prompt, "R06 1、业务信息描述") || !strings.Contains(prompt, "R10 1、系统服务描述") {
		t.Error("等级分组应保留数据规模和系统服务的上下文要求")
	}
}

// TestProtectionSummaryReservesContextForBothParts 用途 防止长业务信息章节耗尽等级终审的全部论证额度。
// 参数 t 为不同长度的业务信息和系统服务章节测试上下文。
// 返回值 无。
func TestProtectionSummaryReservesContextForBothParts(t *testing.T) {
	const service = "柜台人员在业务高峰通过受理窗口办理申请。"
	lines := []string{"1、业务信息描述"}
	for range 40 {
		lines = append(lines, "窗口办理材料归档后以批次为单位集中整理。")
	}
	lines = append(lines, "1、系统服务描述", service)
	doc := Document{Kind: report, AttachmentID: "report", FileName: "report.docx", Lines: wordLines(lines)}
	files := []reviewedDocument{{doc: doc}}
	previouslyIncluded := appendBusinessSources(files, nil, make(map[Evidence]string))
	_, sources := summarySources(files)
	if !slices.ContainsFunc(sources, func(source preparedSource) bool {
		return source.Prompt.ProtectionContext && source.Prompt.Text == service
	}) {
		t.Fatal("安全等级终审需要为系统服务分项保留独立上下文")
	}
	if len(sources) > len(previouslyIncluded)+24 {
		t.Fatalf("上下文仍应受已有额度控制，实际 %d 个来源", len(sources))
	}
}
