package filingaudit

import "testing"

// TestObjectCoreNameNormalization 用途 验证系统名括号、引号、空白和泛化后缀归一化及 2-Gram 对齐。
func TestObjectCoreNameNormalization(t *testing.T) {
	cases := map[string]string{
		"《柯城区档案馆信息系统》":    "柯城区档案馆",
		"（柯城区档案馆）业务系统":    "柯城区档案馆",
		"柯城区档案馆　平台":       "柯城区档案馆",
		"柯城区档案馆管理系统（政务云）": "柯城区档案馆管理系统政务云",
	}
	for raw, want := range cases {
		if got := NormalizeObjectCoreName(raw); got != want {
			t.Fatalf("NormalizeObjectCoreName(%q)=%q, want %q", raw, got, want)
		}
	}
	if got := ObjectNameSimilarity("柯城区档案馆业务系统", "柯城区档案馆信息系统"); got < 0.65 {
		t.Fatalf("核心名称相似度应达到单对象兜底门槛，实际 %.2f", got)
	}
	if got := ObjectNameSimilarity("柯城区档案馆", "衢州市医保系统"); got >= 0.65 {
		t.Fatalf("无关系统不得被名称兜底绑定，实际 %.2f", got)
	}
}
