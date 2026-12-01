package cases

import (
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestFilingNumberUsesCurrentIndustry 用途 验证终审用备案已保存行业与本单位历史编号签发。
// 参数 t 为隔离 PostgreSQL 和实际终审路由的测试上下文。
// 返回值 无。
func TestFilingNumberUsesCurrentIndustry(t *testing.T) {
	service, handler := fixtureService(t)
	if _, err := service.db.Exec(t.Context(), `
		INSERT INTO business_cases(kind,number,system_name,organization_name,assessment_org,level,status,cancelled_at) VALUES
		('filing','33080099007-25003','既有系统','批量测试单位','隔离机构','2','approved',now()),
		('filing','33080022009-25002','另一系统','另一单位','隔离机构','2','approved',NULL)`); err != nil {
		t.Fatal(err)
	}
	ready := preparePrefilledFiling(t, handler, bulkInstitution, "")
	if _, err := service.db.Exec(t.Context(), `
		INSERT INTO filing_prechecks(filing_id,revision,policy_version,materials,status,industry_type)
		SELECT c.id,c.material_revision,p.version,'[]','succeeded','银行' FROM business_cases c
		CROSS JOIN filing_material_policy p WHERE c.id=$1 AND p.singleton`, ready.ID); err != nil {
		t.Fatal(err)
	}
	assertError(t, reviewRequest(handler, filingsURL+"/"+ready.ID, approve, "", ready.Version),
		400, "filing_industry_unverified")
	setFilingNumberIndustry(t, service.db, ready.ID, "水利")
	assertFilingNumberDetail(t, handler, ready.ID, "", pendingFinal, true)
	year := filingNumberFixtureYear(t, service.db)
	readResponse[mutation](t, reviewRequest(handler, filingsURL+"/"+ready.ID, approve, "", ready.Version), 200)
	assertFilingNumberDetail(t, handler, ready.ID, "33080047007-"+year+"004", approved, false)

	next := preparePrefilledFiling(t, handler, bulkInstitution, "")
	setFilingNumberIndustry(t, service.db, next.ID, "其他")
	readResponse[mutation](t, reviewRequest(handler, filingsURL+"/"+next.ID, approve, "", next.Version), 200)
	assertFilingNumberDetail(t, handler, next.ID, "33080099007-"+year+"005", approved, false)
}

// TestFilingNumberRequiresConfirmedIndustry 用途 验证未核实行业须提示管理员，且不消耗序号。
// 参数 t 为数据库和正式备案路由的隔离测试上下文。
// 返回值 无。
func TestFilingNumberRequiresConfirmedIndustry(t *testing.T) {
	service, handler := fixtureService(t)
	ready := preparePrefilledFiling(t, handler, bulkInstitution, "")
	path := filingsURL + "/" + ready.ID
	assertError(t, reviewRequest(handler, path, approve, "", ready.Version), 400, "filing_industry_unverified")
	for _, industry := range []string{"待核实", "样例未列行业"} {
		setFilingNumberIndustry(t, service.db, ready.ID, industry)
		assertError(t, reviewRequest(handler, path, approve, "", ready.Version), 400, "filing_industry_unverified")
	}
	detail := readResponse[recordDetail](t, requestJSON(handler, http.MethodGet, path, nil), 200)
	if detail.Version != ready.Version || !slices.Contains(detail.FilingIndustryOptions, "其他") {
		t.Fatalf("待终审状态或可核实行业不符：%+v", detail)
	}
	decision := reviewInput{versionInput: versionInput{ready.Version}, Decision: approve, FilingIndustry: "无效值"}
	assertError(t, requestJSON(handler, http.MethodPost, path+"/review-actions", decision), 400, "invalid_input")
	decision.FilingIndustry = "其他"
	readResponse[mutation](t, requestJSON(handler, http.MethodPost, path+"/review-actions", decision), 200)
	expected := "33080099001-" + filingNumberFixtureYear(t, service.db) + "001"
	assertFilingNumberDetail(t, handler, ready.ID, expected, approved, false)
	list := readResponse[listResponse](t, requestJSON(handler, http.MethodGet, filingsURL+"?q="+expected, nil), 200)
	if len(list.Items) != 1 || list.Items[0].IndustryType != "其他" {
		t.Fatalf("列表未同步人工核实的行业：%+v", list)
	}
}

// TestConcurrentFilingNumberAllocation 用途 验证监管空号录入和并发终审不会发放重复序号。
// 参数 t 为独立数据库与正式备案路由的测试上下文。
// 返回值 无。
func TestConcurrentFilingNumberAllocation(t *testing.T) {
	service, handler := fixtureService(t)
	first := prepareUnnumberedAdminFiling(t, handler, "一号系统")
	second := prepareUnnumberedAdminFiling(t, handler, "二号系统")
	setFilingNumberIndustry(t, service.db, first.ID, "其他")
	setFilingNumberIndustry(t, service.db, second.ID, "其他")
	year := filingNumberFixtureYear(t, service.db)
	var workers sync.WaitGroup
	results := make(chan int, 2)
	for _, item := range []mutation{first, second} {
		workers.Go(func() {
			results <- reviewRequest(handler, filingsURL+"/"+item.ID, approve, "", item.Version).Code
		})
	}
	workers.Wait()
	close(results)
	for status := range results {
		if status != 200 {
			t.Fatalf("并发终审响应为 %d", status)
		}
	}
	var actual []string
	for _, item := range []mutation{first, second} {
		record := readResponse[recordDetail](t, requestJSON(handler, http.MethodGet, filingsURL+"/"+item.ID, nil), 200)
		actual = append(actual, record.Number)
		if record.Status != approved {
			t.Fatalf("终审状态为 %s", record.Status)
		}
	}
	slices.Sort(actual)
	if !slices.Equal(actual, []string{"33080099001-" + year + "001", "33080099001-" + year + "002"}) {
		t.Fatalf("并发后的正式编号为 %v", actual)
	}
}

// setFilingNumberIndustry 用途 保存编号测试需要的备案行业。
// 参数 t、db、id、industry 为测试上下文、隔离库、备案标识及行业名称。
// 返回值 无。
func setFilingNumberIndustry(t *testing.T, db *pgxpool.Pool, id, industry string) {
	t.Helper()
	_, err := db.Exec(t.Context(), "UPDATE business_cases SET industry_type=$2 WHERE id=$1", id, industry)
	if err != nil {
		t.Fatal(err)
	}
}

// prepareUnnumberedAdminFiling 用途 将无编号的监管录入备案通过正常入口推进到终审。
// 参数 t、handler、name 为测试上下文、路由和系统名称。
// 返回值 待终审备案的回执。
func prepareUnnumberedAdminFiling(t *testing.T, handler http.Handler, name string) mutation {
	t.Helper()
	form := sampleFiling("")
	form.SystemName = name
	draft := readResponse[mutation](t, requestJSON(handler, http.MethodPost, filingsURL, form), 201)
	path := filingsURL + "/" + draft.ID
	for _, kind := range []string{"filing_form", "classification_report"} {
		postMaterial(t, handler, path, kind)
	}
	sent := readResponse[mutation](t, requestJSON(handler, http.MethodPost, path+"/submit",
		versionInput{draft.Version + 2}), 200)
	return readResponse[mutation](t, reviewRequest(handler, path, approve, "", sent.Version), 200)
}

// filingNumberFixtureYear 用途 为正式编号断言读取独立数据库的北京时间两位年份。
// 参数 t、db 为测试上下文和隔离数据库。
// 返回值 当年年份的两位字符串。
func filingNumberFixtureYear(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	var year string
	if err := db.QueryRow(t.Context(), "SELECT to_char(clock_timestamp() AT TIME ZONE 'Asia/Shanghai', 'YY')").
		Scan(&year); err != nil {
		t.Fatal(err)
	}
	return year
}
