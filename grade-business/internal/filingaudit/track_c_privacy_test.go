package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestTrackCPrivacyPrefersFilingNumberContext 用途 验证编号上下文优先使用业务编号占位符。
// 参数 t 为合成编号和身份证号的脱敏测试上下文。
// 返回值 无。
func TestTrackCPrivacyPrefersFilingNumberContext(t *testing.T) {
	const identity = "123456199001021234"
	const number = "3" + identity
	got := maskPersonalData("备案编号：" + number + "；身份证号：" + identity)
	want := "备案编号：" + platformNumberMask + "；身份证号：【身份证号已脱敏】"
	if got != want {
		t.Fatalf("同一行中应区分不同字段，实际 %q，预期 %q", got, want)
	}
}

// TestTrackCPrivacyQualitySharesRedactedSource 用途 验证跨格编号在送审及引文回查时使用同一占位符。
// 参数 t 为含分栏编号的合成备案表测试上下文。
// 返回值 无。
func TestTrackCPrivacyQualitySharesRedactedSource(t *testing.T) {
	const number = "3123456199001021234"
	doc := auditFixture(form, "合成备案表.docx")
	doc.Lines = wordLines([]string{"平台备案编号：", number, "另处引用：" + number})
	chunks := strings.Join(qualitySourceChunks([]Document{doc}, 50), "\n")
	if strings.Contains(chunks, number) || strings.Count(chunks, platformNumberMask) != 2 ||
		strings.Contains(chunks, "身份证号已脱敏") {
		t.Fatalf("质量送审应保留分栏并遮盖完整编号：%q", chunks)
	}
	ref := Evidence{FileName: doc.FileName, Location: doc.Lines[1].Location, Quote: platformNumberMask}
	if got, ok := qualityEvidence(ref, []Document{doc}); !ok || got.Location != doc.Lines[1].Location {
		t.Fatalf("脱敏证据应定位到实际值格：%+v，%v", got, ok)
	}
}

// TestTrackCPrivacyIgnoresPlaceholderComplaints 用途 拒收系统占位符误报，保留有独立依据的质量问题。
// 参数 t 为合成语义质量回执的验收上下文。
// 返回值 无。
func TestTrackCPrivacyIgnoresPlaceholderComplaints(t *testing.T) {
	doc := auditFixture(form, "合成表.docx", "云平台备案编号：3123456199001021234",
		"平台责任主主体：")
	number := Evidence{FileName: doc.FileName, Quote: "云平台备案编号：" + platformNumberMask}
	business := Evidence{FileName: doc.FileName, Quote: "平台责任主主体："}
	raw, err := json.Marshal(qualityWireResponse{Findings: []qualityWireFinding{
		{Category: "text", Type: "unclear", Message: "编号栏出现“" + platformNumberMask + "”，疑似无关内容或脱敏残留",
			Evidence: []Evidence{number}},
		{Category: "text", Type: "unclear", Message: "平台责任主体未填",
			Evidence: []Evidence{number, business}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	review, dropped, err := validateQualityResponse(raw, []Document{doc}, map[string]bool{"text": true})
	if err != nil || dropped != 1 || len(review.Findings) != 1 ||
		review.Findings[0].Message != "平台责任主体未填" {
		t.Fatalf("仅应排除脱敏标记误报：%+v，dropped=%d，%v", review, dropped, err)
	}
	if !strings.Contains(qualityWindowPrompt, "【*已脱敏】") ||
		!strings.Contains(qualityWindowPrompt, "脱敏残留") {
		t.Fatal("质量提示词应明确禁止将本机脱敏标记作为问题")
	}
}
