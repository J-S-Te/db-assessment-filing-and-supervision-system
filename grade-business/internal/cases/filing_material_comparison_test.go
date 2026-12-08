package cases

import (
	"testing"

	"grade-business/internal/filingaudit"
)

// TestFilingMaterialComparisonUsesCoverage 用途 核对修复、持续和新增以及尚未重新核验的状态。
// 参数 t 为独立的合成版本上下文。
// 返回值 无，状态或附件换版对应错误时失败。
func TestFilingMaterialComparisonUsesCoverage(t *testing.T) {
	old := []filingaudit.Issue{
		{ID: "old-open", RuleID: "assets", CheckKey: "topology_labels", Status: "pending", Message: "原待核",
			Evidence: []filingaudit.Evidence{{AttachmentID: "a", FileName: "报告.docx", ScopeID: "object-a", Location: "第 10 段"}}},
		{ID: "old-fixed", RuleID: "protection_level", CheckKey: "matrix", Status: "confirmed", Message: "矩阵冲突"},
		{ID: "old-unverified", RuleID: "responsible_person", CheckKey: "lead", Status: "pending", Message: "核对主管"},
	}
	next := old[0]
	next.ID, next.Message = "new-open", "换版后措辞不同"
	next.Evidence = append([]filingaudit.Evidence(nil), next.Evidence...)
	next.Evidence[0].AttachmentID = "b"
	current := []filingaudit.Issue{next, {ID: "introduced", RuleID: "seals", CheckKey: "stamp", Status: "pending", Message: "确认用章"}}
	coverage := &filingaudit.Coverage{Subchecks: []filingaudit.AuditSubcheck{{RuleID: "protection_level", Key: "matrix", Status: "checked"}}}
	result := compareMaterialVersions(old, current, coverage)
	if len(result.Fixed) != 1 || result.Fixed[0].ID != "old-fixed" || len(result.Open) != 2 ||
		result.Open[0].ID != "new-open" || result.Open[1].ID != "old-unverified" ||
		len(result.Introduced) != 1 || result.Introduced[0].ID != "introduced" {
		t.Fatalf("比对结果错误：%+v", result)
	}
}

// TestFilingMaterialComparisonUsesPriorCompletedVersion 用途 验证生产查询只读上一份已完成的材料版本。
// 参数 t 为隔离 PostgreSQL 事务、两个版本和一份失败批次。
// 返回值 无，选错材料版本或忽略当前核验回执时失败。
func TestFilingMaterialComparisonUsesPriorCompletedVersion(t *testing.T) {
	service, handler := fixtureService(t)
	filing := createFiling(t, handler, "QA-MATERIAL-DIFF")
	ctx := t.Context()
	old := []filingaudit.Issue{{ID: "old", RuleID: "protection_level", CheckKey: "matrix", Status: "confirmed", Message: "保护等级矩阵填报差异"}}
	coverage := &filingaudit.Coverage{Subchecks: []filingaudit.AuditSubcheck{{RuleID: "protection_level", Key: "matrix", Status: "checked"}}}
	for _, revision := range []int{1, 2} {
		state := "succeeded"
		if revision == 2 {
			state = "failed"
		}
		if _, err := service.db.Exec(ctx, `INSERT INTO filing_prechecks
			(filing_id,revision,materials,status,audit_issues,finished_at)
			VALUES ($1,$2,'[]',$3,$4,now())`, filing.ID, revision, state, old); err != nil {
			t.Fatal(err)
		}
	}
	var job string
	if err := service.db.QueryRow(ctx, `INSERT INTO filing_prechecks
		(filing_id,revision,materials,status,audit_issues,audit_coverage,finished_at)
		VALUES ($1,3,'[]','succeeded','[]',$2,now()) RETURNING id::text`, filing.ID, coverage).Scan(&job); err != nil {
		t.Fatal(err)
	}
	comparison, err := service.filingMaterialComparison(ctx, filing.ID, job)
	if err != nil || comparison.PreviousRevision != 1 || len(comparison.Fixed) != 1 ||
		len(comparison.Open) != 0 || len(comparison.Introduced) != 0 {
		t.Fatalf("应跳过未成功的材料版本：%+v，%v", comparison, err)
	}
}
