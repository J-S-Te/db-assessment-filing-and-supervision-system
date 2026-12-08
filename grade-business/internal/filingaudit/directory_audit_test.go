package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestDirectoryAuditUsesExactTableOneCredit 用途 校验匹配只接受本表唯一的实填信用代码。
// 参数 t 为包含排版空格、跨表字段和未命中记录的测试上下文。
// 返回值 无。
func TestDirectoryAuditUsesExactTableOneCredit(t *testing.T) {
	doc := directoryAuditForm(t, "91330802 ma1000001w", "备案名称", "330802", "1", "2", "26001")
	misplaced := auditFixture(form, "跨表.pdf", "表一 单位基本情况", "表二 定级对象情况",
		"02 统一社会信用代码：91330802MA1000002C")
	if got := FilingDirectoryCreditCodes([]Document{doc, misplaced}); !slices.Equal(got, []string{"91330802MA1000001W"}) {
		t.Fatalf("信用代码应按字面归一并限制于表一，实际 %v", got)
	}

	registry := map[string]DirectoryAuditRecord{"91330802MA1000001W": {Name: "登记名称", District: "衢江区"}}
	coverage := &Coverage{Subchecks: PlanDirectoryAuditChecks([]Document{doc}, registry)}
	AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
	checks := coverage.Subchecks
	for field, quote := range map[string]string{"filing_directory_name": "备案名称", "filing_directory_district": "330802"} {
		check := identityReceipt(t, checks, field, "issue_found")
		if len(check.Evidence) != 1 || check.Evidence[0].Quote != quote || check.Evidence[0].WordAnchor.Table < 1 {
			t.Fatalf("差异应引用真实实填格，实际 %+v", check.Evidence)
		}
	}
	checks = PlanDirectoryAuditChecks([]Document{doc}, map[string]DirectoryAuditRecord{
		"91330802MA1000002C": {Name: "其他单位", District: "衢江区"},
	})
	lookup := identityReceipt(t, checks, "filing_directory_credit", "insufficient_evidence")
	if strings.Contains(lookup.Message, "其他单位") {
		t.Fatalf("未命中不得披露其他单位，实际 %+v", lookup)
	}
}

// TestDirectoryAuditKeepsUnmappedDistrictAndAffiliationPending 用途 保留无法对应的区划和隶属关系的数据缺口。
// 参数 t 为包含仍合法的四位区划代码的测试上下文。
// 返回值 无。
func TestDirectoryAuditKeepsUnmappedDistrictAndAffiliationPending(t *testing.T) {
	const code = "91330802MA1000001W"
	doc := directoryAuditForm(t, code, "登记名称", "0576", "1", "2", "26001")
	checks := PlanDirectoryAuditChecks([]Document{doc}, map[string]DirectoryAuditRecord{
		code: {Name: "登记名称", District: "柯城区"},
	})
	identityReceipt(t, checks, "filing_directory_name", "checked")
	identityReceipt(t, checks, "filing_directory_district", "insufficient_evidence")
	identityReceipt(t, checks, "filing_directory_affiliation", "insufficient_evidence")
}

// TestDirectoryAuditComparesDeduplicatedApprovedObjects 用途 核对历史多对象、重复编号及未知历史的回执。
// 参数 t 为当前件与历史对象交集的测试上下文。
// 返回值 无。
func TestDirectoryAuditComparesDeduplicatedApprovedObjects(t *testing.T) {
	const code = "91330802MA1000001W"
	for _, candidate := range []struct {
		reported, status string
		history          []string
		complete         bool
	}{
		{"2", "checked", []string{"26001", "25001", "25001"}, true},
		{"1", "issue_found", []string{"26001", "25001", "25001"}, true},
		{"1", "insufficient_evidence", nil, false},
		{"2", "insufficient_evidence", []string{"25001"}, false},
	} {
		doc := directoryAuditForm(t, code, "登记名称", "330802", "1", candidate.reported, "26001")
		checks := PlanDirectoryAuditChecks([]Document{doc}, map[string]DirectoryAuditRecord{
			code: {Name: "登记名称", ApprovedObjects: candidate.history, HistoryComplete: candidate.complete},
		})
		coverage := &Coverage{Subchecks: checks}
		AttachWordEvidenceAnchors([]Document{doc}, nil, coverage, nil)
		check := identityReceipt(t, coverage.Subchecks, "filing_directory_approved_objects", candidate.status)
		if len(check.Evidence) < 2 || check.Evidence[0].Quote != "1" ||
			check.Evidence[1].Quote != candidate.reported || check.Evidence[1].WordAnchor.Table < 1 {
			t.Fatalf("累计数量应引用表一两项实填值，实际 %+v", check.Evidence)
		}
	}
}

// TestDirectoryHistoricalObjectsRequiresAllObjectRows 用途 防止把一份批准件默认为一个对象或忽略缺失对象。
// 参数 t 为多对象物理表和不完整备案表的测试上下文。
// 返回值 无。
func TestDirectoryHistoricalObjectsRequiresAllObjectRows(t *testing.T) {
	const code = "91330802MA1000001W"
	doc := directoryAuditForm(t, code, "登记名称", "330802", "2", "2", "25001", "25002")
	if got, complete := DirectoryHistoricalObjects([]Document{doc}, code); !complete ||
		!slices.Equal(got, []string{"25001", "25002"}) {
		t.Fatalf("批准件可包含多个定级对象，实际 %v，完整=%v", got, complete)
	}
	if got, complete := DirectoryHistoricalObjects([]Document{doc}, "91330802MA1000002C"); complete || len(got) != 0 {
		t.Fatalf("其他单位的对象不可入账，实际 %v，完整=%v", got, complete)
	}
	doc = directoryAuditForm(t, code, "登记名称", "330802", "2", "2", "25001")
	if _, complete := DirectoryHistoricalObjects([]Document{doc}, code); complete {
		t.Fatal("有未定位的定级对象时，历史不可视为完整")
	}
}

// directoryAuditForm 用途 用实际 Word 解析器建立单位及多对象数量的合成备案表。
// 参数 t 为测试上下文，code、name、district 为表一单位字段，current、total 为数量，ids 为表二编号。
// 返回值 具有真实段落、表格及单元格锚点的合成原件。
func directoryAuditForm(t *testing.T, code, name, district, current, total string, ids ...string) Document {
	t.Helper()
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	markup.WriteString(`<w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"01", "单位名称", name}, {"02", "统一社会信用代码", code}, {"05", "行政区划代码", district},
		{"11", "隶属关系", "□1中央 □2省 □3地 ☑4县 □9其他"},
		{"14", "本次备案的定级对象数量", current}, {"15", "定级对象总数（含本次备案）", total},
	})
	markup.WriteString(`</w:tbl>`)
	for _, id := range ids {
		markup.WriteString(`<w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`)
		writeObjectFieldRows(&markup, [][]string{{"01", "定级对象名称", "系统" + id}, {"02", "定级对象编号", id}})
		markup.WriteString(`</w:tbl>`)
	}
	markup.WriteString(`</w:body></w:document>`)
	return parseSyntheticFilingDocx(t, markup.String())
}

// TestApplyDirectoryAuditReceiptsSettlesOnlyHistory 用途 只用同一件已核历史回执更新旧累计待核说明。
// 参数 t 为两个独立检查项的测试上下文。
// 返回值 无。
func TestApplyDirectoryAuditReceiptsSettlesOnlyHistory(t *testing.T) {
	const code = "91330802MA1000001W"
	doc := directoryAuditForm(t, code, "登记名称", "330802", "1", "2", "26001")
	plan := PlanDirectoryAuditChecks([]Document{doc}, map[string]DirectoryAuditRecord{
		code: {ApprovedObjects: []string{"25001"}, HistoryComplete: true},
	})
	history := identityReceipt(t, plan, "filing_directory_approved_objects", "checked")
	const legacy = "累计总数待人工核实，请核对本单位已备案通过的历史对象及本次对象"
	const independent = "表一 15 第三级累计数量的实填值无法识别"
	results := []Result{{RuleID: "object_number", Status: "manual",
		Message: legacy + "；" + independent + "。", Evidence: history.Evidence}}
	ApplyDirectoryAuditReceipts(results, plan)
	if strings.Contains(results[0].Message, legacy) || !strings.Contains(results[0].Message, independent) ||
		!strings.Contains(results[0].Message, "与本平台记录一致") || results[0].Status != "manual" {
		t.Fatalf("应替换原历史待核而保留独立问题，实际 %+v", results[0])
	}
}

// TestDirectoryAuditComparesAuthoritativeAffiliationAndDepartment 用途 按实际勾选及表三名称核对已维护的档案字段。
// 参数 t 为单位隶属及上级行业主管部门的合成实填原件测试上下文。
// 返回值 无。
func TestDirectoryAuditComparesAuthoritativeAffiliationAndDepartment(t *testing.T) {
	const code = "91330802MA1000001W"
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>表一 单位基本情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"01", "单位名称", "合成名录单位"}, {"02", "统一社会信用代码", code},
		{"11", "隶属关系", "□1中央 □2省 □3地 ☑4县 □9其他"},
	})
	markup.WriteString(`</w:tbl><w:p><w:r><w:t>表三 定级对象定级情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{
		{"07", "是否有上级行业主管部门", "☑有 □无"}, {"08", "上级行业主管部门名称", "合成管理局"},
	})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	for _, candidate := range []struct {
		relation, department, status string
	}{
		{"县", "合成管理局", "checked"},
		{"省", "无", "issue_found"},
		{"省", "合成其他主管部门", "issue_found"},
		{"", "", "insufficient_evidence"},
	} {
		checks := PlanDirectoryAuditChecks([]Document{doc}, map[string]DirectoryAuditRecord{
			code: {Name: "合成名录单位", Affiliation: candidate.relation, SuperiorDepartment: candidate.department},
		})
		relation := identityReceipt(t, checks, "filing_directory_affiliation", candidate.status)
		dept := identityReceipt(t, checks, "filing_directory_superior_department", candidate.status)
		if !slices.ContainsFunc(relation.Evidence, func(ref Evidence) bool { return strings.Contains(ref.Quote, "☑4县") }) ||
			!slices.ContainsFunc(dept.Evidence, func(ref Evidence) bool { return ref.Quote == "合成管理局" }) {
			t.Fatalf("隶属与主管部门比对都须保留实填依据，实际 %+v %+v", relation, dept)
		}
	}
}
