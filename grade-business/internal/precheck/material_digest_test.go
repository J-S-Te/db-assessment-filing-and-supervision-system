package precheck

import (
	"context"
	"testing"
)

// TestMaterialDigestChanged 验证快照与当前附件的摘要比较规则。
func TestMaterialDigestChanged(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	tests := []struct {
		name    string
		stored  []Material
		current []Material
		want    bool
	}{
		{"无快照不判过期", nil, []Material{{ID: id, Digest: "b"}}, false},
		{"摘要一致", []Material{{ID: id, Digest: "a"}}, []Material{{ID: id, Digest: "a"}}, false},
		{"摘要变化", []Material{{ID: id, Digest: "a"}}, []Material{{ID: id, Digest: "b"}}, true},
		{"附件被删除", []Material{{ID: id, Digest: "a"}}, nil, true},
		{"历史快照无摘要", []Material{{ID: id}}, []Material{{ID: id, Digest: "b"}}, false},
		{"当前无摘要时不误判", []Material{{ID: id, Digest: "a"}}, []Material{{ID: id}}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := materialDigestChanged(test.stored, test.current); got != test.want {
				t.Fatalf("materialDigestChanged = %v，期望 %v", got, test.want)
			}
		})
	}
}

// TestGetMarksStaleWhenMaterialDigestChanges 验证附件摘要变化后批次转为过期。
func TestGetMarksStaleWhenMaterialDigestChanges(t *testing.T) {
	pool := isolatedPool(t)
	ctx := context.Background()
	const filing = "00000000-0000-4000-8000-0000000000d1"
	current := Material{ID: "11111111-1111-4111-8111-111111111111", Kind: "filing_form",
		FileName: "备案表.docx", Digest: "digest-one"}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: []Material{current}}, nil
	})
	if _, err := startAuthorized(t, service, filing); err != nil {
		t.Fatalf("发起预审失败：%v", err)
	}
	job, err := service.Get(ctx, filing, "")
	if err != nil {
		t.Fatalf("读取预审失败：%v", err)
	}
	if job.Stale {
		t.Fatal("摘要一致时不应判为过期")
	}
	current.Digest = "digest-two"
	job, err = service.Get(ctx, filing, "")
	if err != nil {
		t.Fatalf("读取预审失败：%v", err)
	}
	if !job.Stale {
		t.Fatal("附件摘要变化后应判为过期")
	}
}
