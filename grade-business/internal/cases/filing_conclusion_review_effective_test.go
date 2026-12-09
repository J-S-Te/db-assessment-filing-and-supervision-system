package cases

import "testing"

// TestEffectiveConclusion 用途 验证人工确认把待核升级为有效缺陷，不修改原始结论。
func TestEffectiveConclusion(t *testing.T) {
	cases := []struct {
		kind, decision, want string
	}{
		{"pending", "confirmed", "defect"},
		{"defect", "confirmed", "defect"},
		{"pending", "dismissed", "dismissed"},
		{"defect", "checked", "checked"},
		{"attention", "", "attention"},
	}
	for _, tc := range cases {
		var review *conclusionReview
		if tc.decision != "" {
			review = &conclusionReview{Decision: tc.decision}
		}
		if got := effectiveConclusion(tc.kind, review); got != tc.want {
			t.Errorf("%s/%s 期望 %s，实际 %s", tc.kind, tc.decision, tc.want, got)
		}
	}
}
