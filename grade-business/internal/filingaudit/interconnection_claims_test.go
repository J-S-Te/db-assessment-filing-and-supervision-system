package filingaudit

import (
	"slices"
	"testing"
)

// TestClassifyExplicitInterconnectionText 用途 验证互联取证能区分当前实际连接、全面否定及语义边界。
// 参数 t 为仅使用合成报告句子和图像观察语句的测试上下文。
// 返回值 无。
func TestClassifyExplicitInterconnectionText(t *testing.T) {
	for _, tc := range []struct {
		text            string
		present, absent bool
	}{
		{"本系统实际与统一身份认证系统建立了网络连接", true, false},
		{"本定级对象通过政务专线接入统一身份认证平台", true, false},
		{"本系统通过API调用电子证照系统查询证照数据", true, false},
		{"本系统通过接口向数据共享平台推送办理数据", true, false},
		{"档案管理系统通过API向本系统推送档案数据", true, false},
		{"本系统↔统一身份认证系统", true, false},
		{"拓扑图显示本系统与资产管理系统存在跨边界链路", true, false},
		{"图中可见本系统与统一身份认证系统通过专线相连", true, false},
		{"拓扑图显示本系统、资产管理系统和交换机", false, false},
		{"存在拓扑图，图例标注为资产管理系统", false, false},
		{"本系统与电子证照系统通过HTTPS进行数据交换", true, false},
		{"网络互联情况：已与统一身份认证系统互联", true, false},
		{"本系统未与任何其他信息系统互联", false, true},
		{"本定级对象与其他系统之间不存在网络互联", false, true},
		{"无其他系统互联", false, true},
		{"系统互联情况：无", false, true},
		{"本系统无其他系统互联，仅通过人工CSV离线交换文件", false, true},
		{"本系统无其他系统互联。本系统已与统一认证系统互联。", true, true},
		{"本系统未与外部系统互联", false, false},
		{"本系统无对外互联。本系统与本单位档案管理系统互联。", true, false},
		{"本系统未与其他单位的系统互联", false, false},
		{"本系统与其他系统无直接互联", false, false},
		{"本系统与其他系统无跨边界链路", false, false},
		{"本系统与其他系统不存在双向互联", false, false},
		{"本系统尚未与统一认证系统互联", false, false},
		{"本系统网络、平台和互联接口说明", false, false},
		{"本系统与统一认证系统仅预留接口", false, false},
		{"本系统计划与统一认证系统互联", false, false},
		{"本系统此前与统一认证系统互联", false, false},
		{"历史网络互联情况；本系统与统一认证系统互联", false, false},
		{"后续规划；本系统无其他系统互联", false, false},
		{"本系统曾经没有与其他系统互联", false, false},
		{"如本系统与统一认证系统互联，应统一登记", false, false},
		{"本系统是否与其他系统互联？", false, false},
		{"本系统与统一认证系统互联？", false, false},
		{"本系统接入互联网并托管在政务云平台", false, false},
		{"本系统与档案管理系统通过人工导出CSV离线交换", false, false},
		{"本系统连接内部任务子系统", false, false},
		{"本系统的内部子系统与统一认证系统互联", false, false},
		{"机构门户系统与统一认证系统互联", false, false},
		{"其他系统说明：本系统与统一认证系统互联", false, false},
		{"摘录外部系统的说明，本系统与统一认证系统互联", false, false},
		{"乙系统报告称，本系统与统一认证系统互联", false, false},
		{"其他定级对象说明，本系统无其他系统互联", false, false},
		{"示例：本系统与统一认证系统互联", false, false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			present, absent := classifyInterconnectionText(tc.text)
			if present != tc.present || absent != tc.absent {
				t.Errorf("当前互联判定 = [有 %t，无 %t]，期望 [有 %t，无 %t]", present, absent, tc.present, tc.absent)
			}
		})
	}
}

// TestReportInterconnectionClaimsKeepsExactScopedQuotes 用途 验证定级报告取证使用本对象名、真实段落和连续原文。
// 参数 t 为同时含实际正文、另一对象、示例标题和空位置的合成报告测试上下文。
// 返回值 无。
func TestReportInterconnectionClaimsKeepsExactScopedQuotes(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "package-A", FileName: "材料.zip / 定级报告.docx", ScopeID: "报告范围-A",
		Lines: []Line{
			{Location: "第 1 段", Text: "定级对象名称：合成办案系统"},
			{Location: "第 2 段", Text: "（二）定级对象构成"},
			{Location: "第 3 段", Text: "合成办案系统与统一身份认证系统互联。其机房位于合成区。"},
			{Location: "第 4 段", Text: "合成办案系统无其他系统互联"},
			{Location: "第 5 段", Text: "其他对象：档案管理系统与统一身份认证系统互联"},
			{Location: "第 10 段", Text: "本系统与城市平台互联", Structure: &wordLocation{Section: "乙系统说明"}},
			{Location: "第 6 段", Text: "填表示例"},
			{Location: "第 7 段", Text: "本系统与共享交换平台互联"},
			{Location: "第 8 段", Text: "本系统无其他系统互联", Structure: &wordLocation{Section: "填表说明 / 示例"}},
			{Text: "本系统已与档案管理系统互联"},
		},
	}
	claims := reportInterconnectionClaims(doc)
	wantPresent := []Evidence{doc.evidenceAt("第 3 段", "合成办案系统与统一身份认证系统互联")}
	wantAbsent := []Evidence{doc.evidenceAt("第 4 段", "合成办案系统无其他系统互联")}
	if !slices.Equal(claims.present, wantPresent) || !slices.Equal(claims.absent, wantAbsent) {
		t.Fatalf("有互联依据 %+v，无互联依据 %+v；没有按当前对象和实际原件位置取证", claims.present, claims.absent)
	}
	doc.Kind = form
	claims = reportInterconnectionClaims(doc)
	if len(claims.present)+len(claims.absent) != 0 {
		t.Fatalf("非定级报告不能作为报告正文取证：%+v，%+v", claims.present, claims.absent)
	}
}

// TestReportInterconnectionClaimsSkipsHistoricalSection 用途 验证改造前标题下的陈述不会和现状否定形成冲突。
// 参数 t 为同时包含历史段落、无显式结构的续段和现状章节的合成 Word 报告测试上下文。
// 返回值 无。
func TestReportInterconnectionClaimsSkipsHistoricalSection(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "history-report", FileName: "合成报告.docx",
		Lines: []Line{
			{Location: "第 1 段", Text: "改造前网络拓扑", Structure: &wordLocation{Section: "改造前网络拓扑"}},
			{Location: "第 2 段", Text: "本系统与统一认证系统互联", Structure: &wordLocation{Section: "改造前网络拓扑"}},
			{Location: "第 3 段", Text: "本系统与旧档案管理系统互联"},
			{Location: "第 4 段", Text: "当前网络互联情况", Structure: &wordLocation{Section: "当前网络互联情况"}},
			{Location: "第 5 段", Text: "本系统无其他系统互联", Structure: &wordLocation{Section: "当前网络互联情况"}},
		},
	}
	claims := reportInterconnectionClaims(doc)
	want := []Evidence{doc.evidenceAt("第 5 段", "本系统无其他系统互联")}
	if len(claims.present) != 0 || !slices.Equal(claims.absent, want) {
		t.Fatalf("历史章节不应当作现状互联，有 %+v，无 %+v", claims.present, claims.absent)
	}
}
