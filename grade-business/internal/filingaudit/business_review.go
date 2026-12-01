package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var businessHeading = regexp.MustCompile(`^(业 *务 *描 *述|业务功能描述|业务表述|承载业务|系统服务描述)(?:[ ：:]+(.*))?$`)
var businessSplit = regexp.MustCompile(`[、，,。；;！!？?\n]|以及|和`)

const (
	filingBusiness  = "备案表业务描述"
	carriedBusiness = "定级报告承载业务"
	systemService   = "定级报告系统服务描述"
)

type businessPassage struct {
	section string
	line    int
	value   value
}

// businessPassages 用途为查找三处业务正文，保留段落级证据，避免将相邻章节算入业务。
// 参数 doc 为已解析的备案表或定级报告。
// 返回值 可定位的实际业务段落，含所处章节。
func businessPassages(doc Document) []businessPassage {
	var found []businessPassage
	section, count := "", 0
	for i, line := range doc.Lines {
		raw := strings.Join(strings.Fields(line.Text), " ")
		text := raw
		if match := businessHeading.FindStringSubmatch(headingPrefix.ReplaceAllString(raw, "")); match != nil {
			section, text, count = businessSection(doc.Kind, comparable(match[1])), match[2], 0
		} else if headingPrefix.MatchString(raw) || line.Matrix != nil {
			section = ""
		}
		if section == "" || !filled(text) || strings.HasPrefix(text, "表") || count >= 8 {
			continue
		}
		ref := Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			Location: line.Location, Quote: evidenceQuote(line.Text)}
		found = append(found, businessPassage{section, i, value{text, ref}})
		count++
		if doc.Kind == form {
			section = ""
		}
	}
	return found
}

// businessSection 用途为将实际填报字段和报告标题区分为三个审核位置。
// 参数 kind、name 为原件类别和已归一化的字段名称。
// 返回值 审核定位名称，无法识别时为空。
func businessSection(kind, name string) string {
	switch {
	case kind == form && name != "系统服务描述":
		return filingBusiness
	case kind == report && name == "承载业务":
		return carriedBusiness
	case kind == report && name == "系统服务描述":
		return systemService
	default:
		return ""
	}
}

// evaluateBusiness 用途为核对备案表摘要能否由报告承载业务及系统服务正文支持。
// 参数 out、in 为当前规则结论及原件输入。
// 返回值 无，核对结论和三处原文存入 out。
func evaluateBusiness(out *evaluation, in auditInput) {
	groups := make(map[string][]string)
	counts := make(map[string]int)
	for _, doc := range in.docs {
		counts[doc.Kind]++
		if audience := serviceAudienceEvidence(doc); len(audience) != 0 {
			out.addEvidence(audience[:min(2, len(audience))]...)
			out.Notes = append(out.Notes, bothServiceAudiences)
		}
		for _, passage := range businessPassages(doc) {
			groups[passage.section] = append(groups[passage.section], passage.value.text)
			out.addEvidence(passage.value.source)
		}
	}
	if counts[form] > 1 || counts[report] > 1 || len(groups[filingBusiness]) > 1 {
		out.Manual = append(out.Manual, "存在多份材料或多处备案表业务描述，请先按同一定级对象确认对应关系")
		return
	}
	for _, section := range []string{filingBusiness, carriedBusiness, systemService} {
		if len(groups[section]) == 0 {
			out.Manual = append(out.Manual, section+"未读取到可核对的正文")
		}
	}
	if len(out.Manual) > 0 {
		return
	}
	compareBusinessDescriptions(out, groups[filingBusiness][0],
		strings.Join(groups[carriedBusiness], "。"), strings.Join(groups[systemService], "。"))
}

// compareBusinessDescriptions 用途为在本地按明确功能和可印证的服务事项核对简写说明。
// 参数 out、filing、carrying、service 为结论及三处实际原文。
// 返回值 无，记录相符、明确排除或具体需进一步核对的事项。
func compareBusinessDescriptions(out *evaluation, filing, carrying, service string) {
	claims := businessClaims(filing)
	if len(claims) == 0 {
		out.Manual = append(out.Manual, "备案表业务描述未提取到可明确比对的业务功能")
		return
	}
	carriedText, serviceText := comparable(carrying), comparable(service)
	var missing []string
	sharedService := false
	for _, claim := range claims {
		anchor := businessServiceAnchor(claim)
		inService := strings.Contains(serviceText, anchor)
		if explicitlyExcludesBusiness(carrying, claim) || explicitlyExcludesBusiness(service, claim) {
			out.Failed = append(out.Failed, "备案表列明“"+claim+"”，定级报告对应正文明确说明不提供或不涉及该项")
			continue
		}
		sharedService = sharedService || inService
		if businessScopeClaim(claim) && !strings.Contains(serviceText, claim) ||
			!businessSupported(claim, carriedText, inService) {
			missing = append(missing, claim)
		}
	}
	if len(missing) > 0 {
		out.Manual = append(out.Manual, "备案表所列“"+strings.Join(missing[:min(len(missing), 5)], "、")+"”需进一步核对报告对应功能或服务范围")
	}
	if !sharedService && len(out.Failed) == 0 {
		out.Manual = append(out.Manual, "系统服务描述缺少可直接核对的共同服务事项，请确认能否概括备案表中的主要功能")
	}
	if len(out.Failed) == 0 && len(out.Manual) == 0 {
		out.Notes = append(out.Notes, "已核对三个描述，备案表列出的主要功能均有承载业务原文依据，系统服务描述与主要业务方向对应")
	}
}

// businessClaims 用途为拆出备案表明示功能或范围，清理陈述中通用的引导语。
// 参数 text 为备案表业务描述原文。
// 返回值 按原顺序去重的申报事项。
func businessClaims(text string) []string {
	var claims []string
	for _, part := range businessSplit.Split(text, -1) {
		claim := comparable(part)
		for _, prefix := range []string{"该系统", "本系统", "系统", "同时", "主要提供", "提供", "主要包括", "包括"} {
			claim = strings.TrimPrefix(claim, prefix)
		}
		for _, suffix := range []string{"等管理功能", "等功能", "等业务", "等"} {
			claim = strings.TrimSuffix(claim, suffix)
		}
		if claim != "" && !slices.Contains(claims, claim) {
			claims = append(claims, claim)
		}
	}
	return claims
}

// businessServiceAnchor 用途为从功能名称提取可在系统服务描述中核实的对象名称。
// 参数 claim 为备案表明示业务功能。
// 返回值 不含常见功能动作尾缀的具体对象名。
func businessServiceAnchor(claim string) string {
	for _, action := range []string{"管理", "办理", "维护", "查询", "统计", "处理"} {
		if base, ok := strings.CutSuffix(claim, action); ok && utf8.RuneCountInString(base) >= 4 {
			return base
		}
	}
	return claim
}

// businessSupported 用途为核对报告承载业务已覆盖申报项，可由服务原文印证省略的对象修饰词。
// 参数 claim、carrying 为业务功能及承载业务归一化正文，corroborated 为系统服务是否明示对应对象。
// 返回值 有直接支持或同一对象证据时为真。
func businessSupported(claim, carrying string, corroborated bool) bool {
	if strings.Contains(carrying, claim) {
		return true
	}
	for _, prefix := range []string{"居民", "客户", "用户"} {
		if shorter, ok := strings.CutPrefix(claim, prefix); corroborated && ok && utf8.RuneCountInString(shorter) >= 4 &&
			strings.Contains(carrying, shorter) {
			return true
		}
	}
	return false
}

// businessScopeClaim 用途为识别需要核对服务对象或范围的明示约束。
// 参数 claim 为归一化的申报事项。
// 返回值 包含明确服务对象或范围词时为真。
func businessScopeClaim(claim string) bool {
	return strings.Contains(claim, "服务范围") || strings.Contains(claim, "服务对象") ||
		strings.Contains(claim, "面向") || strings.Contains(claim, "覆盖") || strings.Contains(claim, "仅限")
}

// explicitlyExcludesBusiness 用途为识别正文中明确否认申报功能的完整分句。
// 参数 text、claim 为报告依据与备案表中的同一项功能。
// 返回值 明确排除此项功能且无其他限定时为真。
func explicitlyExcludesBusiness(text, claim string) bool {
	for _, clause := range businessSplit.Split(text, -1) {
		plain := comparable(clause)
		for _, negative := range []string{"不提供", "不支持", "不包含", "不涉及"} {
			prefix, excluded, ok := strings.Cut(plain, negative)
			qualified := slices.ContainsFunc([]string{"并非", "不是", "是否", "如果", "可能", "计划", "若"}, func(word string) bool {
				return strings.Contains(prefix, word)
			})
			if ok && !qualified && (excluded == claim || excluded == claim+"功能") {
				return true
			}
		}
	}
	return false
}

// verifyServiceAudienceFact 用途 按实际勾选及整套系统的明示服务限制复核模型意见。
// 参数 finding 为当前本轮发现，index 为已发送的原件引文及结构。
// 返回值 按服务对象规则校正的发现以及是否适用本项核对。
func verifyServiceAudienceFact(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if finding.Field != filingServiceAudienceField && finding.Field != serviceAudienceComparisonField {
		return finding, false
	}
	docs := citedFilingDocuments(index, finding.Evidence)
	var refs, reportRefs []Evidence
	for _, doc := range docs {
		refs = append(refs, serviceAudienceEvidence(doc)...)
		if doc.Kind == report {
			for _, ref := range finding.Evidence {
				if sameFilingEvidenceDocument(ref, Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName}) {
					reportRefs = append(reportRefs, ref)
				}
			}
		}
	}
	if !supportsFilingFact(finding.Field, refs, finding.Evidence) || len(refs) != 1 {
		return pendingServiceAudience(finding), true
	}
	if finding.Field == serviceAudienceComparisonField {
		if len(docs) != 2 || len(reportRefs) == 0 || !comparableServiceAudienceDocuments(docs) {
			return pendingServiceAudience(finding), true
		}
		if restricted := slices.IndexFunc(reportRefs, excludesServiceAudience); restricted >= 0 {
			finding.Kind, finding.Source = "cross_defect", "local_rules"
			finding.Text = "备案表服务对象包括内部人员和社会公众，定级报告对同一系统明确排除其中一类。"
			finding.Evidence = append(refs, reportRefs[restricted])
			return finding, true
		}
		if !slices.ContainsFunc(reportRefs, func(ref Evidence) bool {
			return internalAudience.MatchString(ref.Quote) || publicAudience.MatchString(ref.Quote)
		}) {
			return pendingServiceAudience(finding), true
		}
	}
	finding.Kind, finding.Source = "checked", "local_rules"
	finding.Text, finding.Evidence = bothServiceAudiences, append(refs, reportRefs...)
	return finding, true
}

// comparableServiceAudienceDocuments 用途 核验服务对象比对的两个材料是否有对象冲突。
// 参数 docs 为实际引用的一份备案表和一份定级报告。
// 返回值 可在同一审核对象下比对时为真。
func comparableServiceAudienceDocuments(docs []Document) bool {
	fields := collect(docs)
	for _, key := range []string{"system", "object"} {
		formValues, _ := valuesFor(fields[form][key], comparable)
		reportValues, _ := valuesFor(fields[report][key], comparable)
		if len(formValues) > 1 || len(reportValues) > 1 ||
			len(formValues) == 1 && len(reportValues) == 1 && formValues[0] != reportValues[0] {
			return false
		}
	}
	return true
}

// pendingServiceAudience 用途 在没有同口径原件时保留服务对象核对事项。
// 参数 finding 为模型提出的单条服务对象结论。
// 返回值 保留出处的待核实意见。
func pendingServiceAudience(finding reviewFinding) reviewFinding {
	finding.Kind, finding.Source = "pending", "local_rules"
	finding.Text = "请依据同一定级对象的实际勾选和服务范围核对服务对象。"
	return finding
}
