package precheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

type varyingSnapshotModel struct{ checkpointAssessorProbe }

// AssessWithCheckpoints 用途 模拟独立模型每次调用产生不同措辞且不保存单包缓存。
// 参数 ctx、docs、unit、progress、store 为本轮审核和已有检查点接口。
// 返回值 双文件可比较的结构化回执或进度错误。
func (m *varyingSnapshotModel) AssessWithCheckpoints(_ context.Context, docs []filingaudit.Document,
	_ filingaudit.Unit, progress filingaudit.BatchProgress, _ filingaudit.ReviewCheckpoints,
) (filingaudit.BatchResult, error) {
	m.calls++
	batch := filingaudit.BatchResult{Checks: []filingaudit.Result{{RuleID: "protection_level", Status: "pass",
		Message:  fmt.Sprintf("定级矩阵已核对（回执 %d）", m.calls),
		Evidence: []filingaudit.Evidence{{AttachmentID: "report", FileName: "报告.docx", Location: "第 2 段", Quote: "第二级"}},
	}}}
	for _, doc := range docs {
		batch.Materials = append(batch.Materials, filingaudit.MaterialReview{AttachmentID: doc.AttachmentID,
			FileName: doc.FileName, Status: "reviewed"})
	}
	return batch, progress(filingaudit.ReviewingMaterials, batch.Materials, len(docs))
}

// TestIdenticalAuditSnapshotsReplay 用途 用真实存储和完整后台链路验证同案同材料复跑的发布字节。
// 参数 t 为隔离 PostgreSQL、合成备案表和报告的测试上下文。
// 返回值 无，重复请求未命中、更新后命中旧值或显式刷新未生效时失败。
func TestIdenticalAuditSnapshotsReplay(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','AUDIT-SNAPSHOT','样例系统','样例单位','评测单位','2') RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	model := &varyingSnapshotModel{}
	unit := filingaudit.Unit{Name: "样例单位"}
	materials := []Material{
		{ID: "form", Kind: "filing_form", FileName: "备案表.docx", Digest: strings.Repeat("a", 64)},
		{ID: "report", Kind: "classification_report", FileName: "报告.docx", Digest: strings.Repeat("b", 64)},
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: materials}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{
			{AttachmentID: "form", FileName: "备案表.docx", Kind: "filing_form", Lines: []filingaudit.Line{{Location: "第 2 段", Text: "备案表 第二级"}}},
			{AttachmentID: "report", FileName: "报告.docx", Kind: "classification_report", Lines: []filingaudit.Line{{Location: "第 2 段", Text: "第二级"}}},
		}, unit, nil
	})
	service.WithAssessor(model)
	run := func(force bool) []byte {
		t.Helper()
		job, err := service.startWithAuthorization(ctx, filing, force, "test-actor")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.runOne(ctx, filing); err != nil {
			t.Fatal(err)
		}
		job, err = service.Get(ctx, filing, job.ID)
		if err != nil || job.Status != "succeeded" || job.Source != "deepseek" {
			t.Fatalf("复跑未完成：status=%s source=%s err=%v", job.Status, job.Source, err)
		}
		payload, err := json.Marshal([]any{job.Checks, job.Coverage, job.Issues})
		if err != nil {
			t.Fatal(err)
		}
		return payload
	}
	first := run(false)
	materials[0], materials[1] = materials[1], materials[0]
	if second := run(false); model.calls != 1 || !bytes.Equal(first, second) {
		t.Fatal("相同材料（不同附件顺序）应复用整案回执并逐字节发布相同记录")
	}
	unit.Name = "新单位名录"
	_ = run(false)
	if model.calls != 2 {
		t.Fatal("名录变化后应请求模型")
	}
	materials[0].Digest = strings.Repeat("c", 64)
	_ = run(false)
	if model.calls != 3 {
		t.Fatal("附件摘要变化后应请求模型")
	}
	forced := run(true)
	if latest := run(false); model.calls != 4 || !bytes.Equal(forced, latest) {
		t.Fatal("显式刷新应重新调用并更新同案缓存")
	}
}
