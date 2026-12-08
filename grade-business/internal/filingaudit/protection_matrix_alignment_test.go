package filingaudit

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestProtectionMatrixAlignmentChecksSelections 用途 以同对象双方真实值验证分项三元组及证据坐标。
// 参数 t 为使用合成备案表和定级报告的测试上下文。
// 返回值 无。
func TestProtectionMatrixAlignmentChecksSelections(t *testing.T) {
	const legalSevere = "☑对公民、法人和其他组织的合法权益造成严重损害"
	const publicGeneral = "☑对社会秩序和公共利益造成一般损害"
	for _, tc := range []struct {
		name, business, businessGrade, serviceGrade, state01, state02 string
	}{
		{"三项均一致", legalSevere, "☑第二级", "☑第二级", "checked", "checked"},
		{"相同等级但组合不同", publicGeneral, "☑第二级", "☑第二级", "issue_found", "checked"},
		{"保留另一个实际勾选", legalSevere + " " + publicGeneral, "☑第二级", "☑第二级", "issue_found", "checked"},
		{"系统服务等级实填冲突", legalSevere, "☑第二级", "☑第三级", "checked", "issue_found"},
		{"客体程度只有空框", "□对公民、法人和其他组织的合法权益造成严重损害", "☑第二级", "☑第二级", "insufficient_evidence", "checked"},
		{"等级只有空框", legalSevere, "□第二级", "☑第二级", "insufficient_evidence", "checked"},
		{"同时勾选两个等级", legalSevere, "☑第二级 ☑第三级", "☑第二级", "insufficient_evidence", "checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left, right := matrixAlignmentDocuments(tc.business, tc.businessGrade, tc.serviceGrade)
			docs := []Document{left, right}
			checks := PlanAuditSubchecks(docs, Unit{})
			for i, want := range []string{tc.state01, tc.state02} {
				key := []string{"compare_business_matrix_selection", "compare_service_matrix_selection"}[i]
				index := slices.IndexFunc(checks, func(check AuditSubcheck) bool { return check.Key == key })
				if index == -1 {
					t.Fatalf("分项 %d 缺少回执", i+1)
				}
				if checks[index].Status != want {
					t.Fatalf("分项 %d 应为 %s，实际结果 %s：%s", i+1, want, checks[index].Status, checks[index].Message)
				}
				got := checks[index]
				if want == "issue_found" {
					reportCell := WordEvidenceAnchor{Paragraph: 15 + i*3, Table: 4 + i, Row: 3 + i, Column: 3 - i}
					formCell := WordEvidenceAnchor{Paragraph: 3 + i*4, Table: 2, Row: 2 + i*2, Column: 2}
					if got.finding.Kind != "cross_defect" ||
						!slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
							return ref.AttachmentID == right.AttachmentID && ref.WordAnchor == reportCell
						}) || !slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
						return ref.AttachmentID == left.AttachmentID && ref.WordAnchor == formCell
					}) {
						t.Fatalf("冲突必须包含双边实际单元格坐标，实际 %+v", got)
					}
				}
			}
			result := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "protection_level")
			if tc.state01 == "issue_found" || tc.state02 == "issue_found" {
				if result.Status != "fail" || !result.CrossMaterial {
					t.Fatalf("公开规则应确认跨材料冲突，实际 %+v", result)
				}
			} else if tc.state01 == "insufficient_evidence" && result.Status != "manual" {
				t.Fatalf("一侧无完整勾选不得算规则通过，实际状态 %s", result.Status)
			}
			coverage, issues := InitialPreparedAuditReview(docs, checks)
			assertProtectionMatrixPublication(t, coverage, issues, 0, tc.state01)
			assertProtectionMatrixPublication(t, coverage, issues, 1, tc.state02)
			var batch BatchResult
			publishPhase2GradeCoverage(&batch, checks)
			if !slices.ContainsFunc(batch.GradeSubchecks, func(check AuditSubcheck) bool {
				return check.Key == "compare_business_matrix_selection" && check.Status == tc.state01
			}) {
				t.Fatal("批次等级覆盖应保留矩阵与实际勾选的核对状态")
			}
		})
	}
}

// TestProtectionMatrixAlignmentNeedsGrayAndSameObject 用途 证实非灰着色和对象不配对均不能形成通过或确认冲突。
// 参数 t 为使用合成材料的测试上下文。
// 返回值 无。
func TestProtectionMatrixAlignmentNeedsGrayAndSameObject(t *testing.T) {
	for _, tc := range []struct {
		name, object, fill string
		anchored           bool
	}{
		{"无底纹", "合成档案系统", "", true},
		{"其他颜色", "合成档案系统", "00FF00", true},
		{"不同对象", "另一定级对象", "A6A6A6", true},
		{"只能定位段落", "合成档案系统", "A6A6A6", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left, right := matrixAlignmentDocuments("☑对社会秩序和公共利益造成一般损害", "☑第二级", "☑第二级")
			right.Lines[0].Text = "系统名称：" + tc.object
			right.Lines[14].Matrix.DirectFill = tc.fill
			if !tc.anchored {
				right.Lines[14].Structure = nil
			}
			docs := []Document{left, right}
			checks := PlanAuditSubchecks(docs, Unit{})
			index := slices.IndexFunc(checks, func(check AuditSubcheck) bool {
				return check.Key == "compare_business_matrix_selection"
			})
			if index == -1 || checks[index].Status != "insufficient_evidence" {
				t.Fatalf("证据或对象范围不明确应保留待核，实际 %+v", checks)
			}
			result := filingRuleResult(t, Evaluate(docs, Unit{}, time.Time{}), "protection_level")
			if result.CrossMaterial || result.Status == "pass" || strings.Contains(result.Message, "表三 01的实际勾选一致") {
				t.Fatalf("证据或对象范围不明确不得作确定跨材料判定，实际 %+v", result)
			}
		})
	}
}

// assertProtectionMatrixPublication 用途 核对已准备材料的首版范围和问题保留三元组结论。
// 参数 t 为测试上下文，coverage、issues 为发布结果，index、want 为分项和期望状态。
// 返回值 无。
func assertProtectionMatrixPublication(t *testing.T, coverage *Coverage, issues []Issue, index int, want string) {
	t.Helper()
	key := []string{"compare_business_matrix_selection", "compare_service_matrix_selection"}[index]
	published := slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return check.Key == key && check.Status == want
	})
	if !published {
		t.Fatalf("已准备材料的首版应保留 %s 的 %s 回执", key, want)
	}
	if reported := slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.Field == key && issue.Status == "confirmed" && issue.Kind == "cross_defect"
	}); reported != (want == "issue_found") {
		for _, issue := range issues {
			if issue.RuleID == "protection_level" {
				t.Logf("首版问题 %s %s %s %s %s", issue.Field, issue.CheckKey, issue.Kind, issue.Status, issue.Message)
			}
		}
		t.Fatalf("已准备材料的首版跨材料问题 %s 错误", key)
	}
	if want == "insufficient_evidence" && !slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.SubcheckKey == key && gap.Kind == GapKindFieldUnverified
	}) {
		t.Fatalf("已准备材料的首版应记录 %s 的证据缺口", key)
	}
}

// matrixAlignmentDocuments 用途 构造两个可明确配对且具备真实坐标形态的合成文书。
// 参数 business 为表三 01 客体程度勾选，businessGrade、serviceGrade 分别为 01、02等级勾选。
// 返回值 备案表和定级报告的合成解析结果。
func matrixAlignmentDocuments(business, businessGrade, serviceGrade string) (Document, Document) {
	left := auditFixture(form, "synthetic-form.docx",
		"系统名称：合成档案系统",
		"01 确定业务信息安全保护等级", business, businessGrade, "",
		"02 确定系统服务安全保护等级", "☑对社会秩序和公共利益造成一般损害", serviceGrade, "",
		"03 定级对象安全保护等级", "☑第二级", "定级对象编号：25001")
	for i := range left.Lines {
		line := &left.Lines[i]
		line.Location = fmt.Sprintf("第%d段", i+1)
		switch i {
		case 1, 5, 9:
			line.Structure = &wordLocation{Table: 2, Row: i/2 + 2, Column: 1}
			line.FormRow = &filingFormRow{Table: 3, Page: 1}
		case 2, 3, 6, 7, 10:
			root := &left.Lines[i-1]
			if root.FormRow == nil {
				root = &left.Lines[i-2]
			}
			if len(root.FormRow.Cells) == 0 {
				start := i - 1
				root.FormRow.Cells = append(root.FormRow.Cells,
					filingFormCell{Text: root.Text, Line: start, End: i, Location: root.Location})
			}
			column := len(root.FormRow.Cells) + 1
			line.Structure = &wordLocation{Table: 2, Row: root.Structure.Row, Column: column}
			root.FormRow.Cells = append(root.FormRow.Cells,
				filingFormCell{Text: line.Text, Line: i, End: i + 1, Location: line.Location})
		}
	}
	right := auditFixture(report, "synthetic-report.docx",
		"系统名称：合成档案系统",
		"业务信息受到破坏时所侵害的客体", "公民、法人和其他组织的合法权益",
		"业务信息受到破坏时的侵害程度", "对公民、法人和其他组织的合法权益造成严重损害",
		"业务信息安全保护等级为第二级",
		"系统服务受到破坏时所侵害的客体", "社会秩序、公共利益",
		"系统服务受到破坏时的侵害程度", "对社会秩序和公共利益造成一般损害",
		"系统服务安全保护等级为第二级", "定级对象安全保护等级为第二级",
		"公民、法人和其他组织的合法权益", "严重损害", "第二级",
		"社会秩序、公共利益", "一般损害", "第二级", "定级对象编号：25001")
	for i := range right.Lines {
		right.Lines[i].Location = fmt.Sprintf("第%d段", i+1)
	}
	for i, meta := range [][5]int{{1, 0, 1, 3, 1}, {1, 2, 0, 2, 3}, {1, 2, 1, 3, 3},
		{2, 0, 2, 4, 1}, {2, 1, 0, 2, 2}, {2, 1, 2, 4, 2}} {
		line := &right.Lines[12+i]
		table, x, y, row, column := meta[0], meta[1], meta[2], meta[3], meta[4]
		line.Matrix = &matrixCell{Table: table, X: x, Y: y, ActualText: line.Text,
			DirectFill: "A6A6A6", physicalTable: 3 + table}
		line.Structure = &wordLocation{Table: 3 + table, Row: row, Column: column}
	}
	return left, right
}

// TestPreparedProtectionMatrixRetainsPhysicalSelection 用途 验证持久化预提取重载后仍可核对原件格位。
// 参数 t 为带表三实勾与报告灰格的材料回归上下文。
// 返回值 无。
func TestPreparedProtectionMatrixRetainsPhysicalSelection(t *testing.T) {
	left, right := matrixAlignmentDocuments("☑对公民、法人和其他组织的合法权益造成严重损害", "☑第二级", "☑第二级")
	payload, err := json.Marshal([]Document{left, right})
	if err != nil {
		t.Fatal(err)
	}
	var prepared []Document
	if err := json.Unmarshal(payload, &prepared); err != nil {
		t.Fatal(err)
	}
	checks := PlanAuditSubchecks(prepared, Unit{})
	for _, field := range protectionMatrixPairFields {
		if !slices.ContainsFunc(checks, func(check AuditSubcheck) bool {
			return check.Key == field.key && check.Status == "checked" &&
				slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
					return ref.AttachmentID == right.AttachmentID && ref.WordAnchor.Table > 0
				})
		}) {
			t.Errorf("预提取重载后应保留 %s 的原件格位及已核结论", field.key)
		}
	}
}
