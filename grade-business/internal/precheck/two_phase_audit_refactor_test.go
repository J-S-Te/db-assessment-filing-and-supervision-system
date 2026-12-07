package precheck

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

// TestAuditRefactorWarmStartReturnsHardRules 用途 验证提交热材料时直接返回同版 Go 首版。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestAuditRefactorWarmStartReturnsHardRules(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','WARM-FIRST','合成系统','合成单位','合成机构','2',1)
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	items := []Material{
		{ID: "form", FileName: "备案表.docx", Kind: "filing_form"},
		{ID: "report", FileName: "定级报告.docx", Kind: "classification_report"},
	}
	var reads int
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: items}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		reads++
		return []filingaudit.Document{
			{Kind: items[0].Kind, AttachmentID: "form", FileName: items[0].FileName, Lines: []filingaudit.Line{
				{Text: "定级对象编号：26001", Location: "第1段"},
				{Text: "定级对象名称：合成系统", Location: "第2段", WordImages: []string{"word/media/one.png"}},
				{Text: "定级日期：2025年6月20日", Location: "第3段"},
			}},
			{Kind: items[1].Kind, AttachmentID: "report", FileName: items[1].FileName,
				VisualGaps: []filingaudit.CoverageGap{{Location: "第4段", Reason: "批准区域无法裁切"}}, Lines: []filingaudit.Line{
					{Text: "定级对象编号：26001", Location: "第1段"},
					{Text: "定级对象名称：合成系统", Location: "第2段"},
					{Text: "定级结论", Location: "第3段"},
					{Text: "报告落款日期：2025年6月19日", Location: "第4段"},
				}},
		}, filingaudit.Unit{}, nil
	})
	service.UsePreparedContent()
	first, err := service.start(ctx, filing, false)
	if err != nil || !first.PreparingMaterials || reads != 0 {
		t.Fatalf("冷提交应显示准备状态，err=%v，原件读取=%d", err, reads)
	}
	if err := service.prepareOnce(ctx); err != nil {
		t.Fatal(err)
	}
	docs, _, err := service.readPreparedContent(ctx, filing, items)
	if err != nil || len(docs) != 2 || len(docs[0].Lines[1].WordImages) != 1 || len(docs[1].VisualGaps) != 1 {
		t.Fatalf("预提取往返不得遗失嵌图定位和视觉待核，err=%v", err)
	}
	if _, err := service.claimFiling(ctx, filing); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	warm, err := service.start(ctx, filing, false)
	t.Logf("热提交至首版返回 %d ms", time.Since(start).Milliseconds())
	if err != nil || warm.ID != first.ID || warm.InitialReview == nil || reads != 1 {
		t.Fatalf("热提交应复用同批及预提取特征，err=%v，原件读取=%d", err, reads)
	}
	checks := warm.InitialReview.Coverage.Subchecks
	for _, key := range []string{"core_object_name", "core_grade_formula", "core_signature_order", "filing_cover_seal", "report_seal"} {
		if !slices.ContainsFunc(checks, func(item filingaudit.AuditSubcheck) bool { return item.Key == key }) {
			t.Errorf("首版缺少本地回执 %q", key)
		}
	}
	again, err := service.Get(ctx, filing, warm.ID)
	if err != nil || again.InitialReview == nil || len(again.InitialReview.Coverage.Subchecks) != len(checks) {
		t.Fatalf("轮询应读到同一份已落库首版，err=%v", err)
	}
	service.WithUnitSource(func(context.Context, string) (filingaudit.Unit, error) {
		return filingaudit.Unit{Name: "新单位事实"}, nil
	})
	outdated, err := service.start(ctx, filing, false)
	if !errors.Is(err, errAIInputSuperseded) || outdated.InitialReview != nil {
		t.Fatalf("重提不得返回运行批次绑定的旧单位首版，err=%v", err)
	}
	// 在热特征读取之后模拟并发换版，提交方仍持有上一版附件快照。
	service.WithUnitSource(func(ctx context.Context, id string) (filingaudit.Unit, error) {
		_, err := pool.Exec(ctx, "UPDATE business_cases SET material_revision=2 WHERE id=$1", id)
		return filingaudit.Unit{}, err
	})
	superseded, err := service.start(ctx, filing, false)
	if !errors.Is(err, errAIInputSuperseded) || superseded.InitialReview != nil {
		t.Fatalf("提交不得发布已换版的热首版，err=%v", err)
	}
	service.WithUnitSource(nil)
	service.source = func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 2, Materials: items}, nil
	}
	cold, err := service.start(ctx, filing, false)
	if err != nil || !cold.PreparingMaterials {
		t.Fatalf("换版后应领取新任务，err=%v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE filing_prechecks SET status='running',
		lease_until=clock_timestamp()-interval '1 second',check_profile='previous-profile'
		WHERE id=$1`, cold.ID); err != nil {
		t.Fatal(err)
	}
	var claim preparationClaim
	if err := pool.QueryRow(ctx, claimPreparationSQL, service.profile(), preparedContentProtocol).
		Scan(&claim.filing, &claim.revision, &claim.token, &claim.materials); err != nil {
		t.Fatal(err)
	}
	if err := service.finishTimedOutPreparation(ctx, claim); err != nil {
		t.Fatal(err)
	}
	ended, err := service.Get(ctx, filing, cold.ID)
	if err != nil || ended.Status != "failed" || ended.Stale || ended.Failure == "" {
		t.Fatalf("材料准备超时应结束排队并显示重审原因，err=%v", err)
	}
	retry, err := service.start(ctx, filing, false)
	if err != nil || retry.ID == cold.ID || !retry.PreparingMaterials {
		t.Fatalf("应可重新开始材料准备，err=%v", err)
	}
}
