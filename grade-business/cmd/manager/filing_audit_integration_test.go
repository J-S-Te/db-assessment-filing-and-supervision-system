package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"grade-business/internal/cases"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// TestCombinedDirectFilingPersistsBothScopes 验证合订原件经真实任务保存两类异常及原件范围。
// 参数 t 为使用合成 Word 原件和隔离 PostgreSQL 的测试上下文。
// 返回值 无。
func TestCombinedDirectFilingPersistsBothScopes(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, _, org, _ := accessSubjects(t, db)
	filing := accessFiling(t, db, "合订预审测试", "权限单位甲", "权限机构甲", unit, org)
	dir := t.TempDir()
	const name = "材料.docx"
	const formValue = "05767"
	const reportValue = "盖章状态：未盖章"
	const systemName = "综合档案系统"
	blob := filingAuditWord(t, "网络安全等级保护备案表", "备案单位：权限单位甲", "表一 单位基本情况",
		"05 行政区划代码", formValue, "表二 定级对象情况", "定级对象名称："+systemName,
		"定级报告", "定级对象描述", "定级对象名称："+systemName, reportValue)
	key := strings.Repeat("c", 48)
	if err := os.WriteFile(filepath.Join(dir, key), blob, 0o600); err != nil {
		t.Fatal(err)
	}
	var attachmentID string
	err := db.QueryRow(t.Context(), `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
		VALUES($1,$2,$3,$4,$5) RETURNING id::text`, filing, filingpolicy.DirectDocumentKind,
		name, key, len(blob)).Scan(&attachmentID)
	if err != nil {
		t.Fatal(err)
	}
	records, err := cases.New(db, dir, "合订预审测试")
	if err != nil {
		t.Fatal(err)
	}
	checks := precheck.New(db, materialSource(records), materialContent(records, nil))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		checks.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	started, err := checks.Start(ctx, filing)
	if err != nil {
		t.Fatal(err)
	}
	job := waitForCombinedFilingReview(t, checks, filing, started.ID)
	if job.Status != "succeeded" || len(job.Checks) != len(filingaudit.Rules()) || len(job.Findings) != 1 ||
		job.Findings[0].RuleID != "filing_document.present" ||
		job.Findings[0].AttachmentID != attachmentID {
		t.Fatalf("合订直传预审应完成当前目录并登记原件，实际为 %s，%d 项规则，材料记录 %+v",
			job.Status, len(job.Checks), job.Findings)
	}
	assertCombinedFilingEvidence(t, job, attachmentID, name, formValue, reportValue, systemName)
	if next, err := checks.Start(ctx, filing); err != nil || next.ID == job.ID {
		t.Fatalf("重复发起应归档已有完成批次，得到任务 %s：%v", next.ID, err)
	}
	archived, err := checks.Get(ctx, filing, job.ID)
	if err != nil || !reflect.DeepEqual(archived.Checks, job.Checks) {
		t.Fatalf("历史批次应保留两种范围的原件依据：%v", err)
	}
}

// assertCombinedFilingEvidence 用途 核对系统与单位的独立判定及不同材料范围的实填出处。
// 参数 t、job 为测试和已完成批次，attachmentID、name 为合订件的标识和名称。
// 参数 formValue、reportValue 为两份材料的缺陷引文，systemName 为共同的实填名称。
// 返回值 无。
func assertCombinedFilingEvidence(t *testing.T, job precheck.Job, attachmentID, name, formValue,
	reportValue, systemName string,
) {
	t.Helper()
	want := map[string]struct{ scope, value string }{
		filingaudit.UnitInformationRuleID: {"filing_form", formValue},
		"seals":                           {"classification_report", reportValue},
	}
	var systemMatch bool
	for _, check := range job.Checks {
		if check.RuleID == filingaudit.SystemInformationRuleID {
			matchingScopes := make(map[string]bool)
			for _, ref := range check.Evidence {
				if ref.AttachmentID == attachmentID && ref.Location != "" && strings.Contains(ref.Quote, systemName) {
					matchingScopes[ref.ScopeID] = true
				}
			}
			systemMatch = check.Status == "pass" && matchingScopes["filing_form"] && matchingScopes["classification_report"]
		}
		expected, present := want[check.RuleID]
		if !present || check.Status != "fail" {
			continue
		}
		for _, ref := range check.Evidence {
			if ref.AttachmentID == attachmentID && ref.FileName == name && ref.Location != "" &&
				ref.ScopeID == expected.scope && strings.Contains(ref.Quote, expected.value) {
				delete(want, check.RuleID)
				break
			}
		}
	}
	if len(want) > 0 {
		t.Fatalf("已完成批次缺少合订材料对应范围的异常证据：%v", want)
	}
	if !systemMatch {
		t.Fatalf("两份材料的系统名称一致应独立通过：%+v", job.Checks)
	}
}

// waitForCombinedFilingReview 等待真实工作进程将指定批次保存为终态。
// 参数 t、checks、filing、batch 分别为测试上下文、审核服务及两个业务标识。
// 返回值 从数据库读回的任务结果。
func waitForCombinedFilingReview(t *testing.T, checks *precheck.Service, filing, batch string) precheck.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := checks.Get(ctx, filing, batch)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status == "succeeded" || job.Status == "failed" {
			return job
		}
		select {
		case <-ctx.Done():
			t.Fatalf("等待合订预审结束超时，当前状态 %s", job.Status)
		case <-ticker.C:
		}
	}
}
