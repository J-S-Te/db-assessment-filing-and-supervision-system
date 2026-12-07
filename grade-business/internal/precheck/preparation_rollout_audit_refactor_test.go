package precheck

import (
	"context"
	"sync"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestAuditRefactorPreparationRolloutQueue 用途 验证旧配置排队任务的冷提示和按新版特征接续。
// 参数 t 为专用隔离库测试上下文。
// 返回值 无。
func TestAuditRefactorPreparationRolloutQueue(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','PREP-ROLLOUT-001','样本系统','样本单位','样本机构','2',1)
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	material := Material{ID: "fixture", Kind: "filing_form", FileName: "合成备案表.docx"}
	source := func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: []Material{material}}, nil
	}
	before := New(pool, source)
	before.WithAssessor(&assessmentStub{profile: "before-rollout"})
	job, err := before.startWithAuthorization(ctx, filing, false, "synthetic-operator")
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	after := New(pool, source, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		reads++
		return []filingaudit.Document{{
			AttachmentID: material.ID, FileName: material.FileName, Kind: material.Kind,
			Lines: []filingaudit.Line{{Location: "第 1 段", Text: "定级对象名称：样本系统"}},
		}}, filingaudit.Unit{}, nil
	})
	var running Job
	var runningErr error
	after.WithAssessor(&assessmentStub{profile: "after-rollout", observe: func() {
		running, runningErr = after.Get(ctx, filing, job.ID)
	}})
	after.UsePreparedContent()
	cold, err := after.Get(ctx, filing, job.ID)
	if err != nil || cold.Stale || !cold.PreparingMaterials {
		t.Fatalf("旧配置排队任务应显示准备提示，stale=%v，preparing=%v，错误=%v", cold.Stale, cold.PreparingMaterials, err)
	}
	initial, err := after.start(ctx, filing, false)
	if err != nil || initial.ID != job.ID || !initial.PreparingMaterials {
		t.Fatalf("发起接口应复用队列并显示准备提示，合批 ID=%q，错误=%v", initial.ID, err)
	}
	if err := after.prepareOnce(ctx); err != nil {
		t.Fatal(err)
	}
	warm, err := after.Get(ctx, filing, job.ID)
	if err != nil || warm.PreparingMaterials || reads != 1 {
		t.Fatalf("新版特征就绪后应退出准备状态，preparing=%v，读取=%d，错误=%v", warm.PreparingMaterials, reads, err)
	}
	var active sync.Map
	var workers sync.WaitGroup
	if err := after.dispatchReadyFilings(ctx, &active, &workers); err != nil {
		t.Fatal(err)
	}
	workers.Wait()
	if runningErr != nil || running.Status != "running" || running.Stale || running.PreparingMaterials {
		t.Fatalf("领取旧任务后应正常显示当前审核阶段，状态=%s，stale=%v，准备=%v，错误=%v",
			running.Status, running.Stale, running.PreparingMaterials, runningErr)
	}
	finished, err := after.Get(ctx, filing, job.ID)
	if err != nil || finished.Status != "succeeded" || finished.Stale || reads != 1 {
		t.Fatalf("旧任务应使用新版特征正常结算，状态=%s，stale=%v，读取=%d，错误=%v",
			finished.Status, finished.Stale, reads, err)
	}
}
