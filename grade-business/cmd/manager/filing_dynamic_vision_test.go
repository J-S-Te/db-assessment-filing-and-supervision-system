package main

import "testing"

// TestFilingTopologyCaptionRecognizesActualCaption 用途 验证 PDF 动态区域依照图题而非任意正文。
// 参数 t 为本地图题识别测试上下文。
// 返回值 无，漏掉实际图题或把描述误认为图题时失败。
func TestFilingTopologyCaptionRecognizesActualCaption(t *testing.T) {
	for _, text := range []string{"图 2-1 网络拓扑图", "网络结构如下。\n图三 系统架构图\n其他说明"} {
		if !filingTopologyCaption(text) {
			t.Errorf("未识别图题 %q", text)
		}
	}
	if filingTopologyCaption("本节用于说明设备出入口，可参考附件中的系统架构图，内容仅供说明。") {
		t.Fatal("正文不是图题")
	}
}
