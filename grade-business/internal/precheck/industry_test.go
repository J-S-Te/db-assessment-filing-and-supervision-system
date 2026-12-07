package precheck

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"testing"

	"grade-business/internal/filingaudit"
)

type industryAssessor struct {
	assessmentStub
	industry string
	checks   []filingaudit.Result
}

// TestPrecheckKeepsSelectedOtherIndustryText 用途 核对「其他」的实填说明从原件
// 保存到单位审核结果，并随材料批次归档。
// 参数 t 为合成 Word 原件和隔离 PostgreSQL 的测试上下文。
// 返回值 无。
func TestPrecheckKeepsSelectedOtherIndustryText(t *testing.T) {
	const otherText = "数字档案  整理服务（公益）"
	doc := filingIndustryFormDocument(t, "□022银行 ☑99其他 "+otherText)
	for _, useModel := range []bool{false, true} {
		name := "本地规则"
		if useModel {
			name = "模型预审"
		}
		t.Run(name, func(t *testing.T) {
			assertSelectedOtherIndustryStored(t, doc, otherText, useModel)
		})
	}
}

// TestPrecheckPublishesIndustryConflictAfterModelPass 用途 确认已完成模型的单位信息
// 仍保留原件多选缺陷，并同步到覆盖和问题清单。
// 参数 t 为隔离数据库、完整模型替身和合成表一的测试上下文。
// 返回值 无。
func TestPrecheckPublishesIndustryConflictAfterModelPass(t *testing.T) {
	doc := filingIndustryFormDocument(t, "☑022银行 ☑99其他 不送审的实填说明")
	pool := isolatedPool(t)
	const id = "00000000-0000-4000-8000-000000000005"
	if _, err := pool.Exec(t.Context(), `INSERT INTO business_cases
		(id,kind,number,assessment_org,level,material_revision) VALUES ($1,'filing','QA-MULTI','测试机构','2',1)`, id); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{doc}, filingaudit.Unit{}, nil
	})
	service.WithAssessor(industryPassAssessor(doc))
	job := assertQueuedResult(t, service, id, "deepseek")
	assertPublishedIndustryConflict(t, job)
}

// industryPassAssessor 用途 构造带单位信息通过证据且不触发补查的模型审核替身。
// 参数 doc 为提供真实可引用段落的合成表一。
// 返回值 模型各规则均有结论的合成审核器。
func industryPassAssessor(doc filingaudit.Document) *industryAssessor {
	assessor := &industryAssessor{assessmentStub: assessmentStub{profile: "industry-conflict-fixture"}}
	for _, rule := range filingaudit.Rules() {
		check := filingaudit.Result{RuleID: rule.ID, Status: "manual", Message: "该项需人工确认。"}
		if rule.ID == filingaudit.UnitInformationRuleID {
			check.Status, check.Message = "pass", "单位信息已核对。"
			check.Evidence = []filingaudit.Evidence{{AttachmentID: doc.AttachmentID,
				FileName: doc.FileName, Location: doc.Lines[0].Location, Quote: doc.Lines[0].Text}}
		}
		assessor.checks = append(assessor.checks, check)
	}
	return assessor
}

// assertPublishedIndustryConflict 用途 对齐单位规则、覆盖统计、摘要计数与可引用的多选缺陷。
// 参数 t 为测试上下文，job 为从测试数据库回读的完成批次。
// 返回值 无。
func assertPublishedIndustryConflict(t *testing.T, job Job) {
	t.Helper()
	if !slices.ContainsFunc(job.Checks, func(check filingaudit.Result) bool {
		return check.RuleID == filingaudit.UnitInformationRuleID && check.Status == "fail" &&
			check.Industry != nil && check.Industry.Status == "manual" &&
			check.Industry.OtherText == "不送审的实填说明"
	}) {
		t.Fatalf("终态应保留单位信息多选及本地实填说明：%+v", job.Checks)
	}
	if job.Coverage == nil || !slices.ContainsFunc(job.Coverage.RuleExecutions, func(execution filingaudit.RuleExecution) bool {
		return execution.RuleID == filingaudit.UnitInformationRuleID && execution.Status == "issue_found"
	}) {
		t.Fatalf("已确认的多选应计入单位信息缺陷覆盖：%+v", job.Coverage)
	}
	recommendation := recommendReview(job)
	if recommendation.ConfirmedIssueCount != 1 || !slices.ContainsFunc(job.Issues, func(issue filingaudit.Issue) bool {
		return issue.RuleID == filingaudit.UnitInformationRuleID && issue.Status == "confirmed" &&
			issue.Field == "filing_industry" && len(issue.Evidence) == 2
	}) {
		t.Fatalf("多选应成为一条单独可复查的确认缺陷：%+v", job.Issues)
	}
}

// assertSelectedOtherIndustryStored 用途 检查入库说明、历史批次和备案行业码保持独立。
// 参数 t、doc、otherText、useModel 为测试上下文、原件、预期实填说明及是否启用模型替身。
// 返回值 无。
func assertSelectedOtherIndustryStored(t *testing.T, doc filingaudit.Document, otherText string, useModel bool) {
	t.Helper()
	pool := isolatedPool(t)
	const id = "00000000-0000-4000-8000-000000000004"
	if _, err := pool.Exec(t.Context(), `INSERT INTO business_cases
		(id,kind,number,assessment_org,level,material_revision) VALUES ($1,'filing','QA-OTHER','测试机构','2',1)`, id); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{doc}, filingaudit.Unit{}, nil
	})
	desiredCanonical := ""
	source := "local_rules"
	if useModel {
		service.WithAssessor(&industryAssessor{assessmentStub: assessmentStub{profile: "other-fixture"}, industry: "其他"})
		desiredCanonical, source = "其他", "deepseek"
	}
	first := assertQueuedResult(t, service, id, source)
	if _, err := startAuthorized(t, service, id); err != nil {
		t.Fatal(err)
	}
	archived, err := service.Get(t.Context(), id, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []Job{first, archived} {
		assertOtherIndustryResult(t, job, otherText)
	}
	var stored string
	if err := pool.QueryRow(t.Context(), `SELECT industry_type FROM business_cases WHERE id=$1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != desiredCanonical {
		t.Fatalf("备案行业字段应按原规则保存行业枚举，实际 %q", stored)
	}
}

// assertOtherIndustryResult 用途 检查真实预审批次公开的附加说明和行业证据归属。
// 参数 t、job、otherText 为测试上下文、数据库读回的批次和预期说明。
// 返回值 无。
func assertOtherIndustryResult(t *testing.T, job Job, otherText string) {
	t.Helper()
	for _, check := range job.Checks {
		if check.RuleID != filingaudit.UnitInformationRuleID {
			continue
		}
		industry := check.Industry
		if industry == nil || industry.Status != "verified" || industry.Label != "其他" ||
			industry.OtherText != otherText || industry.Evidence == nil || industry.Evidence.WordAnchor.Paragraph == 0 {
			t.Fatalf("应保留规范类别、原样说明和原件定位：%+v", industry)
		}
		return
	}
	t.Fatal("预审批次缺少单位信息")
}

// filingIndustryFormDocument 用途 用真实 Word 表格解析流程构建含行业选项的备案材料。
// 参数 t 为测试上下文，options 为合成备案表行业选项及其说明。
// 返回值 保留了表一字段位置的解析材料。
func filingIndustryFormDocument(t *testing.T, options string) filingaudit.Document {
	t.Helper()
	var raw bytes.Buffer
	writer := zip.NewWriter(&raw)
	entry, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
		<w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p>
		<w:tbl><w:tr><w:tc><w:p><w:r><w:t>13 行业类别</w:t></w:r></w:p></w:tc>
		<w:tc><w:p><w:r><w:t xml:space="preserve">` + options + `</w:t></w:r></w:p>
		</w:tc></w:tr></w:tbl></w:body></w:document>`
	if _, err := io.WriteString(entry, document); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	const name = "合成备案表.docx"
	lines, err := filingaudit.Parse(t.Context(), name, bytes.NewReader(raw.Bytes()), int64(raw.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	return filingaudit.Document{AttachmentID: "form", FileName: name, Kind: "filing_form", Lines: lines}
}

// AssessBatch 用途 模拟经过模型证据核对的备案行业结果。
// 参数 ctx、docs、unit、progress 为模型批次接口的上下文、原件、名录和进度回调。
// 返回值 含指定行业的合成审核结果与空错误。
func (assessor *industryAssessor) AssessBatch(_ context.Context, _ []filingaudit.Document, _ filingaudit.Unit,
	_ filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	return filingaudit.BatchResult{IndustryType: assessor.industry, Checks: assessor.checks}, nil
}

// TestPrecheckStoresFilingIndustry 验证各批次保留实际行业结论，备案只接收首次已核实的值。
// 参数 t 提供隔离 PostgreSQL 和预审执行上下文。
// 返回值 无。
func TestPrecheckStoresFilingIndustry(t *testing.T) {
	pool := isolatedPool(t)
	const id = "00000000-0000-4000-8000-000000000001"
	if _, err := pool.Exec(t.Context(), `INSERT INTO business_cases
		(id,kind,number,assessment_org,level,material_revision)
		VALUES ($1,'filing','QA-INDUSTRY','测试机构','2',1)`, id); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return nil, filingaudit.Unit{}, nil
	})
	assessor := &industryAssessor{assessmentStub: assessmentStub{profile: "industry-fixture"}, industry: "银行"}
	service.WithAssessor(assessor)
	first, err := startAuthorized(t, service, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	assertIndustry := func(jobID, expected string) {
		t.Helper()
		job, err := service.Get(t.Context(), id, jobID)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		var actual struct{ IndustryType string }
		if err := json.Unmarshal(raw, &actual); err != nil {
			t.Fatal(err)
		}
		if actual.IndustryType != expected {
			t.Fatalf("批次 %s 的行业应为 %q，实际 %q", job.ID, expected, actual.IndustryType)
		}
	}
	assertIndustry(first.ID, "银行")
	assessor.industry = "卫生"
	next, err := startAuthorized(t, service, id)
	if err != nil {
		t.Fatal(err)
	}
	assertIndustry(next.ID, "")
	if err := service.runOne(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	assertIndustry(next.ID, "卫生")
	assertIndustry(first.ID, "银行")
	var stored string
	if err := pool.QueryRow(t.Context(), `SELECT industry_type FROM business_cases WHERE id=$1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "银行" {
		t.Fatalf("备案行业应保留银行，实际 %q", stored)
	}
}

// TestPrecheckModelFailureDoesNotWriteFilingIndustry 用途 核对技术缺项允许展示独立行业证据，但保留原业务写入边界。
// 参数 t 提供隔离数据库、可独立识别行业的合成备案表及模拟模型故障。
// 返回值 无。
func TestPrecheckModelFailureDoesNotWriteFilingIndustry(t *testing.T) {
	doc := filingIndustryFormDocument(t, "☑022银行 □99其他")
	pool := isolatedPool(t)
	const id = "00000000-0000-4000-8000-000000000006"
	if _, err := pool.Exec(t.Context(), `INSERT INTO business_cases
		(id,kind,number,assessment_org,level,material_revision) VALUES ($1,'filing','QA-OFFLINE','测试机构','2',1)`, id); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{doc}, filingaudit.Unit{}, nil
	})
	service.WithAssessor(&assessmentStub{profile: "industry-offline-fixture", fail: true})
	job := assertQueuedResult(t, service, id, "deepseek")
	if !slices.ContainsFunc(job.Checks, func(check filingaudit.Result) bool {
		return check.RuleID == filingaudit.UnitInformationRuleID && check.Industry != nil &&
			check.Industry.Status == "verified" && check.Industry.Label == "银行"
	}) {
		t.Fatalf("模型故障时仍应展示原件的行业实选证据：%+v", job.Checks)
	}
	var stored string
	if err := pool.QueryRow(t.Context(), `SELECT industry_type FROM business_cases WHERE id=$1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "" {
		t.Fatalf("无模型审核结果时应保持备案行业字段，实际 %q", stored)
	}
}
