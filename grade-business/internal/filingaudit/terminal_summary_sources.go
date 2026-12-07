package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var terminalDataParagraph = regexp.MustCompile(
	`第\s*([1-9][0-9]*(?:\s*[、和及]\s*[1-9][0-9]*)*)\s*段`)
var terminalParagraphNumber = regexp.MustCompile(`[1-9][0-9]*`)
var terminalDataCapacity = regexp.MustCompile(`(?i)[0-9]+(?:\.[0-9]+)?\s*(?:GB|TB|MB)`)
var terminalDataResponsibility = regexp.MustCompile(
	`^数据责任仅见第\s*([1-9][0-9]*)\s*段(?:运维部门|运维单位)[“「"]([^“”「」"]{2,60})[”」"]`)
var terminalDataSectionHeading = regexp.MustCompile(`^\s*[，,、]?\s*(?:第\s*[1-9]|$)`)

// attachTerminalReportSummaryLocations 用途 定位已点名且与原件内容相符的数据描述和现有责任描述。
// 参数 issue、doc 为摘要待核及唯一原报告。
// 返回值 无。对引用范围的验证只提供导航，数据处理的结论仍由对应规则决定。
func attachTerminalReportSummaryLocations(issue *Issue, doc Document) {
	if doc.AttachmentID == "" || !terminalSummaryNotice(*issue) {
		return
	}
	if role := terminalDataResponsibility.FindStringSubmatch(issue.Message); len(role) != 0 {
		for _, line := range actualProtectionLines(unitResponsibilityLines(doc.Lines)) {
			if line.Location == "第 "+role[1]+" 段" && strings.Contains(line.Text, role[2]) &&
				containsOne(line.Text, []string{"负责运行维护", "负责运维", "运维部门", "运维单位"}) {
				appendTerminalReviewLocation(issue, doc.evidenceAt(line.Location, ""), "查看报告责任主体原文")
			}
		}
		return
	}
	for _, paragraph := range terminalDataSummaryParagraphs(issue.Message, doc) {
		appendTerminalReviewLocation(issue, paragraph, "查看报告承载数据原文")
	}
}

// terminalDataSummaryParagraphs 用途 把带有实际数据特征的明示段号对应到报告数据节。
// 参数 message、doc 为审核案语及实际报告。
// 返回值 数据规模或类别实填与案语吻合的原文坐标。
func terminalDataSummaryParagraphs(message string, doc Document) []Evidence {
	if !strings.HasPrefix(strings.TrimSpace(message), "第") ||
		containsOne(message, []string{"备案表", "另一报告", "附件", "示例"}) {
		return nil
	}
	locations := terminalDataParagraph.FindAllStringSubmatchIndex(message, 6)
	var refs []Evidence
	excerpts := reportDataExcerpts(doc)
	for i, index := range locations {
		end := len(message)
		if i+1 < len(locations) {
			end = locations[i+1][0]
		}
		body := message[index[1]:end]
		if terminalDataSectionHeading.MatchString(body) {
			continue
		}
		for _, number := range terminalParagraphNumber.FindAllString(message[index[2]:index[3]], 5) {
			where := "第 " + number + " 段"
			for _, excerpt := range excerpts {
				if excerpt.ref.Location == where && terminalCitedDataMatches(body, excerpt) {
					refs = append(refs, excerpt.ref)
				}
			}
		}
	}
	return refs
}

// terminalCitedDataMatches 用途 验证报告实际段落有案语写明的规模或数据类别。
// 参数 body、excerpt 为引用该段的摘要片段及原文。
// 返回值 实填数据规模与全部显式规模一致，或数据类别确实在原文时为真。
func terminalCitedDataMatches(body string, excerpt reportDataExcerpt) bool {
	if excerpt.section != reportCarriedData && excerpt.section != reportBusinessInfo {
		return false
	}
	required := terminalDataCapacity.FindAllString(body, 5)
	if len(required) != 0 {
		actual := terminalDataCapacity.FindAllString(excerpt.ref.Quote, -1)
		return !slices.ContainsFunc(required, func(value string) bool {
			return !slices.ContainsFunc(actual, func(cited string) bool {
				return strings.EqualFold(strings.Join(strings.Fields(cited), ""), strings.Join(strings.Fields(value), ""))
			})
		})
	}
	for _, term := range []string{"个人健康信息", "居民健康档案", "家庭档案", "疾病信息"} {
		if strings.Contains(body, term) && strings.Contains(excerpt.ref.Quote, term) {
			return true
		}
	}
	return false
}

var terminalCertificateReadability = regexp.MustCompile(
	`^图中备案编号平台名称和等级(?:无法读取|无法辨认|不清晰)无法核对其与.+(?:是否对应|是否一致)$`)

// foldTerminalCertificateContent 用途 把同一已附证明图的读图复核要求并回原图卡。
// 参数 issues、notice、doc、removed 为事项、待归并案语、唯一备案表和归并记录。
// 返回值 无。只收拢已定位原图且案语中的平台实填可从表四确认的复核。
func foldTerminalCertificateContent(issues []Issue, notice Issue, doc Document, removed map[string]bool) {
	if !terminalSummaryNotice(notice) || doc.AttachmentID == "" ||
		!terminalCertificateReadability.MatchString(auditIssueTextKey(notice.Message)) {
		return
	}
	refs := certificateImageEvidence(doc, "")
	if len(refs) != 1 || !terminalCertificatePlatformMentioned(doc, notice.Message) {
		return
	}
	photo := refs[0]
	tech := strings.TrimPrefix(photo.Kind, certificateImageKind)
	parent := terminalParentIssue(issues, func(issue Issue) bool {
		return issue.RuleID == notice.RuleID && issue.Status == "pending" && issue.Source != "human" &&
			issue.Field == tech+"_certificate_content" && terminalIssueCitesLocation(issue, photo)
	})
	if parent >= 0 {
		addTerminalIssueAdvice(&issues[parent], "查看原图中的平台名称、备案编号和安全等级，并与表四实填核对。")
		removed[notice.ID] = true
		return
	}
	for i := range issues {
		if issues[i].ID == notice.ID {
			appendTerminalReviewLocation(&issues[i], photo, "查看表四备案证明原图")
			return
		}
	}
}

// terminalCertificatePlatformMentioned 用途 确认说明引用了当前备案表唯一的实填平台名称。
// 参数 doc、message 为实际备案表及图像核验说明。
// 返回值 只有表四当前唯一平台名称出现在核验说明中时为真。
func terminalCertificatePlatformMentioned(doc Document, message string) bool {
	var names []string
	for index, section := range proofSectionsFor(doc) {
		if section != "form4" {
			continue
		}
		name, found := strings.CutPrefix(fieldText(doc.Lines[index].Text), "平台名称")
		name, _, _ = strings.Cut(name, "平台备案编号")
		name = comparable(strings.Trim(name, "_＿：: \t"))
		if found && name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return len(names) == 1 && strings.Contains(comparable(message), names[0])
}

// foldTerminalReportCallRecaps 用途 将同一报告同一对调用和流转位置的通用复述合回具体待核事项。
// 参数 issues、doc、removed 为终审事项、唯一报告及应移除的复述记录。
// 返回值 无。不同调用对象或无法证明两侧位置归属时保留原事项。
func foldTerminalReportCallRecaps(issues []Issue, doc Document, removed map[string]bool) {
	if doc.AttachmentID == "" {
		return
	}
	excerpts := reportDataExcerpts(doc)
	foldNamedReportCallIssues(issues, doc, excerpts, removed)
	for _, issue := range issues {
		if !terminalReportCallIssue(issue) || auditIssueTextKey(issue.Message) != auditIssueTextKey(callFlowComparisonPending) {
			continue
		}
		pair := terminalReportCallPair(issue, doc, excerpts)
		if len(pair) != 2 {
			continue
		}
		parent := terminalParentIssue(issues, func(candidate Issue) bool {
			return !removed[candidate.ID] && terminalReportCallIssue(candidate) &&
				auditIssueTextKey(candidate.Message) != auditIssueTextKey(callFlowComparisonPending) &&
				slices.Equal(terminalReportCallPair(candidate, doc, excerpts), pair)
		})
		if parent >= 0 {
			for _, ref := range issue.Evidence {
				if ref.materialKey() == doc.materialKey() && !terminalIssueCitesLocation(issues[parent], ref) {
					appendTerminalReviewLocation(&issues[parent], ref, "查看同一调用的补充报告原文")
				}
			}
			removed[issue.ID] = true
		}
	}
}

// terminalReportCallIssue 用途 限定可对账的机器生成报告调用流转待核。
// 参数 issue 为候选事项。
// 返回值 属于承载数据正式调用流转字段且待核时为真。
func terminalReportCallIssue(issue Issue) bool {
	return issue.RuleID == carriedDataRuleID && issue.Field == dataCallFlowField &&
		issue.Status == "pending" && (issue.Source == "deepseek" || issue.Source == "local_rules")
}

// terminalReportCallPair 用途 找出本事项真实引用的一处报告调用和一处报告流转。
// 参数 issue、doc、excerpts 为事项、唯一报告和该报告的实际章节。
// 返回值 调用与流转的唯一坐标，其他材料或多个流转位置不能确认时为空。
func terminalReportCallPair(issue Issue, doc Document, excerpts []reportDataExcerpt) []string {
	if slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool { return ref.materialKey() != doc.materialKey() }) {
		return nil
	}
	var call, flow string
	for _, excerpt := range excerpts {
		if !issueTextCites(issue.Evidence, excerpt.ref) {
			continue
		}
		switch {
		case excerpt.section == reportDataCall && containsOne(excerpt.ref.Quote, []string{"调用", "调取", "互联"}):
			if call != "" {
				return nil
			}
			call = excerpt.ref.Location
		case excerpt.section == reportCarriedData && containsOne(excerpt.ref.Quote, []string{"调取", "调用", "流入", "流出"}):
			if flow != "" {
				return nil
			}
			flow = excerpt.ref.Location
		}
	}
	if call == "" || flow == "" {
		return nil
	}
	return []string{call, flow}
}

var terminalTopologyLocationRecap = regexp.MustCompile(
	`^拓扑图(?:将|把)[“「"]([^“”「」"]{2,40})[”」"].*?(?:定级)?报告第\s*([1-9][0-9]*)\s*段`)
var terminalMissingReportPair = regexp.MustCompile(
	`^(?:(?:未提供|本轮未定位到)(?:定级)?报告\s*R03(?:-06)?\s*(?:和|与|及|、)\s*R04|(?:定级)?报告未提供)[，,]\s*无法(?:核对|比对)`)

// foldTerminalTopologyLocationRecap 用途 将同一设备和原段的分区复述归回带图文证据的待核。
// 参数 issues、notice、doc、removed 为本次事项、候选复述、报告及已归并记录。
// 返回值 无。图中设备或参照正文未对上时保留原事项。
func foldTerminalTopologyLocationRecap(issues []Issue, notice Issue, doc Document, removed map[string]bool) {
	if doc.AttachmentID == "" || !terminalSummaryNotice(notice) {
		return
	}
	match := terminalTopologyLocationRecap.FindStringSubmatch(notice.Message)
	if len(match) == 0 || !containsOne(notice.Message, []string{"是否同一数据库", "是否同一设备", "是否同一资产"}) ||
		!containsOne(notice.Message, []string{"所在分区待确认", "所在区域待确认", "分区无法对应"}) ||
		containsOne(notice.Message, []string{"另有", "另需", "同时", "此外", "补充", "确定不一致"}) {
		return
	}
	paragraph := "第 " + match[2] + " 段"
	name, _, _ := strings.Cut(match[1], "（")
	parent := terminalParentIssue(issues, func(issue Issue) bool {
		if issue.RuleID != notice.RuleID || issue.Field != "topology_asset_location" ||
			issue.Status != "pending" || issue.Source == "human" {
			return false
		}
		foundImage := slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
			return ref.materialKey() == doc.materialKey() && topologyImageObservation(ref) &&
				containsTopologyAssetSubject(ref.Quote, match[1])
		})
		foundText := slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
			return ref.materialKey() == doc.materialKey() && ref.Location == paragraph && ref.Quote != "" &&
				containsOne(ref.Quote, []string{"外部网络区", "内部网络区", "所在分区", "管理区"})
		})
		return foundImage && foundText && containsTopologyAssetSubject(issue.Message, name)
	})
	if parent >= 0 {
		removed[notice.ID] = true
	}
}

// repairTerminalDataReportScope 用途 对账跨材料事项引用的已读取报告章节，并保留真正的数据口径待核。
// 参数 issue、filing、doc 为当前待核、对应备案表和唯一报告。
// 返回值 无。原件未找到两处可复核正文时保留原来的缺件提示。
func repairTerminalDataReportScope(issue *Issue, filing, doc Document) {
	if !terminalReportCallIssue(*issue) || filing.AttachmentID == "" || doc.AttachmentID == "" ||
		!sameDateComparisonObject(filing, doc) || !terminalMissingReportPair.MatchString(issue.Message) ||
		len(issue.Evidence) == 0 || slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
		return ref.materialKey() != filing.materialKey()
	}) {
		return
	}
	if !strings.Contains(issue.Message, "表六") {
		return
	}
	excerpts := reportDataExcerpts(doc)
	call := evidencedDataReportSection(excerpts, reportDataCall)
	flow := evidencedDataReportSection(excerpts, reportCarriedData)
	if call == nil || flow == nil {
		return
	}
	issue.Message = terminalMissingReportPair.ReplaceAllString(issue.Message,
		"已定位定级报告 R03-06 和 R04，请核对")
	appendTerminalReviewLocation(issue, *call, "查看报告 R03-06 调用原文")
	appendTerminalReviewLocation(issue, *flow, "查看报告 R04 流转原文")
}

// evidencedDataReportSection 用途 区分实际记录数据调用的正文与只有存储总量的材料。
// 参数 excerpts、section 为该报告已核实的原文及目标章节。
// 返回值 唯一含调用、传输或流向的原文，无法划定阅读范围时为空。
func evidencedDataReportSection(excerpts []reportDataExcerpt, section string) *Evidence {
	var target *Evidence
	for _, excerpt := range excerpts {
		if excerpt.section != section ||
			!containsOne(excerpt.ref.Quote, []string{"实时调取", "数据调用", "流入", "流出"}) {
			continue
		}
		if target != nil {
			return nil
		}
		ref := excerpt.ref
		target = &ref
	}
	return target
}

var terminalReportCallParty = regexp.MustCompile(`与([^，。；：、]{2,45}?)(?:互联|对接)`)
var terminalReportFlowParty = regexp.MustCompile(
	`(?:访问|连接|对接)([^，。；：、]{2,45}?)(?:实时)?(?:调取|调用|获取)`)

// foldNamedReportCallIssues 用途 汇总报告同一调用与流转对端的多条待核描述。
// 参数 issues、doc、excerpts、removed 为待核事项、报告、已定位正文及已归并记录。
// 返回值 无。具体对端或附加的独立问题不同仍单独保留。
func foldNamedReportCallIssues(issues []Issue, doc Document, excerpts []reportDataExcerpt, removed map[string]bool) {
	type pairKey struct{ call, flow string }
	parents := make(map[pairKey]int)
	for i, issue := range issues {
		if !terminalReportCallIssue(issue) || !terminalCallRestatesComparison(issue.Message) &&
			!terminalCallEndpointsNamedDifferently(issue.Message) {
			continue
		}
		pair := terminalReportCallPair(issue, doc, excerpts)
		if len(pair) != 2 || !terminalNamesBothReportEndpoints(issue, excerpts, pair) {
			continue
		}
		key := pairKey{pair[0], pair[1]}
		parent, exists := parents[key]
		if !exists {
			parents[key] = i
			continue
		}
		issues[parent].Evidence = appendUniqueTopologyEvidence(slices.Clone(issues[parent].Evidence), issue.Evidence...)
		addTerminalIssueAdvice(&issues[parent], "核对两处系统名称是否指向同一来源，并确认数据类别和实际调取方向。")
		removed[issue.ID] = true
	}
	for _, issue := range issues {
		if issue.RuleID != carriedDataRuleID || !terminalSummaryNotice(issue) {
			continue
		}
		match := terminalReportCallTwoParagraphs.FindStringSubmatch(issue.Message)
		if len(match) != 3 || !terminalCallRestatesComparison(issue.Message) {
			continue
		}
		pair := []string{"第 " + match[1] + " 段", "第 " + match[2] + " 段"}
		if _, exists := parents[pairKey{pair[0], pair[1]}]; exists &&
			terminalNamesBothReportEndpoints(issue, excerpts, pair) {
			removed[issue.ID] = true
		}
	}
}

var terminalReportCallTwoParagraphs = regexp.MustCompile(
	`^(?:定级)?报告第\s*([1-9][0-9]*)\s*段[^，,。；]+[，,]第\s*([1-9][0-9]*)\s*段`)
var terminalSameSourceQuery = regexp.MustCompile(`是否(?:为)?同一(?:来源|系统|对端|对象)`)

// terminalCallEndpointsNamedDifferently 用途 判断案语是否只补充了同一组调用的名称写法不同。
// 参数 message 为保留待核状态的模型调用对照。
// 返回值 仅同一调用的名称和依此作出的补正动作时为真。
func terminalCallEndpointsNamedDifferently(message string) bool {
	return containsOne(message, []string{"被调系统名称不一致", "来源系统名称不一致"}) &&
		containsOne(message, []string{"统一为实际数据来源系统", "核实实际数据来源系统"}) &&
		!containsOne(message, []string{"涉及单位", "定级范围", "另有", "不同数据类别", "相反方向"})
}

// terminalCallRestatesComparison 用途 识别纯粹核对两个来源名称及同一调用细节的待核。
// 参数 message 为一条报告调用问题文字。
// 返回值 只涉及同一对照且没有额外要求或已确认矛盾时为真。
func terminalCallRestatesComparison(message string) bool {
	return containsOne(message, []string{"待核", "待确认", "待核实", "需确认", "须确认", "需要核实"}) &&
		(terminalSameSourceQuery.MatchString(message) || containsOne(message, []string{"是否为同一", "被调系统是否同一", "对应关系"})) &&
		!containsOne(message, []string{"另有", "另外", "补充", "涉及单位", "定级范围",
			"另需", "不一致", "已确认", "存储位置", "机房", "责任主体"})
}

// terminalNamesBothReportEndpoints 用途 对照报告确实列明的两处调用对端。
// 参数 issue、excerpts、pair 为待核文字、报告引文和两节的确认段号。
// 返回值 事项同时提及原件各自的对端名称时为真。
func terminalNamesBothReportEndpoints(issue Issue, excerpts []reportDataExcerpt, pair []string) bool {
	found := 0
	for _, excerpt := range excerpts {
		var pattern *regexp.Regexp
		switch excerpt.ref.Location {
		case pair[0]:
			pattern = terminalReportCallParty
		case pair[1]:
			pattern = terminalReportFlowParty
		default:
			continue
		}
		names := pattern.FindAllStringSubmatch(excerpt.ref.Quote, 2)
		if len(names) != 1 || !strings.Contains(comparable(issue.Message), comparable(names[0][1])) {
			return false
		}
		found++
	}
	return found == 2
}

var terminalFilingFlowAdvice = regexp.MustCompile(
	`^(?:请|需|须)(?:确认|核对|核实)(?:本单位)?内部归属及与第11项无交互是否对应$`)

// foldTerminalFilingAdvice 用途 移除已有同一实填事项完整承载的表六补正动作。
// 参数 issues、notice、doc、removed 为待办、短句、唯一备案表与已归并记录。
// 返回值 无。主卡尚无该补正说明或原文时，独立保留短句。
func foldTerminalFilingAdvice(issues []Issue, notice Issue, doc Document, removed map[string]bool) {
	if doc.AttachmentID == "" || !terminalSummaryNotice(notice) {
		return
	}
	text, field := auditIssueTextKey(notice.Message), ""
	switch {
	case terminalFilingFlowAdvice.MatchString(text):
		field = filingInternalFlowField
	case terminalStorageAdvice.MatchString(text):
		field = dataStorageField
	default:
		return
	}
	if slices.ContainsFunc(issues, func(issue Issue) bool {
		return issue.RuleID == notice.RuleID && issue.Field == field && issue.Status == "pending" &&
			slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() && ref.Location != "" && ref.Quote != ""
			}) && strings.HasSuffix(auditIssueTextKey(issue.Message), text)
	}) {
		removed[notice.ID] = true
	}
}
