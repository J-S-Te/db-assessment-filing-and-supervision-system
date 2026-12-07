package filingaudit

import "testing"

// TestMaskPersonalDataCoversContactDetails 验证手机号、座机和邮箱不进入模型或展示文本。
func TestMaskPersonalDataCoversContactDetails(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"联系人：13812345678", "联系人：138****5678"},
		{"联系电话：0576-12345678", "联系电话：0576-****"},
		{"联系电话：057612345678", "联系电话：0576-****"},
		{"邮箱：audit.team@example.com", "邮箱：[邮箱]"},
	} {
		if got := maskPersonalData(tc.input); got != tc.want {
			t.Errorf("maskPersonalData(%q)=%q，期望 %q", tc.input, got, tc.want)
		}
	}
}
