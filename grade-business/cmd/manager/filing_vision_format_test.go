package main

import "testing"

// TestEffectiveWordFormatUsesConvertedDOCX 用途 验证旧版 DOC 转换后按 DOCX 继续提取图片和拓扑。
func TestEffectiveWordFormatUsesConvertedDOCX(t *testing.T) {
	if got := effectiveWordFormat(".doc", true); got != ".docx" {
		t.Fatalf("转换后的 DOC 应使用 .docx 格式，实际 %q", got)
	}
	if got := effectiveWordFormat(".DOC", false); got != ".doc" {
		t.Fatalf("未转换附件应保留原格式，实际 %q", got)
	}
}
