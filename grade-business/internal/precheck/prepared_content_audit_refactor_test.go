package precheck

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestAuditRefactorPreparedContentLifecycle 用途 验证原件读取隔离、冷热复用、真实数据库落库和换版屏障。
// 参数 t 为专用 grade_business_test 数据库集成测试上下文。
// 返回值 无。
func TestAuditRefactorPreparedContentLifecycle(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','PREP-001','合成系统','合成单位','合成机构','2',1)
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	original := Material{ID: "fixture", Kind: "filing_form", FileName: "备案表.docx",
		Digest: strings.Repeat("a", 64)}
	snapshot := Snapshot{Revision: 1, Materials: []Material{original}}
	source := func(context.Context, string) (Snapshot, error) { return snapshot, nil }
	reads := 0
	allowOriginal := true
	extract := func(_ context.Context, id string, materials []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		reads++
		if !allowOriginal || id != filing || len(materials) != 1 {
			return nil, filingaudit.Unit{}, errors.New("测试原件当前不可打开")
		}
		return []filingaudit.Document{{AttachmentID: materials[0].ID, FileName: materials[0].FileName,
				Kind: materials[0].Kind, Lines: []filingaudit.Line{{Location: "第 1 段", Text: "定级对象名称：合成系统"}},
				LocalTopologyText: []filingaudit.TopologyText{{Location: "第 1 段", Text: "本机图像标签"}}}},
			filingaudit.Unit{Name: "合成单位"}, nil
	}
	service := New(pool, source, extract)
	service.UsePreparedContent()
	first, err := service.start(ctx, filing, false)
	if err != nil {
		t.Fatal(err)
	}
	var active sync.Map
	var workers sync.WaitGroup
	if err := service.dispatchReadyFilings(ctx, &active, &workers); err != nil {
		t.Fatal(err)
	}
	workers.Wait()
	assertProgressStage(t, service, filing, "queued", "")
	if reads != 0 {
		t.Fatal("审核 Worker 不得提前读取原件")
	}
	if err := service.prepareOnce(ctx); err != nil {
		t.Fatal(err)
	}
	allowOriginal = false
	restarted := New(pool, source, extract)
	restarted.UsePreparedContent()
	if err := restarted.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	finished, err := restarted.Get(ctx, filing, first.ID)
	if err != nil || finished.Status != "succeeded" || finished.CreatedAt == nil || finished.FinishedAt == nil ||
		finished.CheckedRuleCount == nil || finished.PassedRules == nil || finished.ElapsedMS == nil ||
		len(finished.Checks) != len(filingaudit.Rules()) || reads != 1 {
		t.Fatalf("从预提取到落库应只读一次原件，状态=%s，读取=%d，错误=%v", finished.Status, reads, err)
	}
	t.Logf("elapsed_ms=%d，边界为领取前入队到审核结果落库，本地规则和隔离 PostgreSQL",
		finished.FinishedAt.Sub(*finished.CreatedAt).Milliseconds())
	docs, _, err := restarted.readPreparedContent(ctx, filing, []Material{original})
	if err != nil || len(docs) != 1 || len(docs[0].LocalTopologyText) != 1 {
		t.Fatalf("预提取数据须保留原件和本机图像标签，错误=%v", err)
	}
	snapshot.Revision = 2
	snapshot.Materials = []Material{original}
	snapshot.Materials[0].Digest = strings.Repeat("b", 64)
	if _, err := pool.Exec(ctx, "UPDATE business_cases SET material_revision=2 WHERE id=$1", filing); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restarted.readPreparedContent(ctx, filing, []Material{original}); !errors.Is(err, errPreparedContentNotReady) {
		t.Fatalf("更换原件后不可读取旧快照特征，错误=%v", err)
	}
}
