package filingaudit

import (
	"slices"
	"testing"

	"grade-business/internal/wordtext"
)

// TestLegacyTopologyLinksExplicitFigureReferenceAcrossBlankParagraph 验证旧 Word 的近邻图引语不依赖独立图片段带文字。
// 参数 t 提供真实段号、已确认内嵌图片及报告正文的合成输入。
// 返回值 无。
func TestLegacyTopologyLinksExplicitFigureReferenceAcrossBlankParagraph(t *testing.T) {
	const pictureLocation = "第 10 段"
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
			pictures := []wordtext.Picture{{Paragraph: 2, Name: "topology.png", VerifiedImage: true}}
			attachTopologyPictures(lines, pictures, true)
			var got string
			if slices.Contains(lines[2].TopologyImages, "topology.png") {
				got = lines[2].Location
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
	picture := wordtext.Picture{Paragraph: 0, Name: "topology.png", VerifiedImage: true}
	attachTopologyPictures(lines, []wordtext.Picture{picture}, true)
	if len(lines[0].TopologyImages) != 1 || lines[0].TopologyImages[0] != "topology.png" {
		t.Fatalf("同段的明确图引语应定位真实内嵌图片：%+v", lines)
	}
}

// TestWordTopologyCaptionKeepsNativeRecognition 用途 验证 DOCX 原有的标题识别范围。
// 参数 t 为带自由业务名称的合成原生 DOCX 段落。
// 返回值 无。
func TestWordTopologyCaptionKeepsNativeRecognition(t *testing.T) {
	lines := []Line{{Location: "第 1 段", Text: "某某业务专网拓扑图"}, {Location: "第 2 段"}}
	pictures := []wordtext.Picture{{Paragraph: 1, Name: "native.png", VerifiedImage: true}}
	attachTopologyPictures(lines, pictures, false)
	if !slices.Contains(lines[1].TopologyImages, "native.png") {
		t.Fatal("原生 DOCX 的业务图题仍应识别为拓扑图")
	}
}

// TestConvertedWordTopologyRejectsSharedCaptionPicture 用途 验证同图涉及两个图题时都保留待核。
// 参数 t 为包含两处明确图题和一张图片的合成转换正文。
// 返回值 无。
func TestConvertedWordTopologyRejectsSharedCaptionPicture(t *testing.T) {
	lines := []Line{
		{Location: "第 1 段", Text: "图 1 网络拓扑图"},
		{Location: "第 2 段", WordImages: []string{"shared.png"}},
		{Location: "第 3 段", Text: "图 2 网络拓扑图"},
	}
	pictures := []wordtext.Picture{{Paragraph: 1, Name: "shared.png", VerifiedImage: true}}
	attachTopologyPictures(lines, pictures, true)
	if len(lines[1].TopologyImages) != 0 || len(WordTopologyGaps(lines)) != 2 {
		t.Fatalf("图题归属不唯一时不能关联正文图像：%+v", lines)
	}
}
