package cases

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestFilingAuditDirectoryScopeUsesExactBoundUnit 用途 防止用表一信用代码切换本案件的单位或读取其他单位历史。
// 参数 t 为独立 PostgreSQL 模式中的备案与单位名录测试上下文。
// 返回值 无。
func TestFilingAuditDirectoryScopeUsesExactBoundUnit(t *testing.T) {
	service, _ := fixtureService(t)
	ctx := t.Context()
	const unitCode = "91330802MA1000001W"
	const otherCode = "91330803MA1000002C"
	var unit, other string
	if err := service.db.QueryRow(ctx, `INSERT INTO directory_parties
		(kind, scope_name, name, code, district, affiliation, superior_department)
		VALUES ('unit','甲档案','甲单位',$1,'柯城区','县','无')
		RETURNING id::text`, unitCode).Scan(&unit); err != nil {
		t.Fatal(err)
	}
	if err := service.db.QueryRow(ctx, `INSERT INTO directory_parties
		(kind, scope_name, name, code, district) VALUES ('unit','乙档案','乙单位',$1,'衢江区')
		RETURNING id::text`, otherCode).Scan(&other); err != nil {
		t.Fatal(err)
	}

	var current, approved string
	query := `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,status,directory_unit_id)
		VALUES ('filing',$1,$1,'甲单位','','2',$2,$3) RETURNING id::text`
	if err := service.db.QueryRow(ctx, query, "当前件", "approved", unit).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if err := service.db.QueryRow(ctx, query, "历史通过件", "approved", unit).Scan(&approved); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		number, status string
		unit           any
	}{
		{"未通过件", "draft", unit}, {"外单位件", "approved", other}, {"未绑定历史件", "approved", nil},
	} {
		if _, err := service.db.Exec(ctx, query, row.number, row.status, row.unit); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.db.Exec(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,status,directory_unit_id,cancelled_at)
		VALUES ('filing','已注销件','已注销件','甲单位','','2','approved',$1,clock_timestamp())`, unit); err != nil {
		t.Fatal(err)
	}

	scope, err := service.filingAuditDirectoryScope(ctx, current, []string{unitCode, otherCode})
	if err != nil || scope.code != unitCode || scope.record.Name != "甲单位" ||
		scope.record.District != "柯城区" || scope.record.Affiliation != "县" ||
		scope.record.SuperiorDepartment != "无" || !scope.incomplete ||
		!slices.Equal(scope.history, []string{approved + ":0"}) {
		t.Fatalf("只能读取本案授权的单位及通过记录，并标出未原子绑定的历史，实际 %+v，错误 %v", scope, err)
	}
	scope, err = service.filingAuditDirectoryScope(ctx, current, []string{otherCode})
	if err != nil || scope.code != "" || len(scope.history) != 0 {
		t.Fatalf("其他单位的精确信用代码不得越过本案件范围，实际 %+v，错误 %v", scope, err)
	}
	before, err := service.FilingAuditUnit(ctx, current)
	if err != nil || before.DirectoryAuthorityFingerprint == "" {
		t.Fatalf("已核定字段应计入单位快照指纹，错误 %v", err)
	}
	if _, err := service.db.Exec(ctx, "UPDATE directory_parties SET superior_department='合成主管部门' WHERE id=$1", unit); err != nil {
		t.Fatal(err)
	}
	after, err := service.FilingAuditUnit(ctx, current)
	if err != nil || after.DirectoryAuthorityFingerprint == "" ||
		after.DirectoryAuthorityFingerprint == before.DirectoryAuthorityFingerprint {
		t.Fatalf("修改受信字段后应使单位快照指纹变化，错误 %v", err)
	}
}

// TestFilingAuditDirectoryChecksReadsApprovedMultiObjectForms 用途 用正式批准件的原件核对对象数而非案卷件数。
// 参数 t 为独立 PostgreSQL 模式和临时附件目录的测试上下文。
// 返回值 无。
func TestFilingAuditDirectoryChecksReadsApprovedMultiObjectForms(t *testing.T) {
	service, _ := fixtureService(t)
	ctx := t.Context()
	const code = "91330802MA1000001W"
	var unit string
	if err := service.db.QueryRow(ctx, `INSERT INTO directory_parties
		(kind, scope_name, name, code, district) VALUES ('unit','测试档案','测试单位',$1,'柯城区')
		RETURNING id::text`, code).Scan(&unit); err != nil {
		t.Fatal(err)
	}
	query := `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,status,directory_unit_id)
		VALUES ('filing',$1,$1,'测试单位','','2',$2,$3) RETURNING id::text`
	var current, archived string
	if err := service.db.QueryRow(ctx, query, "当前件", "draft", unit).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if err := service.db.QueryRow(ctx, query, "历史通过件", "approved", unit).Scan(&archived); err != nil {
		t.Fatal(err)
	}

	historicWord := caseDirectoryAuditWord(t, code, "2", "2", "25001", "25002")
	historic, err := stageFile(service.attachmentDir, "历史备案表.docx", bytes.NewReader(historicWord))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.db.Exec(ctx, `INSERT INTO case_attachments
		(case_id,kind,file_name,file_key,size_bytes) VALUES ($1,'filing_form',$2,$3,$4)`,
		archived, historic.FileName, historic.fileKey, historic.Size); err != nil {
		t.Fatal(err)
	}
	currentWord := caseDirectoryAuditWord(t, code, "1", "3", "26001")
	lines, err := filingaudit.Parse(ctx, "当前备案表.docx", bytes.NewReader(currentWord), int64(len(currentWord)), nil)
	if err != nil {
		t.Fatal(err)
	}
	docs := []filingaudit.Document{{Kind: "filing_form", AttachmentID: "current", FileName: "当前备案表.docx", Lines: lines}}
	checks, err := service.FilingAuditDirectoryChecks(ctx, current, docs)
	found := slices.ContainsFunc(checks, func(item filingaudit.AuditSubcheck) bool {
		return item.Key == "filing_directory_approved_objects" && item.Status == "checked" &&
			strings.Contains(item.Message, "历史对象 2 个") && len(item.Evidence) == 2
	})
	if err != nil || !found {
		t.Fatalf("同一批准件的两个可信对象应与本次对象一起验算：实际 %+v，错误 %v", checks, err)
	}
}

// caseDirectoryAuditWord 用途 生成含表一总数和独立表二编号的合成 Word 原件。
// 参数 t、code、current、total、ids 为测试上下文、名录代码、本次及累计数量和对象编号。
// 返回值 可交由正式附件存储和 Word 解析器读取的 DOCX 字节。
func caseDirectoryAuditWord(t *testing.T, code, current, total string, ids ...string) []byte {
	t.Helper()
	var body strings.Builder
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	const cell = `<w:tc><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:tc>`
	body.WriteString(`<w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p><w:tbl>`)
	for _, row := range [][]string{
		{"01", "单位名称", "测试单位"}, {"02", "统一社会信用代码", code},
		{"14", "本次备案的定级对象数量", current}, {"15", "定级对象总数（含本次备案）", total},
	} {
		body.WriteString("<w:tr>")
		for _, text := range row {
			fmt.Fprintf(&body, cell, text)
		}
		body.WriteString("</w:tr>")
	}
	body.WriteString("</w:tbl>")
	for _, id := range ids {
		body.WriteString(`<w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl><w:tr>`)
		for _, text := range []string{"02", "定级对象编号", id} {
			fmt.Fprintf(&body, cell, text)
		}
		body.WriteString("</w:tr></w:tbl>")
	}
	body.WriteString("</w:body></w:document>")
	return buildFilingPackage(t,
		filingPackageFixtureMember{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`},
		filingPackageFixtureMember{"word/document.xml", body.String()},
	)
}
