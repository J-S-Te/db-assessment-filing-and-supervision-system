package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestSemanticBundleAUnknownFindingKeepsSiblingFact 用途 验证 A 包的非标准发现和状态只降级当前检查。
// 参数 t 为回环模型、真实原件定位与覆盖结果的测试上下文。
// 返回值 无。异常发现覆盖建设事实、带出伪造引文或被登记为确认缺陷时失败。
func TestSemanticBundleAUnknownFindingKeepsSiblingFact(t *testing.T) {
	const duty = "report_duty_division"
	const construction = "report_construction_month"
	const dutyText = "运维科负责日常巡检，信息中心负责安全事件复核。"
	const constructionText = "建设时间：2025年11月17日"
	const note = "请核实两部门之间的交接流程"
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R01 责任主体", constructionText,
		"R05 安全责任", "R05-02 责任人和分工", dutyText,
	})}
	for _, test := range []struct {
		name, status, kind string
		compact            bool
	}{
		{"紧凑协议显式通过夹带未知类型", "pass", "note", true},
		{"紧凑协议未知状态", "unverifiable", "defect", true},
		{"旧协议待核与未知类型", "manual", "note", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
			if test.compact {
				model = model.WithDefaultSemanticBundles()
			}
			job := semanticJob{compact: test.compact, bundle: bundleA, owner: "object-a", docs: []Document{doc},
				checks: []checkpointRegistration{
					{"responsible_entity", duty, aiSemantic, bundleA, onReport, "R05-02"},
					{"responsible_entity", construction, aiExtract, bundleA, onReport, "R01-01"},
				}}
			job.sources = model.semanticSources(doc, job.owner)
			truth := true
			original, built := job.sources[4], job.sources[1]
			raw, err := json.Marshal(map[string]any{
				"facts": map[string]any{
					construction: []any{false, semanticFact{"2025年11月17日", &truth, constructionText, built.Prompt.ID}},
				},
				"checks": map[string]any{duty: map[string]any{
					"ruleId": "responsible_entity", "checkKey": duty, "status": test.status,
					"findings": []any{map[string]any{"kind": []string{"损坏的前一项"}}, map[string]any{
						"kind": test.kind, "findingType": "partial", "description": note,
						"evidence": []any{false,
							semanticQuote{BlockID: original.Prompt.ID, ExactQuote: "报告中不存在的原文"},
							semanticQuote{BlockID: original.Prompt.ID, ExactQuote: dutyText},
						},
					}},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			serveSemanticCheckpointReply(t, model, raw)
			ctx := expectSemanticValidation(t, "valid", "evidence_needs_review")
			outcome := model.requestSemanticJob(ctx, job, Unit{}, nil)
			if outcome.err != nil || len(outcome.receipts) != 2 {
				t.Fatalf("合法回包应形成两个独立回执：%+v", outcome)
			}
			item, sibling := outcome.receipts[0], outcome.receipts[1]
			if item.absent || item.result.Status != "manual" || !slices.Equal(item.result.CheckKeys, []string{duty}) ||
				!strings.Contains(item.result.Message, note) || len(item.result.Evidence) != 1 ||
				item.result.Evidence[0].Quote != dutyText || len(item.result.findings) != 0 {
				t.Fatalf("仅应为当前检查保留带真实原文的人工核对提示：%+v", item)
			}
			if sibling.result.Status != "pass" || len(sibling.result.Evidence) != 1 ||
				sibling.result.Evidence[0].Quote != constructionText {
				t.Fatalf("独立建设时间事实丢失：%+v", sibling)
			}
		})
	}
}

// TestSemanticBundleBManualExtractionCheck 用途 验证 B 包把拓扑数量的非标准发现保留为当前项待核。
// 参数 t 为回环模型、本地报告出处和同包显式通过回执的测试上下文。
// 返回值 无。拓扑数量待核缺少原文、错认数量缺陷或影响其他已核项时失败。
func TestSemanticBundleBManualExtractionCheck(t *testing.T) {
	const physical = "report_physical_environment"
	const environment = "计算设备部署在信息中心机房。"
	const topologyText = "网络拓扑图标出了核心交换机和业务服务器。"
	const note = "请逐台核对原图的服务器数量"
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R02 定级对象描述", "R02-02 物理环境", environment, "R02-07 网络拓扑图", topologyText,
	})}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	job := semanticJob{compact: true, bundle: bundleB, owner: "object-b", docs: []Document{doc},
		checks: []checkpointRegistration{
			{"assets", topologyAssetCountField, aiExtract, bundleB, onReport, "R02-07"},
			{"assets", physical, aiSemantic, bundleB, onReport, "R02-02"},
		}}
	job.sources = model.semanticSources(doc, job.owner)
	src := job.sources[4]
	raw, err := json.Marshal(map[string]any{
		"passed_codes": []string{physical},
		"checks": map[string]any{topologyAssetCountField: map[string]any{
			"status": "manual", "findings": []any{map[string]any{
				"kind": "manual", "findingType": "unverifiable", "description": note,
				"evidence": []aiCitation{{SourceID: src.Prompt.ID, Quote: topologyText}},
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	serveSemanticCheckpointReply(t, model, raw)
	outcome := model.requestSemanticJob(expectSemanticValidation(t, "valid"), job, Unit{}, nil)
	if outcome.err != nil || len(outcome.receipts) != 2 || outcome.receipts[1].result.Status != "pass" {
		t.Fatalf("单一待核项不能影响同包可验证回执：%+v", outcome)
	}
	item := outcome.receipts[0]
	if item.absent || item.result.Status != "manual" || !strings.Contains(item.result.Message, note) ||
		len(item.result.Evidence) != 1 || item.result.Evidence[0].Quote != topologyText || len(item.result.findings) != 0 {
		t.Fatalf("数量无可确认的事实时仅登记待核：%+v", item)
	}
	var coverage Coverage
	_, err = reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{outcome}, &coverage, true)
	if err != nil || len(coverage.Gaps) != 1 || coverage.Gaps[0].SubcheckKey != topologyAssetCountField ||
		coverage.Gaps[0].Kind != GapKindFieldUnverified || coverage.Gaps[0].Location != src.Ref.Location {
		t.Fatalf("待核项应带当前检查点与目标原件坐标：%+v，%v", coverage.Gaps, err)
	}
}

// TestSemanticBundleDescriptionPreservesEmbeddedQuotes 用途 验证对供应商待核说明中裸引号的定向恢复。
// 参数 t 为含带引号说明和兄弟通过码的回包测试上下文。
// 返回值 无。待核说明的裸引号导致整个可恢复回包无效时失败。
func TestSemanticBundleDescriptionPreservesEmbeddedQuotes(t *testing.T) {
	raw := []byte(`{"passed_codes":["report_duty_unit"],"checks":{"report_duty_division":{"status":"manual","findings":[{"kind":"note","findingType":"partial","description":"请核对"安全负责人"与运维人员的分工。"}]}}}`)
	reply, valid := readSemanticBundleReply(raw, semanticJob{compact: true, bundle: bundleA})
	if !valid || !slices.Equal(reply.PassedCodes, []string{"report_duty_unit"}) ||
		len(reply.Checks["report_duty_division"].Findings) != 1 {
		t.Fatalf("说明中的引号应恢复为 JSON 字符串内容：%+v", reply)
	}
}

// TestSemanticBundleRecoversOuterBraceForKnownChecks 用途 回放 D 包只缺根对象封口的供应商格式。
// 参数 t 为确认合法检查点保留而截断内容仍拒收的测试上下文。
// 返回值 无。
func TestSemanticBundleRecoversOuterBraceForKnownChecks(t *testing.T) {
	job := semanticJob{compact: true, bundle: bundleD, checks: []checkpointRegistration{
		{RuleID: "protection_level", CheckpointID: "business_impact_subject"},
	}}
	raw := []byte(`{"checks":{"business_impact_subject":{"status":"pass","evidence":[{"block_id":"b1","exact_quote":"服务实际提供档案查询"}],"findings":[]}}`)
	reply, valid := readSemanticBundleReply(raw, job)
	if !valid || reply.Checks["business_impact_subject"].Status != "pass" {
		t.Fatal("已完整闭合的已下发检查点应能恢复根对象封口")
	}
	unrelated := []byte(`{"checks":{"other":{"status":"pass"}}`)
	truncated := []byte(`{"checks":{"business_impact_subject":{"status":"pass","message":"无完整引文`)
	for _, invalid := range [][]byte{unrelated, truncated} {
		if _, valid := readSemanticBundleReply(invalid, job); valid {
			t.Fatal("没有本包检查点或检查点内部截断时不得恢复")
		}
	}
}
