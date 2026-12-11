package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTrackCReportSupportApplicability 用途 验证 Bundle C 只给实际基础支撑对象派发等级核验。
// 参数 t 为合成定级报告回归测试上下文。
// 返回值 无。
func TestTrackCReportSupportApplicability(t *testing.T) {
	const key = "report_support_system_levels"
	for _, tc := range []struct {
		name, object, text string
		requiresCheck      bool
	}{
		{"普通平台", "公共业务办理平台", "本平台面向社会公众提供申报、查询和反馈服务。", false},
		{"普通管理系统", "资产管理系统", "本系统部署于云计算平台，为下属机构提供资产查询服务。", false},
		{"明确未承载", "内部业务管理平台", "本系统不为其他定级对象提供基础支撑，主要办理内部登记。", false},
		{"其他定级系统", "共享服务平台", "本平台承载其他独立定级系统，向各定级对象提供统一基础支撑。", true},
		{"云平台本身", "资源云计算平台", "本平台提供算力及网络资源。", true},
		{"大数据平台", "数据治理设施", "本系统属于大数据平台，提供数据集成和处理服务。", true},
		{"基础网络", "基础网络设施", "本定级对象为基础网络设施，支持区域网络接入。", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := filingInventoryReportFixture(t, []string{
				"R02 定级对象构成", "定级对象名称：" + tc.object, "R10 系统服务描述", tc.text,
				"R14 定级结论及等级确定", "定级对象名称：" + tc.object,
			}, nil)
			object := semanticSingleObject(doc)
			if object.unresolved {
				t.Fatal("合成报告未识别定级对象")
			}
			audit := newDeepSeek(defaultDeepSeekConfig(), "loopback").WithDefaultSemanticBundles()
			jobs := audit.planSemanticJobs(object, audit.semanticSources(doc, object.id), Unit{})
			for _, job := range jobs {
				if job.bundle != bundleC {
					continue
				}
				dispatched := slices.ContainsFunc(job.checks, func(spec checkpointRegistration) bool {
					return spec.CheckpointID == key
				})
				settled := slices.ContainsFunc(job.localChecks, func(check AuditSubcheck) bool {
					return check.Key == key && check.Status == "not_applicable" &&
						len(check.Evidence) == 1 && check.Evidence[0].AttachmentID == doc.AttachmentID
				})
				if dispatched != tc.requiresCheck || settled == tc.requiresCheck {
					t.Fatalf("派发=%t，有不适用证据=%t，预期派发=%t", dispatched, settled, tc.requiresCheck)
				}
				if tc.requiresCheck {
					prompt := compactReportInstructions(job.checks)
					if !strings.Contains(prompt, "云计算平台") || !strings.Contains(prompt, "独立定级系统") {
						t.Errorf("Bundle C 缺少适用条件：%s", prompt)
					}
				}
				return
			}
			t.Fatal("未计划 Bundle C")
		})
	}
}

// TestTrackCSingleUnnumberedDataTable 用途 验证单张完整表六可将空白题签视为 1/1。
// 参数 t 为按真实 Word 结构生成表六的回归测试上下文。
// 返回值 无。
func TestTrackCSingleUnnumberedDataTable(t *testing.T) {
	for _, tc := range []struct {
		name, caption, count, source string
		want                         string
	}{
		{"全空且完整", "表六（ / ）数据摸底调查表", "30 GB", "☑自行产生 □购买", "checked"},
		{"仅分子空白", "表六（ /1）数据摸底调查表", "30 GB", "☑自行产生 □购买", "insufficient_evidence"},
		{"实际内容缺项", "表六（ / ）数据摸底调查表", "____ GB", "☑自行产生 □购买", "insufficient_evidence"},
		{"未勾选数据来源", "表六（ / ）数据摸底调查表", "30 GB", "□自行产生 □购买", "insufficient_evidence"},
		{"编号明确写错", "表六（2/1）数据摸底调查表", "30 GB", "☑自行产生 □购买", "issue_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := branchWordFixture(t, tc.caption, [][]string{
				{"01数据名称", "办件记录"}, {"02拟定数据级别", "☑一般 □重要及以上"},
				{"03数据类别", "☑业务数据"}, {"04数据安全责任部门", "政务服务部门"},
				{"05数据安全负责人", "测试人员"}, {"06个人信息涉及情况", "☑不涉及"},
				{"07数据总量", tc.count}, {"08月增长量", "1 GB"},
				{"09数据来源", tc.source}, {"10本单位内部数据流转", "数据来源单位：无", "数据流出单位：无"},
				{"11与其他数据处理者的交互情况", "☑4无交互"}, {"12数据存储位置", "☑本地机房"},
			})
			plan := planFilingDetailSubchecks([]Document{doc})
			index := slices.IndexFunc(plan, func(check AuditSubcheck) bool { return check.Key == filingDataCaptionField })
			if index < 0 || plan[index].Status != tc.want || len(plan[index].Evidence) != 1 {
				if index < 0 {
					t.Fatal("缺少表六标题编号回执")
				}
				t.Fatalf("表六标题状态=%s，期望=%s，依据=%v", plan[index].Status, tc.want, plan[index].Evidence)
			}
		})
	}
}
