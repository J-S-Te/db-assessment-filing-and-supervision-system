package filingaudit

import (
	"slices"
	"strings"
)

const personnelContactField = "responsibility_contact_name"

// PublishVerifiedPersonnel 用途 发布时用实际原件结清缓存结论中已经完成的姓名比对。
// 参数 checks 为已取回的终审结论，docs 为当前批次核对过的原件。
// 返回值 无。有效双边引文随规则发布，适用专家签字和独立待核仍保留。
func PublishVerifiedPersonnel(checks []Result, docs []Document) {
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "responsible_person" })
	if index < 0 || (checks[index].Status != "manual" && checks[index].Status != "fail") {
		return
	}
	files := make([]reviewedDocument, 0, len(docs))
	for _, doc := range docs {
		files = append(files, reviewedDocument{doc: doc})
	}
	preserveVerifiedPersonnel(checks, files)
}

// preserveVerifiedPersonnel 用途 在终审中保留可由两份原件直接确认的主管人员姓名比对。
// 参数 checks 为已合并的终审结果，files 为本轮原件及其逐件检查。
// 返回值 无。保留其他职责与签字事项，并将前序引文留在规则证据中。
func preserveVerifiedPersonnel(checks []Result, files []reviewedDocument) {
	position := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "responsible_person" })
	if position < 0 {
		return
	}
	check := &checks[position]
	if !slices.Contains([]string{"pass", "manual", "fail"}, check.Status) {
		return
	}
	var docs []Document
	for _, file := range files {
		docs = append(docs, file.doc)
	}
	var contact evaluation
	evaluateResponsibilityContact(&contact, docs)
	if len(contact.Notes) != 1 || len(contact.Manual) != 0 || len(contact.Failed) != 0 || len(contact.Evidence) != 2 ||
		!separateMaterialSources(contact.Evidence[0], contact.Evidence[1]) || slices.ContainsFunc(contact.Evidence,
		func(ref Evidence) bool { return ref.Location == "" || ref.Quote == "" || ref.Kind != "" }) {
		return
	}
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	contacts := personnelValues(filingPersonnelReadings(*formDoc))
	checked := "【已核对】" + filingFactFields[personnelContactField].success
	if len(contact.Notes) == 1 {
		checked = "【已核对】" + strings.TrimPrefix(contact.Notes[0], "已核对") + "。"
	}
	keys, formRefs := obsoleteFilingPersonnel(files, *formDoc)
	signature := hasPersonnelSignatureScope(docs, check.Evidence, check.findings)
	object := dateComparisonObject(*formDoc, *reportDoc)
	var dataOfficers []value
	if !hasAmbiguousObjectNumbers(docs) {
		dataOfficers = personnelFilingDataOfficers(*formDoc)
	}
	reconcilePersonnelCheck(check, contact.Evidence, formRefs, contacts, checked, keys, signature, object, dataOfficers)
}

// personnelFilingDataOfficers 用途 确定哪些姓名引用实际来自备案表六 05。
// 参数 doc 为已核对表一联系人、可能由旧 Word 转换成分段文本的备案表。
// 返回值 有明确表六标题及字段标签的实填姓名和对应原文。
func personnelFilingDataOfficers(doc Document) []value {
	if officers := filingDetailFacts(doc)[filingDataOfficerField]; len(officers) != 0 {
		return officers
	}
	var officers []value
	var inTableSix bool
	for i, line := range doc.Lines {
		title := comparable(line.Text)
		switch {
		case strings.HasPrefix(title, "表六") && strings.Contains(title, "数据摸底调查表"):
			inTableSix = true
		case strings.HasPrefix(title, "表一"), strings.HasPrefix(title, "表二"), strings.HasPrefix(title, "表三"),
			strings.HasPrefix(title, "表四"), strings.HasPrefix(title, "表五"):
			inTableSix = false
		}
		if !inTableSix || (title != "05数据安全负责人" && title != "数据安全负责人") || i+1 >= len(doc.Lines) {
			continue
		}
		content := doc.Lines[i+1]
		if name := responsibilityNameKey(content.Text); name != "" && responsibilityPersonName.MatchString(name) {
			ref := filingLineEvidence(doc, content, content.Text)
			officers = append(officers, value{text: content.Text, source: ref})
		}
	}
	return officers
}

// obsoleteFilingPersonnel 用途 定位备案表单件给出的无关表一 06 结论和单边比较待核。
// 参数 files 为逐件结论及原件，formDoc 为已经核对姓名的唯一备案表。
// 返回值 可移除的旧说明文本键，以及必须留存的前序原文引用。
func obsoleteFilingPersonnel(files []reviewedDocument, formDoc Document) (map[string]bool, []Evidence) {
	obsolete := make(map[string]bool)
	var refs []Evidence
	for _, file := range files {
		if file.doc.materialKey() != formDoc.materialKey() {
			continue
		}
		for _, check := range file.checks {
			if check.RuleID != "responsible_person" || len(check.Evidence) == 0 ||
				slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
					return ref.materialKey() != formDoc.materialKey()
				}) {
				continue
			}
			addRefs := false
			for _, line := range personnelMessageLines(check.Message) {
				text := auditIssueTextKey(line)
				if containsOne(text, []string{"表一06", "06负责人"}) && strings.Contains(text, "负责人") &&
					!containsOne(text, []string{"r05", "08", "主管人员", "专家"}) ||
					text == "请核对本项实际字段与原件依据" {
					obsolete[text] = true
					addRefs = true
				}
			}
			if addRefs {
				refs = append(refs, check.Evidence...)
			}
		}
	}
	return obsolete, refs
}

// reconcilePersonnelCheck 用途 分开姓名比对、独立职责缺陷与专家签字。
// 参数 check 为终审规则，paired 与 prior 为双边证据和既有逐件引文。
// 参数 contacts 为实读的表一 06、08、10 候选姓名，其中引文与 paired 首项相同者是比对通过的栏目。
// 参数 checked 为指明通过栏目的已核对说明。
// 参数 obsolete、signature、object 为单件误读、实际签字范围和统一识别的定级对象。
// 参数 dataOfficers 为备案表六 05 原文所读出的数据安全负责人。
// 返回值 无。只有剩余项已知且没有独立待核时才确认通过。
func reconcilePersonnelCheck(check *Result, paired, prior []Evidence, contacts []value, checked string,
	obsolete map[string]bool, signature bool, object string, dataOfficers []value,
) {
	check.findings = slices.Clone(check.findings)
	var closedRefs []Evidence
	var matched value
	if position := slices.IndexFunc(contacts, func(contact value) bool {
		return len(paired) != 0 && contact.source == paired[0]
	}); position >= 0 {
		matched = contacts[position]
	}
	before := len(check.findings)
	check.findings = slices.DeleteFunc(check.findings, func(finding reviewFinding) bool {
		if wrongScopePersonnelAbsence(finding, dataOfficers) {
			return true
		}
		resolved := resolvedPersonnelFinding(finding, paired, contacts, object) ||
			!signature && unscopedExpertSignatureFinding(finding, paired, matched, object)
		if resolved {
			closedRefs = append(closedRefs, finding.Evidence...)
		}
		return resolved
	})
	removed := before != len(check.findings)
	lines, recovered := retainedPersonnelLines(check, obsolete, signature)
	removed = removed || recovered
	check.Evidence = slices.Clone(check.Evidence)
	for _, ref := range slices.Concat(paired, prior, closedRefs) {
		if !slices.Contains(check.Evidence, ref) {
			check.Evidence = append(check.Evidence, ref)
		}
	}
	check.Message = strings.Join(append([]string{checked}, lines...), "\n")
	if removed && !signature && !slices.ContainsFunc(lines, func(line string) bool {
		return !strings.HasPrefix(line, "【已核对】")
	}) &&
		!slices.ContainsFunc(check.findings, func(finding reviewFinding) bool { return finding.Kind != "checked" }) {
		check.Status = "pass"
	}
}

// wrongScopePersonnelAbsence 用途 关闭错将表六 05 当作主管人员姓名取证范围的待核。
// 参数 finding 为模型待核，dataOfficers 为单对象备案表中已定位的表六 05 负责人员。
// 返回值 只称两侧姓名缺失，且唯一引文确属表六 05、没有其他实际待核时为真。
func wrongScopePersonnelAbsence(finding reviewFinding, dataOfficers []value) bool {
	if finding.Field != personnelContactField ||
		(finding.Kind != "pending" && finding.Kind != "compare") || len(finding.Evidence) != 1 ||
		containsOne(comparable(finding.Subject), []string{"其他对象", "另一对象", "另一个对象",
			"另一定级对象", "其他系统", "另一系统"}) {
		return false
	}
	ref := finding.Evidence[0]
	return ref.Kind == "" && slices.ContainsFunc(dataOfficers, func(officer value) bool {
		known, name := officer.source, comparable(officer.text)
		return name != "" && ref.materialKey() == known.materialKey() && ref.Location == known.Location &&
			(comparable(ref.Quote) == name || comparable(ref.Quote) == comparable(known.Quote)) &&
			personnelAbsenceMentionsOnlyDataOfficer(finding.Text, name)
	})
}

// personnelAbsenceMentionsOnlyDataOfficer 用途 识别只包含姓名缺失和表六角色不可替代的说明。
// 参数 text 为实际模型说明，name 为表六 05 的归一化实填值。
// 返回值 两个范围都明确且没有独立事项时为真。
func personnelAbsenceMentionsOnlyDataOfficer(text, name string) bool {
	var absent, otherRole bool
	for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) }) {
		switch strings.TrimPrefix(comparable(clause), "但") {
		case "双方姓名均未提供", "双方均未提供姓名", "两份材料均未填写主管人员姓名":
			absent = true
		case "表六05数据安全负责人" + name + "不能替代", "表六05数据安全负责人" + name + "不可替代":
			otherRole = true
		case "", "无法核对一致", "无法核对姓名是否一致":
		default:
			return false
		}
	}
	return absent && otherRole
}

// unscopedExpertSignatureFinding 用途 结清混写在已核对姓名项下的无适用签字说明。
// 参数 finding、paired、matched、object 为待核事项、双边证据、比对通过的备案表姓名及定级对象。
// 返回值 只涉及确认一致的同一姓名和未纳入的专家签字时为真。
func unscopedExpertSignatureFinding(finding reviewFinding, paired []Evidence, matched value, object string) bool {
	if finding.Kind != "pending" && finding.Kind != "compare" {
		return false
	}
	if finding.Subject == "" && len(finding.Evidence) == 0 {
		return personnelExpertSignOnly(finding.Text)
	}
	if finding.Field != personnelContactField || finding.Code != "R05" || len(finding.Evidence) != 1 ||
		containsOne(comparable(finding.Subject), []string{"其他对象", "另一对象", "另一个对象", "其他系统", "另一系统"}) {
		return false
	}
	ref := finding.Evidence[0]
	subject := dateObjectName(finding.Subject)
	if ref.materialKey() == matched.source.materialKey() ||
		subject != "" && subject != object &&
			(len([]rune(subject)) < 4 || !strings.Contains(dateObjectName(ref.FileName), subject)) {
		return false
	}
	quote, name := comparable(ref.Quote), comparable(matched.text)
	if ref.Kind != "" || name == "" || !strings.Contains(quote, name) || !strings.Contains(quote, "主管人员") ||
		!slices.ContainsFunc(paired, func(known Evidence) bool {
			full := comparable(known.Quote)
			return ref.materialKey() == known.materialKey() && ref.Location == known.Location &&
				(strings.Contains(full, quote) || strings.Contains(quote, full))
		}) {
		return false
	}
	return personnelSignatureAbsenceNote(finding.Text, name)
}

// personnelSignatureAbsenceNote 用途 验证说明只含姓名已一致、专家图像缺失和复核要求。
// 参数 text 为模型的单条待核说明，name 为双方姓名的归一化实填值。
// 返回值 有明确的姓名确认和无图说明，且没有任何独立事项时为真。
func personnelSignatureAbsenceNote(text, name string) bool {
	var same, missing bool
	clauses := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) })
	for _, clause := range clauses {
		switch strings.TrimPrefix(comparable(clause), "但") {
		case "", "签字需人工复核", "签字真实性及完整性待人工复核", "签名需人工复核":
		case "双方姓名均为" + name, "双方姓名一致":
			same = true
		case "专家签字原件图像未提供", "未提供专家签字原件图像", "专家签字原件图像缺失":
			missing = true
		default:
			return false
		}
	}
	return same && missing
}

// resolvedPersonnelFinding 用途 关闭同一原件组合中已被双边原文解决的单件姓名待核。
// 参数 finding、paired 为旧待核事项以及完成姓名核验的两侧原件。
// 参数 contacts、object 为实读的表一候选姓名原文和已核定级对象。
// 返回值 仅属于已完成的姓名比对且没有独立未核事项时为真。
func resolvedPersonnelFinding(finding reviewFinding, paired []Evidence, contacts []value, object string) bool {
	if (finding.Kind != "pending" && finding.Kind != "compare") || finding.Field != personnelContactField ||
		len(finding.Evidence) == 0 || containsOne(finding.Text, []string{"职责", "分工", "专家", "签字", "签名"}) {
		return false
	}
	if finding.Subject != "" {
		return resolvedMissingReportContact(finding, contacts, paired, object)
	}
	return !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
		return !slices.ContainsFunc(paired, func(known Evidence) bool { return ref.materialKey() == known.materialKey() })
	})
}

// resolvedMissingReportContact 用途 以已经读取的报告关闭带有模型名称的单边缺报告说明。
// 参数 finding、contacts、paired、object 为早期事项、表一候选实填值、双边原文和对象。
// 返回值 只缺报告或只等同一对象比对，且原引文属于本次表一候选栏目时为真。
func resolvedMissingReportContact(finding reviewFinding, contacts []value, paired []Evidence, object string) bool {
	text := comparable(finding.Text)
	if len(personnelMessageLines(finding.Text)) != 1 || !personnelContactClause(text) ||
		containsOne(text+comparable(finding.Subject), []string{"其他对象", "另一对象", "另一个对象",
			"其他系统", "另一系统", "另一个系统"}) {
		return false
	}
	missing := containsOne(text, []string{"定级报告未提供", "未提供定级报告", "缺少定级报告原件"})
	if !missing && !matchingPersonnelComparisonReminder(finding, paired, object, contacts) {
		return false
	}
	if len(contacts) == 0 {
		return false
	}
	form := contacts[0].source.materialKey()
	var valueCited bool
	for _, ref := range finding.Evidence {
		if ref.Kind != "" || ref.materialKey() != form {
			return false
		}
		if slices.ContainsFunc(contacts, func(contact value) bool {
			citation := comparable(ref.Quote)
			fullQuote, name := comparable(contact.source.Quote), comparable(contact.text)
			return ref.Location == contact.source.Location && name != "" && strings.Contains(citation, name) &&
				(strings.Contains(fullQuote, citation) || strings.Contains(citation, fullQuote))
		}) {
			valueCited = true
		} else if !personnelHeadingCitation(ref, contacts) {
			return false
		}
	}
	return valueCited
}

// personnelHeadingCitation 用途 确认一条栏名引文属于已读取姓名所在的候选栏目。
// 参数 ref 为模型引用的栏目标题，contacts 为表一候选姓名及其完整引文。
// 返回值 引文内容包含在某个候选栏目的原文内时为真。
func personnelHeadingCitation(ref Evidence, contacts []value) bool {
	citation := comparable(ref.Quote)
	return citation != "" && slices.ContainsFunc(contacts, func(contact value) bool {
		return strings.Contains(comparable(contact.source.Quote), citation)
	})
}

// matchingPersonnelComparisonReminder 用途 识别已明确属于同一对象的旧单件姓名比对提示。
// 参数 finding、paired、object、contacts 为模型说明、双边引文、对象和已实读的表一候选姓名。
// 返回值 仅要求比对已读的同一姓名且没有声称差异时为真。
func matchingPersonnelComparisonReminder(finding reviewFinding, paired []Evidence, object string, contacts []value) bool {
	text := comparable(finding.Text)
	rest, ok := strings.CutPrefix(text, "表一")
	if !ok {
		return false
	}
	head, next, ok := strings.Cut(rest, "待与")
	if !ok || !strings.HasSuffix(next, "主管人员姓名比对") ||
		!containsOne(next, []string{"定级报告r05", "报告r05"}) {
		return false
	}
	named := slices.ContainsFunc(reportSupervisorCandidates, func(candidate personnelCandidate) bool {
		name, found := strings.CutPrefix(head, candidate.ordinal+"姓名为")
		return found && slices.ContainsFunc(contacts, func(contact value) bool {
			return name == comparable(contact.text)
		})
	})
	if !named {
		return false
	}
	subject := dateObjectName(finding.Subject)
	return subject != "" && (subject == object || len([]rune(subject)) >= 4 &&
		slices.ContainsFunc(paired, func(ref Evidence) bool {
			return strings.Contains(dateObjectName(ref.FileName), subject)
		}))
}

// retainedPersonnelLines 用途 从规则说明中去除已有原文结论覆盖的旧事项。
// 参数 check、obsolete、signature 为终审规则、备案表单件误读及实际签字范围。
// 返回值 保留的说明及是否已清除待核来源。
func retainedPersonnelLines(check *Result, obsolete map[string]bool, signature bool) ([]string, bool) {
	var lines []string
	var removed bool
	for _, line := range personnelMessageLines(check.Message) {
		if obsolete[auditIssueTextKey(line)] || personnelContactClause(comparable(line)) ||
			!signature && personnelExpertSignOnly(line) {
			removed = true
			continue
		}
		lines = append(lines, line+"。")
	}
	if removed && len(lines) == 1 && lines[0] == "原件内有独立事项需继续核实。" {
		return nil, true
	}
	return lines, removed
}

// personnelMessageLines 用途 将姓名比对与同段中职责或签字的并列说明按句切开。
// 参数 message 为合并前或合并后的模型规则说明。
// 返回值 保留原顺序的独立说明。
func personnelMessageLines(message string) []string {
	lines := strings.FieldsFunc(message, func(r rune) bool { return strings.ContainsRune("。；;\n", r) })
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return slices.DeleteFunc(lines, func(line string) bool { return line == "" })
}

// personnelContactClause 用途 识别仅描述或要求核对表一 08 与 R05 姓名的说明。
// 参数 text 为已统一空格及字母大小写的单句说明。
// 返回值 属于主管人员姓名这一子事项且未混入独立职责时为真。
func personnelContactClause(text string) bool {
	if !strings.Contains(text, "姓名") || !containsOne(text, []string{"r05", "主管人员"}) ||
		containsOne(text, []string{"职责", "分工", "专家", "签字", "签名"}) {
		return false
	}
	return containsOne(text, []string{"08", "联系人"}) ||
		strings.Count(text, "姓名") >= 2 && containsOne(text, []string{"相同", "一致"}) &&
			!containsOne(text, []string{"不同", "不相同", "不一致"})
}

// hasPersonnelSignatureScope 用途 判断终审是否有实际纳入或定位的专家签字材料。
// 参数 docs、refs、findings 为原件、规则证据和已有结构化发现。
// 返回值 有专家意见附件、实际图像位置或可定位专家签字原文时为真。
func hasPersonnelSignatureScope(docs []Document, refs []Evidence, findings []reviewFinding) bool {
	if slices.ContainsFunc(docs, func(doc Document) bool { return doc.Kind == ExpertOpinion }) {
		return true
	}
	hasSignRef := func(ref Evidence) bool {
		return ref.Kind == "image" || ref.Kind == "image_location" || mentionsExpertSignature(ref.Quote)
	}
	return slices.ContainsFunc(refs, hasSignRef) || slices.ContainsFunc(findings, func(finding reviewFinding) bool {
		return slices.ContainsFunc(finding.Evidence, hasSignRef)
	})
}

// personnelExpertSignOnly 用途 区分只讨论专家签字的说明与同时讨论报告职责的说明。
// 参数 text 为一条模型说明或定位在原件中的实际引文。
// 返回值 单独讨论专家签名且没有明确要求或已附签字陈述时为真。
func personnelExpertSignOnly(text string) bool {
	return mentionsExpertSignature(text) &&
		!containsOne(text, []string{"r05", "R05", "职责", "姓名", "已附", "应提供", "应提交", "必须"})
}

// mentionsExpertSignature 用途 识别专家签名的明确角色词和动作词。
// 参数 text 为一段可定位原文或审核说明。
// 返回值 同时提及专家及签名动作时为真。
func mentionsExpertSignature(text string) bool {
	return strings.Contains(text, "专家") && containsOne(text, []string{"签字", "签名"})
}
