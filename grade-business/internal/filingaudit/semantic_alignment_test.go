package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestCompactSubsystemWireUsesIDsOnly 用途 验证续表每一物理行走坐标回执。
// 参数 t 为测试上下文。
// 返回值 无，旧版全文抽取进入生产请求时失败。
func TestCompactSubsystemWireUsesIDsOnly(t *testing.T) {
	doc := subsystemReportFixture(t)
	d := &DeepSeek{}
	spec := checkpointRegistration{"business_description", reportSubsystemRowField, aiExtract, bundleC, onSubsystemRows, "R03-07"}
	job := semanticJob{compact: true, owner: "A", bundle: bundleC, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	job.sources = compactSemanticSources(d.semanticSources(doc, job.owner), job)
	raw, err := d.semanticJobWire(job, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	var wire completionInput
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	var input struct {
		Checkpoints []checkpointRegistration `json:"checkpoints"`
		Candidates  [][2]string              `json:"subsystem_candidates"`
	}
	if err := json.Unmarshal([]byte(wire.Messages[1].Content.(string)), &input); err != nil {
		t.Fatal(err)
	}
	_, expected := subsystemTableRows(doc.Lines)
	if len(input.Checkpoints) != 0 || len(input.Candidates) != len(expected) {
		t.Fatalf("续表应只收到 %d 对位置，实得 %+v", len(expected), input)
	}
	index := indexPreparedSources(job.sources)
	for _, pair := range input.Candidates {
		left, right := index[pair[0]], index[pair[1]]
		if left.Prompt.ID == "" || right.Prompt.ID == "" || left.Prompt.Structure.Row != right.Prompt.Structure.Row {
			t.Fatalf("错误的原件行候选 %v", pair)
		}
	}
}

// TestCompactModelJSONFormattingRecovery 用途 复验格式修复只恢复原有坐标和字符。
// 参数 t 为测试上下文。
// 返回值 无，截断内容无法验收。
func TestCompactModelJSONFormattingRecovery(t *testing.T) {
	raw := []byte("\ufeff ```json\n" + `{"subsystem_rows":[["name","function"]],"checks":{"field":{"status":"pass","evidence":[{"block_id":"b","exact_quote":"路径\D` + "\n材料\"}]}}}\n```")
	reply, ok := readSemanticReply(raw, true)
	if !ok || len(reply.SubsystemRows) != 1 || !slices.Equal(reply.SubsystemRows[0], []string{"name", "function"}) {
		t.Fatalf("格式包装丢失有效坐标: %+v", reply)
	}
	if got := reply.Checks["field"].Evidence[0].ExactQuote; got != "路径\\D\n材料" {
		t.Fatalf("恢复改变了引文字面值 %q", got)
	}
	if _, ok := readSemanticReply([]byte(`{"subsystem_rows":[["name","func`), true); ok {
		t.Fatal("截断的坐标不能补造")
	}
}

// TestImpactAndDataScopeAllowTypedLinkedSections 用途 保留影响论证和数据责任的合法跨章节引用。
// 参数 t 为测试上下文。
// 返回值 无，其他章节或仅网络安全职责不能替代数据安全职责。
func TestImpactAndDataScopeAllowTypedLinkedSections(t *testing.T) {
	for _, tc := range []struct {
		key, section, quote string
		want                bool
	}{
		{"business_impact_subject", "R07", "业务信息遭破坏将侵害公民的合法权益", true},
		{"business_impact_subject", "R07", "如果业务信息泄露，将对社会秩序和公共利益造成损害", true},
		{"business_impact_subject", "R07", "填写说明：如果业务信息泄露，将对社会秩序造成损害", false},
		{"service_impact_subject", "R12", "系统服务中断会对社会秩序产生严重损害", true},
		{"report_data_system_scope", "R04", "本系统处理的业务数据包括调查问卷和录音文件", true},
		{"report_data_responsibility", "R05", "数据管理处负责本系统的数据安全管理", true},
		{"report_data_responsibility", "R05", "信息中心负责本系统的网络安全管理", false},
	} {
		src := preparedSource{Prompt: promptSource{Text: tc.quote,
			Metadata: &sourceMetadata{DocType: report, SectionCode: tc.section}}}
		if got := semanticCrossSectionSource(checkpointRegistration{CheckpointID: tc.key}, src); got != tc.want {
			t.Errorf("%s %s 是否可取证=%t，预期 %t", tc.key, tc.section, got, tc.want)
		}
	}
}

// TestSubsystemPublicationKeepsIndependentlyVerifiedRows 用途 在无模型坐标时保留本地双栏原件证据。
// 参数 t 为测试上下文。
// 返回值 无，未发送完整功能栏的行不能按通过发布。
func TestSubsystemPublicationKeepsIndependentlyVerifiedRows(t *testing.T) {
	doc := subsystemReportFixture(t)
	d := &DeepSeek{}
	spec := checkpointRegistration{"business_description", reportSubsystemRowField, aiExtract, bundleC, onSubsystemRows, "R03-07"}
	job := semanticJob{compact: true, owner: "A", bundle: bundleC, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	job.sources = compactSemanticSources(d.semanticSources(doc, job.owner), job)
	_, expected := subsystemTableRows(doc.Lines)
	for _, missing := range []bool{false, true} {
		planned := job
		if missing {
			planned.sources = slices.DeleteFunc(slices.Clone(job.sources), func(src preparedSource) bool {
				return src.Ref.Location == doc.Lines[expected[0].function[0]].Location
			})
		}
		checks, err := reconcileSemanticJobs([]semanticJob{planned}, []semanticOutcome{{err: modelInvalid}}, &Coverage{}, true)
		if err != nil {
			t.Fatal(err)
		}
		receipts := subsystemRowCoverage([]Document{doc}, checks)
		covered := 0
		for _, item := range receipts {
			if item.Status == "checked" && len(item.Evidence) == 2 {
				covered++
			}
		}
		if !missing && covered != len(expected) || missing && covered >= len(expected) {
			t.Fatalf("缺少一栏=%v，当前双栏核验=%d，总行=%d", missing, covered, len(expected))
		}
	}
}

// TestCarriedScopeAcceptsExplicitOriginalDeclaration 用途 核对缺少模型结论时的实填系统数据范围。
// 参数 t 为测试上下文。
// 返回值 无，没有实际范围的同名章节不直接通过。
func TestCarriedScopeAcceptsExplicitOriginalDeclaration(t *testing.T) {
	spec := checkpointRegistration{carriedDataRuleID, "report_data_system_scope", aiSemantic, bundleE, onReport, "R04-01"}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"本系统承载的数据主要包括调查问卷和录音文件。", true},
		{"R04 承载数据的系统范围", false},
		{"填写说明：本系统承载的数据主要包括示例。", false},
	} {
		design := Document{Kind: report, AttachmentID: "report", Lines: wordLines([]string{"R04 承载数据", tc.text})}
		job := semanticJob{compact: true, owner: "object", docs: []Document{design}}
		job.sources = (&DeepSeek{}).semanticSources(design, job.owner)
		result, ok := mergedReportReceipt(spec, job)
		if ok != tc.want || ok && (len(result.Evidence) != 1 || result.Evidence[0].AttachmentID != "report") {
			t.Errorf("是否可本地证明系统范围=%v，预期%v，回执=%+v", ok, tc.want, result)
		}
	}
}
