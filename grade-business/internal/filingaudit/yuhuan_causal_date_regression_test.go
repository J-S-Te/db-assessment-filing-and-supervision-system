package filingaudit

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestCausalSlotOrderKeepsSiblingReceipts 用途 验证同轴客体与后果错槽及坏项隔离。
// 参数 t 为包含两条因果回执的测试上下文。
// 返回值 无，业务回执通过，重复证据的服务回执继续待核。
func TestCausalSlotOrderKeepsSiblingReceipts(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "测试报告.docx",
		Lines: wordLines([]string{
			"R07 业务信息受到破坏时所侵害客体的确定",
			"所侵害的客体是社会秩序、公共利益。",
			"调查信息丢失导致无法核对真实调查结果。",
			"R08 业务信息受到破坏时的侵害程度",
			"上述业务后果表现为一般损害。",
			"R11 系统服务受到破坏时所侵害客体的确定",
			"所侵害的客体是公民合法权益，服务中断导致无法提交调查结果。",
			"R12 系统服务受到破坏时的侵害程度",
			"上述服务后果表现为一般损害。",
			"R07 业务信息受到破坏时所侵害客体的确定",
			"其他分析提到一般损害。",
			"R08-03 后果与程度的因果论证",
			"本节继续分析业务信息受损。",
		})}
	job := semanticJob{compact: true, owner: "object-a", bundle: bundleD,
		checks: []checkpointRegistration{
			{RuleID: "protection_level", CheckpointID: "business_impact_reason",
				Mode: aiSemantic, Trigger: onReport, ReportCheck: "R08-03"},
			{RuleID: "protection_level", CheckpointID: "service_impact_reason",
				Mode: aiSemantic, Trigger: onReport, ReportCheck: "R12-02"},
		}}
	job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(doc, job.owner)
	citations := map[string]aiCitation{}
	for _, source := range job.sources {
		citations[source.Ref.Location] = aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
	}
	subject, degree, effect := citations["第 2 段"], citations["第 5 段"], citations["第 3 段"]
	service := citations["第 7 段"]
	business := causalEvidenceSlots{Subject: effect, Degree: degree, Consequence: subject}
	repeated := causalEvidenceSlots{Subject: service, Degree: citations["第 9 段"], Consequence: service}

	for _, tc := range []struct {
		name     string
		business causalEvidenceSlots
		service  any
		status   string
	}{
		{"两端错槽且同包单项重复", business, repeated, "pass"},
		{"两端错槽且同包单项格式无效", business, "无效格式", "pass"},
		{"程度取自客体章", causalEvidenceSlots{Subject: subject, Degree: citations["第 11 段"], Consequence: effect}, repeated, "manual"},
		{"末端属于其他轴", causalEvidenceSlots{Subject: subject, Degree: degree, Consequence: service}, repeated, "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"checks": map[string]any{
				"business_impact_reason": map[string]any{"status": "pass", "causal": tc.business},
				"service_impact_reason":  map[string]any{"status": "pass", "causal": tc.service},
			}})
			if err != nil {
				t.Fatal(err)
			}
			reply, ok := readSemanticReply(raw, true)
			if !ok {
				t.Fatal("单项无效不得影响可解码的回执")
			}
			receipts := semanticJobReceipts(job, reply)
			if receipts[0].result.Status != tc.status || receipts[1].result.Status != "manual" {
				t.Fatalf("回执状态或独立性错误：%+v", receipts)
			}
			if tc.status == "pass" {
				evidence := receipts[0].result.Evidence
				if len(evidence) != 3 || evidence[0].Location != "第 2 段" ||
					evidence[1].Location != "第 5 段" || evidence[2].Location != "第 3 段" {
					t.Fatalf("应按实际角色保留三处独立原文：%+v", evidence)
				}
			}
		})
	}
}

// TestParenthesizedObjectNameEnablesDateComparison 用途 验证外层括号与空白不会阻断双边日期核对。
// 参数 t 为同名同单位、投运日期精度不同的独立材料测试上下文。
// 返回值 无，明确投运字段冲突应有双边证据，建设月不作投运判断。
func TestParenthesizedObjectNameEnablesDateComparison(t *testing.T) {
	const name = "台州市玉环市馆室一体化系统"
	filing := goldenForm("26001", name, "第二级", [4]string{"1", "0", "0", "0"})
	start := len(filing.Lines)
	filing.Lines = append(filing.Lines, Line{Location: "第 20 段", Text: "单位名称"},
		Line{Location: "第 21 段", Text: "测试档案馆"},
		Line{Location: "第 22 段", Text: "定级日期：2026-10-13"},
		Line{Location: "第 23 段", Text: "投入运行日期：2018-05-20"})
	filing.Lines[start].FormRow = fixtureFormRow(filing, 1, start, start+1)
	for _, tc := range []struct {
		name, reportName, reportDate, state string
		pair                                bool
	}{
		{"全角括号与空格", "（ 台州市玉环市馆室 一体化系统 ）", "实际投入运行日期：2025-11", "issue_found", true},
		{"半角括号与月精度", "( " + name + " )", "实际投运时间：2025年11月", "issue_found", true},
		{"建设月保留角色", "（" + name + "）", "建设时间：2025年11月", "insufficient_evidence", true},
		{"计划月保留角色", "（" + name + "）", "计划投入运行日期：2025-11", "insufficient_evidence", true},
		{"无效投运月份待核", "（" + name + "）", "投运时间：2025-13", "insufficient_evidence", true},
		{"同月不同精度需核", "（" + name + "）", "实际投运时间：2018-05", "insufficient_evidence", true},
		{"内部限定词有业务含义", name + "（测试环境）", "实际投运时间：2025-11", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			design := Document{Kind: report, AttachmentID: "report", FileName: "测试报告.docx",
				Lines: wordLines([]string{"定级对象名称：" + tc.reportName, "R01 责任主体",
					"定级责任单位：测试档案馆", tc.reportDate,
					"R14 定级结论", "定级日期：2026-10-13", "落款日期：2026-10-13"})}
			objects := semanticObjects([]Document{filing, design})
			if paired := len(objects) == 1 && len(objects[0].documents) == 2; paired != tc.pair {
				t.Fatalf("应按原件名称与单位核定材料归属：%+v", objects)
			}
			if !tc.pair {
				return
			}
			checks := semanticCoreMatrixWithDatePolicy(objects[0], true)
			commission := checks[slices.IndexFunc(checks, func(check AuditSubcheck) bool {
				return check.Key == "core_commission_date"
			})]
			if commission.Status != tc.state {
				t.Fatalf("投运时间核对错误：%+v", commission)
			}
			if !slices.ContainsFunc(checks, func(check AuditSubcheck) bool {
				return check.Key == "core_classification_date" && check.Status == "checked" &&
					len(check.Evidence) == 2 && check.Evidence[1].Quote == "定级日期：2026-10-13"
			}) {
				t.Fatalf("落款与定级角色应独立，实填定级日期优先核对：%+v", checks)
			}
			resolutions := localDateResolutions(filing, design)
			at := slices.IndexFunc(resolutions, func(item crossDateResolution) bool {
				return item.finding.Field == crossDateFieldPrefix+"commission_date"
			})
			if tc.state == "issue_found" {
				if at < 0 || resolutions[at].finding.Kind != "cross_defect" || len(commission.Evidence) != 2 ||
					commission.Evidence[0].Quote != "投入运行日期：2018-05-20" ||
					commission.Evidence[1].Quote != tc.reportDate || !strings.Contains(commission.Message, "2025-11") {
					t.Fatalf("同字段明确差异须由双边原文证明：%+v，%+v", commission, resolutions)
				}
			} else if at >= 0 {
				t.Fatalf("不具备可判定的投运差异：%+v", resolutions[at])
			}
		})
	}
}

// TestObjectNameNormalizationPreservesInternalQualifiers 用途 保留名称内部括号和业务标点。
// 参数 t 为定级对象名称归一测试上下文。
// 返回值 无，只有包裹整段名称的完整括号可作为排版剥离。
func TestObjectNameNormalizationPreservesInternalQualifiers(t *testing.T) {
	for name, want := range map[string]string{
		"　（ ( 档案 系统（外网） ) ）　": "档案系统(外网)",
		"档案系统(外网)":            "档案系统(外网)",
		"（档案）系统（外网）":          "(档案)系统(外网)",
		"档案-受理系统":             "档案-受理系统",
	} {
		if got := dateObjectName(name); got != want {
			t.Errorf("%q 应归一为 %q，实际 %q", name, want, got)
		}
	}
}

// TestYuhuanOriginalDateAndCausalReceipts 用途 对已提供的玉环旧版 Word 原件回放错槽与日期核验。
// 参数 t 为测试上下文，环境变量可指定本地备案表和报告路径。
// 返回值 无，检查同一对象配对、日期角色与错槽后的双边位置。
func TestYuhuanOriginalDateAndCausalReceipts(t *testing.T) {
	formPath, reportPath := os.Getenv("GRADE_YUHUAN_FORM_DOC"), os.Getenv("GRADE_YUHUAN_REPORT_DOC")
	if formPath == "" || reportPath == "" {
		t.Skip("未指定玉环备案表和定级报告原件")
	}
	filing, design := parseLocalCatiFiling(t, formPath, form), parseLocalCatiFiling(t, reportPath, report)
	t.Run("名称和日期", func(t *testing.T) {
		const name = "台州市玉环市馆室一体化系统"
		if got := dateComparisonObject(filing, design); got != name {
			t.Fatalf("双边定级对象应配对到 %s，实际 %q", name, got)
		}
		objects := semanticObjects([]Document{filing, design})
		if len(objects) != 1 || len(objects[0].documents) != 2 {
			t.Fatalf("生产语义对象应采用同一双边材料，实际 %d 个对象", len(objects))
		}
		if days, _ := valuesFor(semanticReportSignatureDates(design), dateValue); !slices.Equal(days, []string{"2026-10-13"}) {
			t.Fatalf("应定位报告独立落款及其实际日期，实际 %v", days)
		}
		if days, _ := valuesFor(coreCommissionDates(filing), dateValue); !slices.Equal(days, []string{"2018-05-20"}) {
			t.Fatalf("应按表二 08 提取实际投运日，实际 %v", days)
		}
		if len(coreCommissionDates(design)) != 0 || len(coreClassificationDates(design)) != 0 {
			t.Fatal("报告建设月份、落款日期不能被当成本报告实填投运日或定级日")
		}
		matrix := semanticCoreMatrixWithDatePolicy(objects[0], true)
		for _, want := range []struct{ key, status string }{
			{"core_object_name", "checked"},
			{"core_classification_date", "checked"},
			{"core_commission_date", "insufficient_evidence"},
		} {
			if !slices.ContainsFunc(matrix, func(check AuditSubcheck) bool {
				return check.Key == want.key && check.Status == want.status
			}) {
				t.Errorf("原件核验缺少 %s 的 %s 回执", want.key, want.status)
			}
		}
	})
	t.Run("原件错槽回放", func(t *testing.T) {
		spec := checkpointRegistration{RuleID: "protection_level", CheckpointID: "business_impact_reason",
			Mode: aiSemantic, Trigger: onReport, ReportCheck: "R08-03"}
		job := semanticJob{owner: "yuhuan", compact: true, checks: []checkpointRegistration{spec}}
		job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(design, job.owner)
		phrases := []string{"侵害的客体是公民", "造成严重损害", "档案信息泄露"}
		var citations [3]aiCitation
		for i, phrase := range phrases {
			for _, src := range job.sources {
				if !slices.Contains([]string{"R07", "R08"}, src.Prompt.Metadata.SectionCode) ||
					!strings.Contains(src.Prompt.Text, phrase) {
					continue
				}
				citations[i] = aiCitation{SourceID: src.Prompt.ID, Quote: src.Prompt.Text}
				break
			}
			if citations[i].SourceID == "" {
				t.Fatalf("找不到报告因果原句 %q", phrase)
			}
		}
		reply := semanticReply{Checks: map[string]semanticModelItem{spec.CheckpointID: {
			aiItem: aiItem{Status: "pass", Causal: &causalEvidenceSlots{
				Subject: citations[2], Degree: citations[1], Consequence: citations[0],
			}},
		}}}
		receipt := semanticJobReceipts(job, reply)[0].result
		if receipt.Status != "pass" || len(receipt.Evidence) != 3 {
			t.Fatalf("三处原件错槽应可恢复，状态 %s，原件数 %d", receipt.Status, len(receipt.Evidence))
		}
		for i, phrase := range phrases {
			if !strings.Contains(receipt.Evidence[i].Quote, phrase) {
				t.Errorf("应还原因果角色 %q，原件位置 %s", phrase, receipt.Evidence[i].Location)
			}
		}
	})
}

// TestTrailingReportDateRequiresNamedSigningUnit 用途 识别旧版 Word 盖章题签后的实填落款日期。
// 参数 t 为包含前置与后置盖章题签的合成定级报告测试上下文。
// 返回值 无。空题签与未核实用途的纯日期不能作为落款。
func TestTrailingReportDateRequiresNamedSigningUnit(t *testing.T) {
	for _, tc := range []struct {
		line  string
		known bool
	}{
		{"单位（盖章） （合成单位）", true},
		{"单位(签章)：(合成单位)", true},
		{"合成单位（盖章）", true},
		{"单位（盖章）", false},
		{"单位（盖章） ______", false},
		{"业务名称（盖章） 合成单位", false},
	} {
		doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx",
			Lines: wordLines([]string{"R14 定级结论", tc.line, "2026年10月13日"})}
		dates := semanticReportSignatureDates(doc)
		if (len(dates) == 1) != tc.known {
			t.Errorf("实填署名 %q 的落款识别应为 %t", tc.line, tc.known)
		}
		if tc.known && len(dates) == 1 && (dates[0].text != "2026-10-13" ||
			dates[0].source.Location != "第 3 段" || dates[0].source.Quote != "2026年10月13日") {
			t.Errorf("落款应引用真实独立日期段：%+v", dates[0])
		}
	}
}
