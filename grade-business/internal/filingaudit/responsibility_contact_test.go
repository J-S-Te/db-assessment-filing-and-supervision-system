package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// personnelColumnAbsent 表示合成备案表没有这一栏，用于旧模板场景。
const personnelColumnAbsent = "…无此栏"

// personnelCase 用途 描述一次主管人员姓名比对的合成输入。
type personnelCase struct {
	name, head, contact, data   string // 表一 06、08、10 的姓名
	reportLine, reportSystem    string
	department, extraDepartment string
	want, note                  string // 预期状态及结论中应出现的关键词
	matched, filled             int    // 通过时比对的栏位，判缺陷时已填写的栏数
}

// personnelDocs 用途 构造表一三栏和报告安全责任均可定位的合成主材料。
// 参数 tc 为姓名及报告写法，id 为各行的段号前缀。
// 返回值 备案表、定级报告，以及 06、08、10 姓名行的段号。
func personnelDocs(tc personnelCase, id string) (Document, Document, [3]string) {
	formDoc := auditFixture(form, "备案表.doc", "系统名称：同一系统")
	if tc.department != "" {
		formDoc.Lines = append(formDoc.Lines,
			Line{Location: id + "表一标题", Text: "表一 单位基本情况"},
			Line{Location: id + "部门栏目", Text: "09 数据安全管理部门"},
			Line{Location: id + "部门名称", Text: tc.department})
	}
	if tc.extraDepartment != "" {
		formDoc.Lines = append(formDoc.Lines,
			Line{Location: id + "重复部门栏目", Text: "09 数据安全管理部门：" + tc.extraDepartment})
	}
	reportDoc := auditFixture(report, "定级报告.doc", "系统名称："+tc.reportSystem, "（五）安全责任",
		tc.reportLine, "二、安全保护等级确定", "无关说明")
	reportDoc.Lines[2].Location = id + "报告第 3 段"
	var locations [3]string
	for i, column := range []struct{ value, label, name string }{
		{tc.head, "单位负责人", "姓    名"},
		{tc.contact, "08 网络安全责任部门联系人", "姓   名"},
		{tc.data, "10 数据安全管理部门联系人", "姓名"},
	} {
		if column.value == personnelColumnAbsent {
			continue
		}
		lines := []Line{{Location: id + "栏目标题" + []string{"甲", "乙", "丙"}[i], Text: column.label},
			{Location: id + "姓名标签" + []string{"甲", "乙", "丙"}[i], Text: column.name},
			{Location: id + "姓名" + []string{"甲", "乙", "丙"}[i], Text: column.value},
			{Location: id + "后续字段" + []string{"甲", "乙", "丙"}[i], Text: "职务/职称"}}
		formDoc.Lines = append(formDoc.Lines, lines...)
		locations[i] = lines[2].Location
	}
	return formDoc, reportDoc, locations
}

// TestResponsibilityContactComparison 用途 核对报告主管人员与表一三个候选栏目任一相同即通过，
// 并覆盖未填写、旧模板无此栏、读不出和对象不同的边界。
// 参数 t 为备案表与定级报告的合成原件和核验上下文。
// 返回值 无。
func TestResponsibilityContactComparison(t *testing.T) {
	const idNumber = "110101199001011234"
	const reportName = "直接负责的主管人员：张样"
	for _, test := range []personnelCase{
		{name: "08 姓名一致且跨单元格", head: "另人甲", contact: "张 样", data: "王样",
			reportLine: "负责人张样（身份证号码：" + idNumber + "）为直接负责的主管人员。", reportSystem: "同一系统", want: "pass", matched: 1, filled: 1},
		{name: "定级报告先写部门后写负责人", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "由合成部门负责人张样为直接负责的主管人员。", reportSystem: "同一系统", want: "pass", matched: 1, filled: 1},
		{name: "定级报告用叙述句填写", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "直接负责的主管人员为张样。", reportSystem: "同一系统", want: "pass", matched: 1, filled: 1},
		{name: "06 单位负责人可对应", head: "张样", contact: "李样", data: "王样",
			reportLine: reportName, reportSystem: "同一系统", want: "pass", matched: 0, filled: 1},
		{name: "10 数据安全管理部门联系人可对应", head: "另人甲", contact: "", data: "张样",
			reportLine: reportName, reportSystem: "同一系统", want: "pass", matched: 2, filled: 1},
		{name: "三栏已填姓名均不同", head: "另人甲", contact: "李样", data: "王样",
			reportLine: reportName, reportSystem: "同一系统", want: "fail", filled: 3},
		{name: "一栏未填写仍可判定", head: "另人甲", contact: "李样", data: "",
			reportLine: reportName, reportSystem: "同一系统", want: "fail", note: "未填写姓名", filled: 2},
		{name: "旧模板没有数据安全栏", head: "另人甲", contact: "李样", data: personnelColumnAbsent,
			reportLine: reportName, reportSystem: "同一系统", want: "fail", note: "未见", filled: 2},
		{name: "一栏姓名读不出时待核", head: "另人甲", contact: "李样", data: "技术总监",
			reportLine: reportName, reportSystem: "同一系统", want: "manual", note: "姓名无法读取", filled: 2},
		{name: "三栏均未填写", head: "", contact: "", data: "",
			reportLine: reportName, reportSystem: "同一系统", want: "manual", note: "均未填写或无法读取"},
		{name: "原件没有可核对姓名", head: personnelColumnAbsent, contact: personnelColumnAbsent, data: personnelColumnAbsent,
			reportLine: "安全责任由各部门共同承担。", reportSystem: "同一系统", want: "manual", note: "缺少"},
		{name: "其他人员不可替代", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "网络安全管理员张样。", reportSystem: "同一系统", want: "manual"},
		{name: "只有职务没有姓名", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "直接负责的主管人员：技术总监", reportSystem: "同一系统", want: "manual"},
		{name: "否定语句不是任命", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "负责人李样不是直接负责的主管人员。", reportSystem: "同一系统", want: "manual"},
		{name: "说明中的姓名不可替代", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "填写示例：由张样为直接负责的主管人员。", reportSystem: "同一系统", want: "manual", matched: 1, filled: 1},
		{name: "模板占位不可替代", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "直接负责的主管人员：XXX", reportSystem: "同一系统", want: "manual", matched: 1, filled: 1},
		{name: "不同对象不可比较", head: "另人甲", contact: "李样", data: "张样",
			reportLine: reportName, reportSystem: "其他系统", want: "manual", note: "同一定级对象", matched: 2, filled: 1},
		{name: "部门加姓名的任命句可对应 10 栏", head: "另人甲", contact: "李样", data: "张样",
			department: "统计数据中心",
			reportLine: "统计数据中心张样（身份证号码：" + idNumber + "）为直接负责的主管人员。", reportSystem: "同一系统",
			want: "pass", matched: 2, filled: 1},
		{name: "部门界定完整姓名", head: "另人甲", contact: "欧阳样", data: "阳样",
			department: "统计数据中心",
			reportLine: "统计数据中心欧阳样（身份证号码：" + idNumber + "）为直接负责的主管人员。", reportSystem: "同一系统",
			want: "pass", matched: 1, filled: 1},
		{name: "候选只与完整姓名后缀相同时待核", head: "另人甲", contact: "阳样", data: "王样",
			department: "统计数据中心",
			reportLine: "统计数据中心欧阳样为直接负责的主管人员。", reportSystem: "同一系统",
			want: "manual", note: "姓名无法确认"},
		{name: "部门边界无法确认时待核", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "未知部门张样为直接负责的主管人员。", reportSystem: "同一系统",
			want: "manual", note: "姓名无法确认"},
		{name: "同章另有不一致的任命不能被一致姓名掩盖", head: "另人甲", contact: "张样", data: "王样",
			department: "统计数据中心", reportSystem: "同一系统",
			reportLine: "统计数据中心张样为直接负责的主管人员。统计数据中心欧阳样为直接负责的主管人员。",
			want:       "manual"},
		{name: "同一部门栏目实填冲突时待核", head: "另人甲", contact: "张样", data: "王样",
			department: "统计数据中心", extraDepartment: "其他部门", reportSystem: "同一系统",
			reportLine: "统计数据中心张样为直接负责的主管人员。", want: "manual"},
		{name: "任命句姓名不在候选栏时待核", head: "另人甲", contact: "李样", data: "王样",
			reportLine: "统计数据中心赵样（身份证号码：" + idNumber + "）为直接负责的主管人员。", reportSystem: "同一系统",
			want: "manual", note: "姓名无法确认"},
		{name: "任命句被否定时不算任命", head: "另人甲", contact: "张样", data: "王样",
			reportLine: "统计数据中心张样不是直接负责的主管人员。", reportSystem: "同一系统", want: "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc, reportDoc, locations := personnelDocs(test, "甲")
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
			summary := strings.Join(verdict.Notes, "\n") + strings.Join(verdict.Manual, "\n") + strings.Join(verdict.Failed, "\n")
			if test.note != "" && !strings.Contains(summary, test.note) {
				t.Fatalf("结论应说明“%s”，实际：%s", test.note, summary)
			}
			if test.want == "manual" {
				return
			}
			// 通过时只保留比对通过的两处；判缺陷时引用全部已填栏目和报告姓名。
			want := test.filled + 1
			if test.want == "pass" {
				want = 2
			}
			if len(verdict.Evidence) != want || verdict.Evidence[len(verdict.Evidence)-1].Location != "甲报告第 3 段" ||
				strings.Contains(verdict.Evidence[len(verdict.Evidence)-1].Quote, idNumber) {
				t.Fatalf("姓名证据未定位到双方原件或未脱敏：%+v", verdict.Evidence)
			}
			if test.want == "pass" && verdict.Evidence[0].Location != locations[test.matched] {
				t.Fatalf("应引用比对通过的 %s 栏，实际：%+v", reportSupervisorCandidates[test.matched].role, verdict.Evidence)
			}
			for _, ref := range verdict.Evidence[:len(verdict.Evidence)-1] {
				if !slices.Contains(locations[:], ref.Location) {
					t.Fatalf("备案表证据不在姓名行：%+v", ref)
				}
			}
		})
	}
}

// TestResponsibilityPendingKeepsLocatableReceipt 用途 验证报告主管人员读不出或对象不一致时，
// 姓名回执不会消失，并保留备案表姓名和报告安全责任章节的原文位置。
// 参数 t 为表一姓名齐全而报告未写明主管人员的合成原件。
// 返回值 无。
func TestResponsibilityPendingKeepsLocatableReceipt(t *testing.T) {
	for _, test := range []struct {
		name, reportLine, reportSystem, note string
	}{
		{"报告未写明主管人员", "安全责任由各部门共同承担。", "同一系统", "姓名无法确认"},
		{"对象不一致", "直接负责的主管人员：赵样", "其他系统", "同一定级对象"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc, reportDoc, locations := personnelDocs(personnelCase{head: "另人甲", contact: "李样", data: "王样",
				reportLine: test.reportLine, reportSystem: test.reportSystem}, "乙")
			check, ok := plannedPersonnelContact(formDoc, reportDoc)
			if !ok || check.Status != "insufficient_evidence" || !strings.Contains(check.Message, test.note) {
				t.Fatalf("待核时仍应生成回执：%+v", check)
			}
			formSide := slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return ref.FileName == "备案表.doc" && ref.Location == locations[1]
			})
			reportSide := slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return ref.FileName == "定级报告.doc" && ref.Quote != ""
			})
			if !formSide || !reportSide {
				t.Fatalf("待核回执应同时保留双方可定位的原文：%+v", check.Evidence)
			}
		})
	}
}

// TestResponsibilityColumnAmbiguityStaysPending 用途 验证同一栏读到两个不同姓名且没有一致栏目时待核。
// 参数 t 为含两组第 08 栏的合成备案表测试上下文。
// 返回值 无。
func TestResponsibilityColumnAmbiguityStaysPending(t *testing.T) {
	formDoc := auditFixture(form, "备案表.doc", "系统名称：同一系统",
		"08 网络安全责任部门联系人", "姓名", "李样", "08 网络安全责任部门联系人", "姓名", "王样")
	reportDoc := auditFixture(report, "定级报告.doc", "系统名称：同一系统", "（五）安全责任", "直接负责的主管人员：张样")
	var verdict evaluation
	evaluateResponsibilityContact(&verdict, []Document{formDoc, reportDoc})
	if len(verdict.Failed) != 0 || len(verdict.Manual) != 1 || !strings.Contains(verdict.Manual[0], "姓名不唯一") {
		t.Fatalf("同栏两个不同姓名不能判缺陷或通过：%+v", verdict)
	}
	reportDoc.Lines[2].Text = "直接负责的主管人员：王样"
	verdict = evaluation{}
	evaluateResponsibilityContact(&verdict, []Document{formDoc, reportDoc})
	if len(verdict.Notes) != 1 || len(verdict.Evidence) != 2 || verdict.Evidence[0].Location != formDoc.Lines[5].Location {
		t.Fatalf("与同栏其中一个姓名一致即可通过：%+v", verdict)
	}
}

// TestPersonnelNamesFromWordRows 用途 用真实 Word 解析入口核对表一 06、08、10 的姓名读取和空白识别。
// 参数 t 为含实体表格行的合成备案表测试上下文。
// 返回值 无。
func TestPersonnelNamesFromWordRows(t *testing.T) {
	formDoc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成单位"},
		{"06", "单位负责人", "姓名", "合成甲", "职务/职称", "党委委员"},
		{"07", "网络安全责任部门", "信息中心"},
		{"08", "网络安全责任部门联系人", "姓名", "合成乙", "职务/职称", "工程师"},
		{"09", "数据安全管理部门", "信息中心"},
		{"10", "数据安全管理部门联系人", "姓名", "", "职务/职称", ""},
	}, "合成系统")
	readings := filingPersonnelReadings(formDoc)
	for i, want := range []string{"合成甲", "合成乙", ""} {
		if want == "" {
			if len(readings[i].values) != 0 || !readings[i].blank {
				t.Fatalf("空白姓名格应识别为未填写：%+v", readings[i])
			}
		} else if got := readings[i].names(); len(got) != 1 || got[0] != want {
			t.Fatalf("表一 %s 应读到 %s，实际 %+v", reportSupervisorCandidates[i].role, want, readings[i])
		}
	}
	for _, appointment := range []string{"直接负责的主管人员：合成乙", "信息中心合成乙为直接负责的主管人员"} {
		reportDoc := auditFixture(report, "定级报告.doc", "定级对象名称：合成系统", "（五）安全责任", appointment)
		var verdict evaluation
		evaluateResponsibilityContact(&verdict, []Document{formDoc, reportDoc})
		if len(verdict.Notes) != 1 || len(verdict.Manual) != 0 ||
			!strings.Contains(verdict.Notes[0], "08 网络安全责任部门联系人") {
			t.Fatalf("真实表格中 08 姓名与报告一致应通过：%+v", verdict)
		}
	}
}

// TestPersonnelNamesOnSinglePDFLine 用途 识别 PDF 文字层中整行排列的三个候选栏目。
// 参数 t 为同行含姓名、职务和电话的合成备案表。
// 返回值 无。
func TestPersonnelNamesOnSinglePDFLine(t *testing.T) {
	doc := auditFixture(form, "备案表.pdf",
		"06 单位负责人 姓名 合成甲 职务/职称 处长 办公电话 0571-88888888 电子邮件 a@example.test",
		"08 网络安全责任部门联系人 姓名：合成乙 职务／职称：测试职务",
		"10 数据安全管理部门联系人 姓 名 合成丙 职务/职称 工程师")
	readings := filingPersonnelReadings(doc)
	for i, want := range []string{"合成甲", "合成乙", "合成丙"} {
		if got := readings[i].names(); len(got) != 1 || got[0] != want {
			t.Fatalf("表一 %s 应读到 %s，实际 %+v", reportSupervisorCandidates[i].role, want, readings[i])
		}
	}
}

// TestPersonnelMismatchSettlesLocally 用途 验证姓名差异仍由后端原件结清，并引用全部已填候选栏目。
// 参数 t 为一表一报且报告主管人员与备案表各栏姓名均不同的测试上下文。
// 返回值 无。
func TestPersonnelMismatchSettlesLocally(t *testing.T) {
	files := personnelReviewFiles()
	files[1].doc.Lines[2].Text = "由孙样为直接负责的主管人员。"
	docs := []Document{files[0].doc, files[1].doc}
	plan := localFilingAuditPlan(docs, Unit{})
	index := slices.IndexFunc(plan, func(check AuditSubcheck) bool { return check.Key == personnelContactField })
	if index < 0 {
		t.Fatalf("姓名差异应可在模型审核前结清，实际计划：%+v", plan)
	}
	check := plan[index]
	sources := appendFilingSources(files, nil, map[Evidence]string{})
	if check.Status != "issue_found" || !localCrossMaterialCheck(check) || len(check.Evidence) != 3 ||
		len(localAuditSourceIDs(check.Evidence, sources)) != 3 {
		t.Fatalf("姓名差异回执应引用 06、08 和报告三处原文并可定位：%+v", check)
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
	formDoc := auditFixture(form, "备案表.doc", "单位负责人姓名：合成甲",
		"08 网络安全责任部门联系人 姓名 合成乙", "10 数据安全管理部门联系人 姓名 合成丙")
	evidence = responsibilityContactEvidence(formDoc)
	if len(evidence) != 3 || !strings.Contains(evidence[0].Quote, "合成甲") || !strings.Contains(evidence[2].Quote, "合成丙") {
		t.Fatalf("备案表三个候选栏目的姓名都应提供给终审：%+v", evidence)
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
