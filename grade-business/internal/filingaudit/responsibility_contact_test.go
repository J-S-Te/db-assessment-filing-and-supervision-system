package filingaudit

import (
	"strings"
	"testing"
)

// TestResponsibilityContactComparison 用途 核对原件实填姓名、来源边界和证件号码脱敏。
// 参数 t 为备案表与定级报告的合成原件和核验上下文。
// 返回值 无。
func TestResponsibilityContactComparison(t *testing.T) {
	const idNumber = "110101199001011234"
	for _, test := range []struct {
		name, formName, reportLine, reportSystem, want string
	}{
		{"姓名一致且跨单元格", "张 样", "负责人张样（身份证号码：" + idNumber + "）为直接负责的主管人员。", "同一系统", "pass"},
		{"定级报告先写部门后写负责人", "张样", "由合成部门负责人张样为直接负责的主管人员。", "同一系统", "pass"},
		{"定级报告用叙述句填写", "张样", "直接负责的主管人员为张样。", "同一系统", "pass"},
		{"姓名不同", "李样", "直接负责的主管人员：张样", "同一系统", "fail"},
		{"数据安全栏不可替代", "", "直接负责的主管人员：张样", "同一系统", "manual"},
		{"其他人员不可替代", "张样", "网络安全管理员张样。", "同一系统", "manual"},
		{"只有职务没有姓名", "张样", "直接负责的主管人员：技术总监", "同一系统", "manual"},
		{"否定语句不是任命", "张样", "负责人李样不是直接负责的主管人员。", "同一系统", "manual"},
		{"说明中的姓名不可替代", "张样", "填写示例：由张样为直接负责的主管人员。", "同一系统", "manual"},
		{"模板占位不可替代", "张样", "直接负责的主管人员：XXX", "同一系统", "manual"},
		{"不同对象不可比较", "李样", "直接负责的主管人员：张样", "其他系统", "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc := auditFixture(form, "备案表.doc", "系统名称：同一系统",
				"单位负责人", "姓    名", "另人甲", "08 网络安全责任部门联系人", "姓   名", test.formName,
				"职务/职称", "合成职务", "09 数据安全管理部门", "10 数据安全管理部门联系人", "姓名", "张样")
			reportDoc := auditFixture(report, "定级报告.doc", "系统名称："+test.reportSystem, "（五）安全责任",
				test.reportLine, "二、安全保护等级确定", "无关说明")
			formDoc.Lines[6].Location, reportDoc.Lines[2].Location = "第 7 段", "第 3 段"
			var verdict evaluation
			evaluateResponsibilityContact(&verdict, []Document{formDoc, reportDoc})
			status := "pass"
			switch {
			case len(verdict.Failed) > 0:
				status = "fail"
			case len(verdict.Manual) > 0:
				status = "manual"
			}
			if status != test.want {
				t.Fatalf("预期 %s，实际 %s，原因 %+v", test.want, status, verdict)
			}
			if test.want == "manual" {
				return
			}
			if len(verdict.Evidence) != 2 || verdict.Evidence[0].Location != "第 7 段" ||
				verdict.Evidence[1].Location != "第 3 段" ||
				strings.Contains(verdict.Evidence[1].Quote, idNumber) {
				t.Fatalf("姓名证据未定位到双方原件或未脱敏：%+v", verdict.Evidence)
			}
		})
	}
}

// TestResponsibilityContactEvidence 用途 防止从其他报告章节误取同名的人员。
// 参数 t 为带章节位置的合成定级报告。
// 返回值 无。
func TestResponsibilityContactEvidence(t *testing.T) {
	reportDoc := auditFixture(report, "定级报告.docx",
		"（四）承载数据", "直接负责的主管人员：另一姓", "（五）安全责任",
		"直接负责的主管人员：林样", "二、安全保护等级确定", "直接负责的主管人员：后续姓")
	evidence := responsibilityContactEvidence(reportDoc)
	if len(evidence) != 1 || !strings.Contains(evidence[0].Quote, "林样") {
		t.Fatalf("仅安全责任章节应保留原件姓名：%+v", evidence)
	}
}

// TestFilingContactOnSamePDFLine 用途 识别来自 PDF 文字层的同行联系人和职务。
// 参数 t 为含相邻人员字段的合成备案表。
// 返回值 无。
func TestFilingContactOnSamePDFLine(t *testing.T) {
	doc := auditFixture(form, "备案表.pdf",
		"08 网络安全责任部门联系人 姓名：张样 职务／职称：测试职务",
		"10 数据安全管理部门联系人 姓名：其他人")
	contacts := responsibilityContacts(doc)
	if len(contacts) != 1 || contacts[0].text != "张样" ||
		!strings.Contains(contacts[0].source.Quote, "网络安全责任部门联系人") {
		t.Fatalf("同行联系人没有独立识别：%+v", contacts)
	}
}
