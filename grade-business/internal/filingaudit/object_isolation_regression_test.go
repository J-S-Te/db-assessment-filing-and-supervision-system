package filingaudit

import "testing"

// TestVerifiedFindingRejectsUnrecognizedMixedObjectSources 用途 验证未知主体不能借用两份对象原文确证问题。
// 参数 t 为结构化发现与同一请求的来源索引测试上下文。
// 返回值 无。
func TestVerifiedFindingRejectsUnrecognizedMixedObjectSources(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := goldenReport("26002", "乙业务系统", "第三级", "", false)
	index := make(map[string]preparedSource)
	for i, doc := range []Document{a, b} {
		line := doc.Lines[0]
		source := aiSource(i+1, doc, line.Location)
		source.Prompt.Text = line.Text
		source.Prompt.ObjectID = []string{"26001", "26002"}[i]
		index[source.Prompt.ID] = source
	}
	raw := aiFinding{Kind: "defect", Subject: "未登记的对象", Text: "建设年月未填写",
		Evidence: []aiCitation{{SourceID: "S1", Quote: a.Lines[0].Text}, {SourceID: "S2", Quote: b.Lines[0].Text}}}
	got, ok := verifiedFinding("responsible_entity", raw, index)
	if !ok || got.Kind != "pending" || len(got.Evidence) != 0 {
		t.Fatalf("无法确认主体且引用多个对象时，应移除对象引文并待核：%+v, %t", got, ok)
	}
}

// TestPublishTerminalIssueSeparatesObjectsInOneAttachment 用途 验证同附件多范围终审按对象过滤。
// 参数 t 为合订材料及终审发布链路测试上下文。
// 返回值 无。
func TestPublishTerminalIssueSeparatesObjectsInOneAttachment(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := goldenReport("26002", "乙业务系统", "第三级", "", false)
	a.AttachmentID, b.AttachmentID = "combined", "combined"
	a.FileName, b.FileName = "合订版.docx", "合订版.docx"
	a.ScopeID, b.ScopeID = "scope-a", "scope-b"
	b.Lines = append(b.Lines, Line{Location: "第 21 段", Text: "定级对象名称：乙业务系统"})
	refA := a.evidenceAt("第 2 段", "甲业务系统")
	refB := b.evidenceAt("第 21 段", "乙业务系统")
	for _, c := range []struct {
		name, subject string
		want          []Evidence
	}{
		{name: "已知乙仅保留乙", subject: "26002", want: []Evidence{refB}},
		{name: "同对象名称仅保留乙", subject: "乙业务系统", want: []Evidence{refB}},
		{name: "未知主体丢弃不同对象引文", subject: "未登记的对象"},
	} {
		t.Run(c.name, func(t *testing.T) {
			checks := []Result{{RuleID: "responsible_entity", Status: "fail", Issues: []Issue{{
				RuleID: "responsible_entity", Kind: "defect", Status: "confirmed", Subject: c.subject,
				Message: "建设年月未填写", Source: "deepseek", Evidence: []Evidence{refA, refB},
			}}}}
			got := PublishTerminalAuditIssues(checks, nil, []Document{a, b})
			if len(got) != 1 || got[0].Status != "pending" || len(got[0].Evidence) != len(c.want) {
				t.Fatalf("发布时必须移除越对象引文并待核：%+v", got)
			}
			for i, ref := range c.want {
				if got[0].Evidence[i] != ref {
					t.Fatalf("发布保留了错误的原件：%+v", got[0].Evidence)
				}
			}
		})
	}
}

// TestCheckedReceiptDoesNotSuppressOtherScopeInOneAttachment 用途 验证一方的回执不能吞掉同附件另一对象的待核。
// 参数 t 为两对象共享附件标识时的覆盖测试上下文。
// 返回值 无。
func TestCheckedReceiptDoesNotSuppressOtherScopeInOneAttachment(t *testing.T) {
	a := Evidence{AttachmentID: "combined", FileName: "合订版.docx", ScopeID: "scope-a"}
	b := Evidence{AttachmentID: "combined", FileName: "合订版.docx", ScopeID: "scope-b"}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "responsible_person",
		Title: "R05 主管人员姓名", Status: "checked", Evidence: []Evidence{a}}}}
	issues := []Issue{{RuleID: "responsible_person", Status: "pending", Source: "deepseek",
		Message: "需核对报告 R05 的主管人员姓名", Evidence: []Evidence{b}}}
	got := suppressCheckedPendingIssues(issues, coverage)
	if len(got) != 1 {
		t.Fatalf("乙对象的独立待核必须保留，实际 %v", got)
	}
}

// TestVerifiedFindingKeepsPublicUnitEvidenceInMixedRequest 用途 验证保留公共证据和已知主体证据。
// 参数 t 为混合对象来源测试上下文。
// 返回值 无。
func TestVerifiedFindingKeepsPublicUnitEvidenceInMixedRequest(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := goldenReport("26002", "乙业务系统", "第三级", "", false)
	globalText, foreignText, ownText := "单位名称：合成机关", "甲业务系统数据", "乙业务系统数据"
	index := map[string]preparedSource{
		"S1": {Prompt: promptSource{ID: "S1", ObjectID: "GLOBAL", Text: globalText}, Ref: a.evidenceAt("第 2 段", globalText)},
		"S2": {Prompt: promptSource{ID: "S2", ObjectID: "26001", Text: foreignText}, Ref: a.evidenceAt("第 3 段", foreignText)},
		"S3": {Prompt: promptSource{ID: "S3", ObjectID: "26002", Text: ownText}, Ref: b.evidenceAt("第 7 段", ownText)},
	}
	raw := aiFinding{Kind: "pending", Subject: "26002", Text: "建设年月待核",
		Evidence: []aiCitation{{SourceID: "S1", Quote: globalText}, {SourceID: "S2", Quote: foreignText},
			{SourceID: "S3", Quote: ownText}}}
	got, ok := verifiedFinding("responsible_entity", raw, index)
	if !ok || got.Kind != "pending" || len(got.Evidence) != 2 ||
		got.Evidence[0].Quote != globalText || got.Evidence[1].Quote != ownText {
		t.Fatalf("应保留公共原文和乙对象原文：%+v, %t", got, ok)
	}
}

// TestSummaryFindingRejectsCrossObjectWithoutWireTags 用途 验证关闭协议标签时终审仍按本机来源拦截串台。
// 参数 t 为真实终审来源构造及结构化回包测试上下文。
// 返回值 无。
func TestSummaryFindingRejectsCrossObjectWithoutWireTags(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := goldenReport("26002", "乙业务系统", "第三级", "", false)
	a.proof, b.proof = &proofSections{doc: a}, &proofSections{doc: b}
	var files []reviewedDocument
	var refs []Evidence
	for _, doc := range []Document{a, b} {
		line := doc.Lines[0]
		ref := doc.evidenceAt(line.Location, line.Text)
		refs = append(refs, ref)
		files = append(files, reviewedDocument{doc: doc, checks: []Result{{
			RuleID: "responsible_entity", Status: "manual", Message: "建设年月待核", Evidence: []Evidence{ref},
		}}})
	}
	_, sources := summarySources(files)
	var citations []aiCitation
	for _, source := range sources {
		if source.Ref == refs[0] || source.Ref == refs[1] {
			if source.Prompt.ObjectID != "" {
				t.Fatal("默认配置无需向模型发送对象标签")
			}
			citations = append(citations, aiCitation{SourceID: source.Prompt.ID, Quote: source.Ref.Quote})
		}
	}
	if len(citations) != 2 {
		t.Fatalf("终审必须收到两份材料的确切出处，实际 %v", citations)
	}
	raw := aiFinding{Kind: "defect", Subject: "未登记对象", Text: "建设年月缺失", Evidence: citations}
	got, ok := verifiedFinding("responsible_entity", raw, indexPreparedSources(sources))
	if !ok || got.Kind != "pending" || len(got.Evidence) != 0 {
		t.Fatalf("终审回包有跨对象出处时应降为待核：%+v, %t", got, ok)
	}
}

// TestObjectEvidenceUsesUniqueNumberForSameName 用途 验证报告只有同名时仍保留有效的双边证据。
// 参数 t 为备案表和无编号报告的同对象归属测试上下文。
// 返回值 无。
func TestObjectEvidenceUsesUniqueNumberForSameName(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := auditFixture(report, "报告.docx", "定级对象名称：甲业务系统", "安全保护等级：第二级")
	refs := []Evidence{a.evidenceAt("第 1 段", "定级对象编号：26001"),
		b.evidenceAt("第 1 段", "定级对象名称：甲业务系统")}
	issues := []Issue{{RuleID: "responsible_entity", Kind: "cross_defect", Status: "confirmed",
		Subject: "26001", Message: "备案表和报告建设单位不一致", Evidence: refs}}
	got := guardObjectIssues(issues, []Document{a, b}, true)
	if got[0].Status != "confirmed" || len(got[0].Evidence) != 2 {
		t.Fatalf("同名可唯一确认对象时应保留双方引文：%+v", got)
	}
}

// TestObjectEvidenceDoesNotInheritOwnerOfUnidentifiedScope 用途 验证未知合订范围不能沿用同附件另一对象的编号。
// 参数 t 为合订材料的已识别范围、未知范围及原文证据测试上下文。
// 返回值 无。
func TestObjectEvidenceDoesNotInheritOwnerOfUnidentifiedScope(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := auditFixture(report, "合订版.docx", "材料身份因缺页无法识别")
	a.AttachmentID, b.AttachmentID = "combined", "combined"
	a.FileName, b.FileName = "合订版.docx", "合订版.docx"
	a.ScopeID, b.ScopeID = "scope-a", "scope-b"
	refA := a.evidenceAt("第 1 段", "定级对象编号：26001")
	refB := b.evidenceAt("第 41 段", "材料身份因缺页无法识别")
	issues := []Issue{{RuleID: "responsible_entity", Kind: "defect", Status: "confirmed",
		Subject: "26001", Message: "建设年月缺失", Evidence: []Evidence{refA, refB}}}
	got := guardObjectIssues(issues, []Document{a, b}, true)
	if got[0].Status != "pending" || len(got[0].Evidence) != 1 || got[0].Evidence[0] != refA {
		t.Fatalf("不得把未知范围视为甲对象：%+v", got)
	}
}

// TestScopeRejectedFindingDoesNotReappearAsConfirmedSummary 用途 验证跨对象废弃的发现不会由同规则的摘要再次确证。
// 参数 t 为模拟保留旧摘要的模型规则结果测试上下文。
// 返回值 无。
func TestScopeRejectedFindingDoesNotReappearAsConfirmedSummary(t *testing.T) {
	a := goldenForm("26001", "甲业务系统", "第二级", [4]string{})
	b := goldenReport("26002", "乙业务系统", "第三级", "", false)
	const problem = "建设年月未填写"
	foreign := a.evidenceAt("第 7 段", "预计于九月上线")
	check := Result{RuleID: "responsible_entity", Status: "fail", Message: problem,
		Evidence: []Evidence{foreign}, findings: []reviewFinding{{
			Subject: "26002", Kind: "pending", Text: objectReviewMessage(problem, crossObjectReviewNote),
		}}}
	got := PublishTerminalAuditIssues([]Result{check}, nil, []Document{a, b})
	if len(got) != 1 || got[0].Status != "pending" || len(got[0].Evidence) != 0 {
		t.Fatalf("摘要不得重新确证已降级发现：%+v", got)
	}
}
