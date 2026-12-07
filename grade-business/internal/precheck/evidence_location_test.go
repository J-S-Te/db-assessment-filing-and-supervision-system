package precheck

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"
	"grade-business/internal/filingaudit"
)

type evidenceCheckingAssessor struct {
	passingReview
	enabled bool
}

// EvidenceLocationEnabled 用途 为合成模型结果模拟引文回查配置。
// 参数 无。
// 返回值 测试选定的开关状态。
func (a *evidenceCheckingAssessor) EvidenceLocationEnabled() bool { return a.enabled }

// TestTerminalEvidenceLocationOptIn 用途 验证正常发布链路保留原判定，按开关附带且仅附带一条待核。
// 参数 t 为单元测试上下文；材料与模型结果为合成测试替身。
// 返回值 无；关闭时新增字段或待核、开启时降级或缺少待核则失败。
func TestTerminalEvidenceLocationOptIn(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		service := evidenceLocationService(nil, enabled)
		result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
			func(string, []filingaudit.MaterialReview, int) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		index := slices.IndexFunc(result.checks, func(check filingaudit.Result) bool { return check.RuleID == "business_description" })
		if index < 0 || result.checks[index].Status != "pass" {
			t.Fatalf("开关为 %t 时应保留通过结论：%+v", enabled, result.checks)
		}
		check := result.checks[index]
		pending := 0
		for _, issue := range check.Issues {
			if issue.Field == "evidence_location" && issue.Status == "pending" && len(issue.ID) == 64 {
				pending++
			}
		}
		if len(check.Evidence) != 1 {
			t.Fatalf("应保留原引文：%+v", check.Evidence)
		}
		state := check.Evidence[0].VerificationStatus
		if enabled && (pending != 1 || state != "unverifiable") || !enabled && (pending != 0 || state != "") {
			t.Fatalf("开关为 %t 时状态或待核数错误：%q / %d", enabled, state, pending)
		}
	}
}

// evidenceLocationService 用途 建立使用合成原件和无网络模型的预审服务。
// 参数 pool 为可选测试数据库连接池，enabled 为引文回查配置。
// 返回值 通过正常预审入口可使用的测试服务。
func evidenceLocationService(pool *pgxpool.Pool, enabled bool) *Service {
	doc := filingaudit.Document{AttachmentID: "report", Kind: "classification_report", FileName: "报告.docx",
		Lines: []filingaudit.Line{{Location: "第 1 段", Text: "承载业务为财务管理。"}}}
	ref := filingaudit.Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		Location: "第 1 段", Quote: "承载业务为不存在的内容"}
	item := filingaudit.Result{RuleID: "business_description", Status: "pass", Message: "原结论",
		Evidence: []filingaudit.Evidence{ref}}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{doc}, filingaudit.Unit{}, nil
	})
	service.WithAssessor(&evidenceCheckingAssessor{
		passingReview: passingReview{checks: []filingaudit.Result{item}}, enabled: enabled,
	})
	return service
}

// TestTerminalEvidenceLocationReadback 用途 验证终态和归档都保留引文标注及结果摘要。
// 参数 t 为隔离 PostgreSQL 测试上下文，模型和材料均为合成数据。
// 返回值 无；规则结论、待核问题或结果摘要不一致时失败。
func TestTerminalEvidenceLocationReadback(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','EVIDENCE-LOCATE','测试系统','测试单位','测试机构','2') RETURNING id::text`).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	service := evidenceLocationService(pool, true)
	started, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	job, err := service.Get(t.Context(), filing, started.ID)
	if err != nil || job.Status != "succeeded" {
		t.Fatalf("应读回已完成的批次：%+v，%v", job, err)
	}
	index := slices.IndexFunc(job.Checks, func(check filingaudit.Result) bool { return check.RuleID == "business_description" })
	if index < 0 || job.Checks[index].Status != "pass" ||
		len(job.Checks[index].Evidence) != 1 || job.Checks[index].Evidence[0].VerificationStatus != "unverifiable" {
		t.Fatalf("应保存原通过结论和引文标注：%+v", job.Checks)
	}
	pending := slices.IndexFunc(job.Issues, func(issue filingaudit.Issue) bool {
		return issue.RuleID == "business_description" && issue.Field == "evidence_location" && issue.Status == "pending"
	})
	if pending < 0 || !slices.ContainsFunc(job.Checks[index].Issues, func(issue filingaudit.Issue) bool {
		return issue.ID == job.Issues[pending].ID
	}) {
		t.Fatalf("终态问题和规则快照应持有同一条待核：%+v", job.Issues)
	}
	if job.ResultSHA256 == "" || job.ResultSHA256 != resultDigest(job.Checks, job.Coverage) {
		t.Fatal("终态摘要必须覆盖已持久化的引文标注")
	}
	if _, err := startAuthorized(t, service, filing); err != nil {
		t.Fatal(err)
	}
	archived, err := service.Get(t.Context(), filing, started.ID)
	if err != nil || archived.ResultSHA256 != job.ResultSHA256 ||
		archived.ResultSHA256 != resultDigest(archived.Checks, archived.Coverage) {
		t.Fatalf("归档批次的引文标注和摘要应能一起核对：%v", err)
	}
}

type evidenceContractSchema struct {
	Reference  string                            `yaml:"$ref"`
	Properties map[string]evidenceContractSchema `yaml:"properties"`
	Required   []string                          `yaml:"required"`
	Enum       []string                          `yaml:"enum"`
	Items      *evidenceContractSchema           `yaml:"items"`
}

// TestEvidenceLocationSchemaMatchesOpenAPI 用途 验证预审各引文投影沿用同一可选定位状态契约。
// 参数 t 为单元测试上下文。
// 返回值 无；字段变成必填、漏写投影或缺少枚举值时失败。
func TestEvidenceLocationSchemaMatchesOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Components struct {
			Schemas map[string]evidenceContractSchema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	schemas := document.Components.Schemas
	issues := schemas["FilingAuditIssue"].Properties["evidence"].Items
	if issues == nil {
		t.Fatal("问题引文必须有条目契约")
	}
	industry := schemas["FilingMaterialCheck"].Properties["industry"].Properties["evidence"]
	for name, schema := range map[string]evidenceContractSchema{
		"规则": schemas["FilingMaterialEvidence"], "问题": *issues, "行业": industry,
	} {
		if slices.Contains(schema.Required, "verificationStatus") ||
			schema.Properties["verificationStatus"].Reference != "#/components/schemas/EvidenceVerificationStatus" {
			t.Fatalf("%s引文未声明可选的定位状态：%+v", name, schema)
		}
	}
	if !slices.Equal(schemas["EvidenceVerificationStatus"].Enum, []string{"verified", "unverifiable", "not_checked"}) {
		t.Fatalf("引文定位枚举与 Go 状态不一致：%+v", schemas["EvidenceVerificationStatus"].Enum)
	}
}
