package cases

import (
	"net/url"
	"testing"
)

// TestFilingListPrecheckStatus 核对当前预审状态和已保存行业的独立显示及检索。
// 参数 t 为隔离数据库和真实 HTTP 路由的测试上下文。
// 返回值 无。
func TestFilingListPrecheckStatus(t *testing.T) {
	service, handler := fixtureService(t)
	item := createFiling(t, handler, "QA-PRECHECK-LIST")
	path := filingsURL + "?q=QA-PRECHECK-LIST"
	postMaterial(t, handler, filingsURL+"/"+item.ID, "filing_form")
	_, err := service.db.Exec(t.Context(), `INSERT INTO filing_prechecks
		(filing_id, revision, materials, status, industry_type)
		VALUES ($1, 0, '[]', 'succeeded', '银行')`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertListPrecheck := func(listPath, wantStatus, wantIndustry string) {
		t.Helper()
		wantIndustryStatus := ""
		if wantIndustry != "" {
			wantIndustryStatus = "verified"
		}
		items := readResponse[itemResponse[recordRow]](t, requestJSON(handler, "GET", listPath, nil), 200).Items
		if len(items) != 1 || items[0].PrecheckStatus != wantStatus || items[0].IndustryType != wantIndustry ||
			items[0].IndustryStatus != wantIndustryStatus {
			t.Fatalf("预审状态和行业应为 %q/%q，实际列表为 %+v", wantStatus, wantIndustry, items)
		}
	}
	assertListPrecheck(path, "", "")
	industryPath := filingsURL + "?q=" + url.QueryEscape("银行")
	assertNoIndustrySearchResults := func() {
		t.Helper()
		items := readResponse[itemResponse[recordRow]](t, requestJSON(handler, "GET", industryPath, nil), 200).Items
		if len(items) != 0 {
			t.Fatalf("行业尚未保存时应排除在行业搜索结果外，实际列表为 %+v", items)
		}
	}
	assertNoIndustrySearchResults()
	_, err = service.db.Exec(t.Context(), `INSERT INTO filing_prechecks
		(filing_id, revision, materials) VALUES ($1, 1, '[]')`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertListPrecheck(path, "queued", "")
	if _, err := service.db.Exec(t.Context(), `UPDATE business_cases
		SET industry_type='银行' WHERE id=$1`, item.ID); err != nil {
		t.Fatal(err)
	}
	assertListPrecheck(path, "queued", "银行")
	assertListPrecheck(industryPath, "queued", "银行")
	for _, status := range []string{"running", "succeeded", "failed"} {
		_, err := service.db.Exec(t.Context(), `UPDATE filing_prechecks SET status=$2,
			check_source='deepseek', check_results='[{"ruleId":"system_and_unit","industry":{"status":"manual"}}]'
			WHERE filing_id=$1 AND revision=1`, item.ID, status)
		if err != nil {
			t.Fatal(err)
		}
		assertListPrecheck(path, status, "银行")
		assertListPrecheck(industryPath, status, "银行")
		if status == "succeeded" {
			institutionPath := "/api/v1/institution/filings?q=QA-PRECHECK-LIST&institution=" + url.QueryEscape("测评中心")
			assertListPrecheck(institutionPath, "", "")
		}
	}
	if _, err := service.db.Exec(t.Context(), `UPDATE filing_prechecks
		SET status='succeeded' WHERE filing_id=$1 AND revision=1`, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.db.Exec(t.Context(), `UPDATE filing_material_policy SET version=version+1`); err != nil {
		t.Fatal(err)
	}
	assertListPrecheck(path, "", "银行")
	assertListPrecheck(industryPath, "", "银行")
}

// TestFilingListShowsManualIndustryOnlyForCurrentReview 用途为核对待核行业随当前审核结果显示。
// 参数 t 为隔离数据库和实际备案列表路由的测试上下文。
// 返回值 无。
func TestFilingListShowsManualIndustryOnlyForCurrentReview(t *testing.T) {
	service, handler := fixtureService(t)
	item := createFiling(t, handler, "QA-AI-INDUSTRY")
	_, err := service.db.Exec(t.Context(), `INSERT INTO filing_prechecks
		(filing_id,revision,materials,status,check_source,check_results)
		VALUES ($1,0,'[]','succeeded','deepseek',
		    '[{"ruleId":"system_and_unit","industry":{"status":"manual"}}]')`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := filingsURL + "?q=QA-AI-INDUSTRY"
	rows := readResponse[itemResponse[recordRow]](t, requestJSON(handler, "GET", path, nil), 200).Items
	if len(rows) != 1 || rows[0].IndustryStatus != "manual" || rows[0].IndustryType != "" {
		t.Fatalf("拆分前的行业待核状态应保持可读：%+v", rows)
	}
	_, err = service.db.Exec(t.Context(), `UPDATE filing_prechecks
		SET check_results='[{"ruleId":"unit_information","industry":{"status":"manual"}}]'
		WHERE filing_id=$1 AND revision=0`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	rows = readResponse[itemResponse[recordRow]](t, requestJSON(handler, "GET", path, nil), 200).Items
	if len(rows) != 1 || rows[0].IndustryStatus != "manual" || rows[0].IndustryType != "" {
		t.Fatalf("拆分后的单位信息行业项应显示待核实：%+v", rows)
	}

	postMaterial(t, handler, filingsURL+"/"+item.ID, "filing_form")
	rows = readResponse[itemResponse[recordRow]](t, requestJSON(handler, "GET", path, nil), 200).Items
	if len(rows) != 1 || rows[0].IndustryStatus != "" {
		t.Fatalf("材料变更后应隐藏旧版行业状态：%+v", rows)
	}
}
