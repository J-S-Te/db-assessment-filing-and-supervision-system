package filingaudit

import (
	"slices"
	"testing"
)

func TestMathEngineNormalization(t *testing.T) {
	cases := []struct {
		name string
		key  EntityKey
		raw  string
		want string
	}{
		{name: "对象编号取年份后四位", key: EntityObjectNumber, raw: " 260001 ", want: "0001"},
		{name: "对象编号已是顺序号", key: EntityObjectNumber, raw: "0001", want: "0001"},
		{name: "中文等级", key: EntityProtectionLevel, raw: "第三级", want: "LEVEL_3"},
		{name: "简写等级", key: EntityProtectionLevel, raw: "三级", want: "LEVEL_3"},
		{name: "英文等级", key: EntityProtectionLevel, raw: "level_4", want: "LEVEL_4"},
		{name: "表头不是等级", key: EntityProtectionLevel, raw: "业务信息", want: ""},
		{name: "系统名不是等级", key: EntityProtectionLevel, raw: "零售终端推广运营管理系统", want: ""},
		{name: "多选仅取勾选", key: EntityProtectionLevel, raw: "√第二级 □第三级 □第四级 □第五级", want: "LEVEL_2"},
		{name: "多级无勾选不猜测", key: EntityProtectionLevel, raw: "第二级/第三级", want: ""},
		{name: "全角空格", key: EntitySystemName, raw: "合成　甲系统", want: "合成甲系统"},
		{name: "信用代码大写", key: EntityCreditCode, raw: "9133 0000abc", want: "91330000ABC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeEntityValue(tc.key, tc.raw); got != tc.want {
				t.Fatalf("NormalizeEntityValue(%s,%q)=%q, want %q", tc.key, tc.raw, got, tc.want)
			}
		})
	}
}

func TestMathEngineAlignment(t *testing.T) {
	matrix := AlignmentMatrix{
		"O-A": {
			EntitySystemName: {
				{DocID: "form", ObjectID: "O-A", RawText: "合成甲系统", PhysicalLocation: "表二 第1段"},
				{DocID: "report", ObjectID: "O-A", RawText: "合成甲系统", PhysicalLocation: "报告 第3段"},
			},
			EntityObjectNumber: {
				{DocID: "form", ObjectID: "O-A", RawText: "260001", PhysicalLocation: "表二 02"},
				{DocID: "report", ObjectID: "O-A", RawText: "0001", PhysicalLocation: "报告 第4段"},
			},
			EntityProtectionLevel: {
				{DocID: "form", ObjectID: "O-A", RawText: "第三级", PhysicalLocation: "表三 03"},
				{DocID: "report", ObjectID: "O-A", RawText: "三级", PhysicalLocation: "报告 R14"},
			},
			EntityUnitName: {
				{DocID: "form", ObjectID: "O-A", RawText: "合成甲单位", PhysicalLocation: "表一 01"},
				{DocID: "report", ObjectID: "O-A", RawText: "合成乙单位", PhysicalLocation: "报告 R01"},
			},
			EntityResponsibleName: {
				{DocID: "form", ObjectID: "O-A", RawText: "", PhysicalLocation: "表一 06"},
				{DocID: "report", ObjectID: "O-A", RawText: "张三", PhysicalLocation: "报告 R05"},
			},
		},
		"O-B": {
			EntitySystemName: {
				{DocID: "form", ObjectID: "O-B", RawText: "合成乙系统", PhysicalLocation: "表二 第5段"},
				{DocID: "report", ObjectID: "O-B", RawText: "合成丙系统", PhysicalLocation: "报告 第8段"},
			},
			EntityUnitName: {
				{DocID: "form", ObjectID: "O-B", RawText: "合成甲单位", PhysicalLocation: "表一 01"},
				{DocID: "report", ObjectID: "O-B", RawText: "合成甲单位", PhysicalLocation: "报告 R01"},
			},
		},
	}
	issues := EvaluateAlignment(matrix)
	if len(issues) != 2 {
		t.Fatalf("应只产生对象内两条不一致，实际 %d：%+v", len(issues), issues)
	}
	if !slices.ContainsFunc(issues, issueHasCode("entity_alignment:system_name", "O-B", 2)) ||
		!slices.ContainsFunc(issues, issueHasCode("entity_alignment:unit_name", "O-A", 2)) {
		t.Fatalf("缺陷缺少对象或列隔离：%+v", issues)
	}
	for _, issue := range issues {
		if issue.Status != "confirmed" || issue.Kind != "defect" || len(issue.Evidence) != 2 {
			t.Fatalf("对齐缺陷应为带双方出处的本地结清缺陷：%+v", issue)
		}
		for _, ref := range issue.Evidence {
			if ref.Location == "" || ref.Quote == "" {
				t.Fatalf("对齐缺陷缺少物理定位或原文：%+v", ref)
			}
		}
	}
}

func issueHasCode(code, subject string, evidenceCount int) func(Issue) bool {
	return func(issue Issue) bool {
		return issue.CheckKey == code && issue.Subject == subject && len(issue.Evidence) == evidenceCount
	}
}

func TestMathEngineComplianceMask(t *testing.T) {
	cases := []struct {
		name  string
		state uint32
		want  []string
	}{
		{name: "三级缺表五", state: FlagLevel3Plus | FlagOrgTypeValid, want: []string{"level3_missing_form5"}},
		{name: "二级涉个人信息缺表六", state: FlagLevel2 | FlagHasPersonalInfo | FlagOrgTypeValid, want: []string{"personal_missing_form6"}},
		{name: "隶属关系漏选", state: FlagLevel2 | FlagOrgTypeMissing, want: []string{"org_type_missing"}},
		{name: "隶属关系多选", state: FlagLevel2 | FlagOrgTypeMultiple, want: []string{"org_type_multiple"}},
		{name: "等级互斥", state: FlagLevel2 | FlagLevel3Plus | FlagOrgTypeValid, want: []string{"level_flags_conflict", "level3_missing_form5"}},
		{name: "合规", state: FlagLevel3Plus | FlagHasForm5 | FlagHasPersonalInfo | FlagHasForm6 | FlagOrgTypeValid, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issues := EvaluateComplianceMask(tc.state)
			got := make([]string, 0, len(issues))
			for _, issue := range issues {
				got = append(got, issue.CheckKey)
				if issue.Status != "confirmed" || issue.Source != "local_rules" {
					t.Fatalf("位掩码缺陷应为本地结清：%+v", issue)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("状态 %b 缺陷=%v，期望 %v", tc.state, got, tc.want)
			}
		})
	}
}

func TestMathEngineGradingMatrix(t *testing.T) {
	for row := 1; row <= 4; row++ {
		for col := 1; col <= 4; col++ {
			want := max(row, col)
			if got := GB22240Matrix[row-1][col-1]; got != want {
				t.Fatalf("矩阵[%d,%d]=%d，期望最大值 %d", row, col, got, want)
			}
			if issues := EvaluateGradingMatrix(row, col, want); len(issues) != 0 {
				t.Fatalf("一致矩阵不应报缺陷：%+v", issues)
			}
		}
	}
	issues := EvaluateGradingMatrix(2, 3, 2)
	if len(issues) != 1 || issues[0].CheckKey != "matrix_mismatch:2:3:2" ||
		issues[0].Expected != "LEVEL_3" || issues[0].Actual != "LEVEL_2" || !slices.ContainsFunc(issues[0].Evidence, func(ref Evidence) bool {
		return ref.Location == "矩阵底纹[2,3]" && ref.Quote != ""
	}) {
		t.Fatalf("矩阵不一致缺陷不完整：%+v", issues)
	}
	if got := EvaluateGradingMatrix(0, 1, 2); len(got) != 1 || got[0].CheckKey != "matrix_coordinate:0:1" {
		t.Fatalf("越界坐标应明确报错：%+v", got)
	}
	if got := EvaluateGradingMatrix(1, 1, 5); len(got) != 1 || got[0].CheckKey != "matrix_declared:5" {
		t.Fatalf("越界声明等级应明确报错：%+v", got)
	}
}

func TestMathEngineTimeGraph(t *testing.T) {
	nodes := []TimeNode{
		{Event: "定级", Days: 100, DocID: "report", Location: "R01 定级日期"},
		{Event: "专家评审", Days: 105, DocID: "report", Location: "R05 评审日期"},
		{Event: "填表", Days: 105, DocID: "form", Location: "表一 填表日期"},
	}
	constraints := []TimeConstraint{
		{FromEvent: "定级", ToEvent: "填表", MinDays: 0, MaxDays: 0, RuleDesc: "填表日期应当等于定级日期"},
		{FromEvent: "专家评审", ToEvent: "填表", MinDays: 0, MaxDays: 30, RuleDesc: "填表日期不得早于专家评审日期"},
	}
	issues := EvaluateTimeGraph(nodes, constraints)
	if len(issues) != 1 || issues[0].CheckKey != "time_violation:定级:填表" || len(issues[0].Evidence) != 2 {
		t.Fatalf("时间倒挂应形成带双方出处的缺陷：%+v", issues)
	}
	if issues[0].Evidence[0].Location == "" || issues[0].Evidence[1].Location == "" {
		t.Fatalf("时间缺陷缺少物理定位：%+v", issues[0].Evidence)
	}
	early := []TimeNode{
		{Event: "专家评审", Days: 110, DocID: "report", Location: "R05"},
		{Event: "填表", Days: 105, DocID: "form", Location: "表一"},
	}
	if got := EvaluateTimeGraph(early, constraints[1:]); len(got) != 1 || got[0].CheckKey != "time_violation:专家评审:填表" {
		t.Fatalf("早于专家评审的填表日期应报错：%+v", got)
	}
	missing := EvaluateTimeGraph(nodes[:2], constraints[:1])
	if len(missing) != 1 || missing[0].CheckKey != "missing_event:定级:填表" {
		t.Fatalf("缺失节点应明确报错：%+v", missing)
	}
	duplicate := EvaluateTimeGraph(append(nodes, TimeNode{Event: "填表", Days: 106, DocID: "other", Location: "其他表"}), nil)
	if len(duplicate) != 1 || duplicate[0].CheckKey != "duplicate_event:填表" {
		t.Fatalf("重复事件应报错：%+v", duplicate)
	}
	bad := EvaluateTimeGraph(nodes, []TimeConstraint{{FromEvent: "定级", ToEvent: "填表", MinDays: 2, MaxDays: 1}})
	if len(bad) != 1 || bad[0].CheckKey != "invalid_constraint:定级:填表" {
		t.Fatalf("非法区间应报错：%+v", bad)
	}
}
