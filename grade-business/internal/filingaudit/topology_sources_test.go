package filingaudit

import (
	"testing"

	"grade-business/internal/wordtext"
)

// TestLegacyTopologyLinksExplicitFigureReferenceAcrossBlankParagraph 验证旧 Word 的近邻图引语不依赖独立图片段带文字。
// 参数 t 提供真实段号、已确认内嵌图片及报告正文的合成输入。
// 返回值 无。
func TestLegacyTopologyLinksExplicitFigureReferenceAcrossBlankParagraph(t *testing.T) {
	const pictureLocation = "第 10 段 · 旧版内嵌图像"
	for _, test := range []struct {
		name, caption, within string
		want                  string
	}{
		{"编号引语和排版空段", "2.2.1 系统网络拓扑图如下：", "", pictureLocation},
		{"完整图题和排版空段", "图 1 网络结构拓扑图", "", pictureLocation},
		{"隔开正文不能推断关联", "图 1 网络结构拓扑图", "以下为另一份材料的内容。", ""},
		{"普通讨论不作为配图依据", "本节说明如何审核网络拓扑图。", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			lines := []Line{
				{Location: "第 8 段", Text: test.caption},
				{Location: "第 9 段", Text: test.within},
				{Location: "第 10 段"},
			}
			pictures := []wordtext.EmbeddedPicture{{Paragraph: 10, MIME: "image/png"}}
			var got string
			for _, site := range FilingLegacyTopologySites(lines, pictures) {
				if site.Picture.Paragraph == 10 {
					got = site.Location
				}
			}
			if got != test.want {
				t.Fatalf("拓扑图片定位为 %q，期望 %q", got, test.want)
			}
		})
	}
}

// TestLegacyTopologyLinksSameParagraphFigureReference 验证明确引语和内嵌图片可以位于同一个旧 Word 正文段。
// 参数 t 提供与已核实版式相同的合成图引语和原件段号。
// 返回值 无。
func TestLegacyTopologyLinksSameParagraphFigureReference(t *testing.T) {
	lines := []Line{
		{Location: "第 10 段", Text: "系统网络拓扑图如下图所示："},
		{Location: "第 11 段", Text: "正文详细介绍网络安全边界和设备部署情况。"},
	}
	picture := wordtext.EmbeddedPicture{Paragraph: 10, MIME: "image/png"}
	sites := FilingLegacyTopologySites(lines, []wordtext.EmbeddedPicture{picture})
	if len(sites) != 1 || sites[0].Caption != "第 10 段" || sites[0].Location != "第 10 段 · 旧版内嵌图像" ||
		sites[0].Picture.Paragraph != 10 {
		t.Fatalf("同段落内的明确引语应定位已确认的原件图片：%+v", sites)
	}
}
