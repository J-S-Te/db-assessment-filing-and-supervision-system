package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var serviceGradeMatrix = regexp.MustCompile(`表\s*[二2２]|系统服务(?:安全保护等级)?矩阵`)
var selectedGradeChoice = regexp.MustCompile(`(?:实际)?已(?:勾选|涂黑|选中)|实际(?:勾选|涂黑|选中)|(?:勾选项|涂黑单元格|选中单元格)\s*[:：]`)
var matrixTarget = regexp.MustCompile(`合法权益|社会秩序|公[共众]利益|国家安全|地区安全|国计民生`)
var unselectedGradeChoice = regexp.MustCompile(`未(?:实际)?(?:勾选|选中|涂黑)|未见|没有|标记不清|应当|请选|可选择`)
var observedImportantData = regexp.MustCompile(`^(?:(?:本(?:系统|对象|报告)(?:的)?(?:承载数据)?)?(?:含有?|包含|涉及|处理)|(?:承载数据|数据类型|数据分类|数据级别|数据等级)(?:[:：]|为|属于)|数据(?:列为|划为|判定为))(重要|核心)数据(?:及以上数据)?$`)

const pendingFinalLevelComparison = "【待核实】请按同一定级对象核对备案表和定级报告的实填最终等级。"

// guardAIProtectionClaims 用途 核验旧式模型结论中的矩阵选格、重要数据下限和最终等级复算。
// 参数 result 为已校验结构和引文的审核项，citations、index 为模型引用和本轮出处。
// 返回值 证据可核验的等级结论及待核事项。
func guardAIProtectionClaims(result Result, citations []aiCitation, index map[string]preparedSource) Result {
	if result.RuleID != "protection_level" || (result.Status != "pass" && result.Status != "fail") {
		return result
	}
	lines := protectionMessageLines(result.Message)
	proof := citedProtectionSources(result.Evidence, citations, index)
	kept, pending := false, false
	for i, line := range lines {
		if protectionPendingLine(line) {
			continue
		}
		if (result.Status == "fail" || strings.Contains(line, "R13")) && matrixSelectionClaim(line) &&
			!hasServiceMatrixSelection(proof) {
			lines[i], pending = "【待核实】表二的实际选格或涂黑位置需核验。", true
			continue
		}
		if issue := claimedGradeIssue(line); result.Status == "fail" && issue != "" {
			verified := verifiedGradeDefect(issue, proof)
			if verified == "" {
				lines[i], pending = "【待核实】"+issue+" 的实际等级判定依据需核验。", true
				continue
			}
			lines[i] = verified
		}
		kept = true
	}
	if pending && (result.Status == "pass" || !kept) {
		result.Status, result.CrossMaterial = "manual", false
	}
	result.Message = strings.Join(deduplicateProtectionLines(lines), "\n")
	return result
}

// citedProtectionSources 用途 只返回模型确实引用的报告原文及同位置的结构信息。
// 参数 refs、citations、index 为通过验证的证据、模型引文及来源索引。
// 返回值 用于进一步核对业务语义的出处和原始引文。
func citedProtectionSources(refs []Evidence, citations []aiCitation, index map[string]preparedSource) []preparedSource {
	var proof []preparedSource
	for _, citation := range citations {
		source, known := index[citation.SourceID]
		quote := strings.Join(strings.Fields(citation.Quote), " ")
		if !known || source.Prompt.Category != report || quote == "" || !strings.Contains(source.Prompt.Text, quote) {
			continue
		}
		source.Ref.Quote = evidenceQuote(quote)
		if slices.Contains(refs, source.Ref) {
			proof = append(proof, source)
		}
	}
	return proof
}

// matrixSelectionClaim 用途 区分表二选格问题、固定文字问题和正文分项结论。
// 参数 line 为模型给出的原始审核说明。
// 返回值 属于需要实际选格依据的说明时为真。
func matrixSelectionClaim(line string) bool {
	return (strings.Contains(line, "R13") || serviceGradeMatrix.MatchString(line)) &&
		containsOne(line, []string{"选格", "勾选", "选中", "底纹", "涂黑", "标记"})
}

// hasServiceMatrixSelection 用途 核实表二可见的选中交叉格或明确记述的实际选择。
// 参数 sources 为本项引用的报告原文和结构依据。
// 返回值 引文含实选信息或对应真实着色的等级交叉格时为真。
func hasServiceMatrixSelection(sources []preparedSource) bool {
	for _, source := range sources {
		cell := source.Prompt.Matrix
		if cell != nil && cell.Table == 2 && cell.X >= 1 && cell.X <= 3 && cell.Y >= 1 && cell.Y <= 3 &&
			cell.DirectFill != "" && !strings.EqualFold(cell.DirectFill, "FFFFFF") && levelValue(source.Ref.Quote) != "" {
			return true
		}
		quote := source.Ref.Quote
		if source.Ref.Kind == "image_location" || source.Ref.Kind == "image" ||
			!serviceGradeMatrix.MatchString(source.Ref.Location+" "+source.Prompt.Text) {
			continue
		}
		if !nonActualProtectionText.MatchString(source.Prompt.Text) && !unselectedGradeChoice.MatchString(source.Prompt.Text) &&
			selectedGradeChoice.MatchString(quote) && matrixTarget.MatchString(quote) && degreePhrase.MatchString(quote) {
			return true
		}
	}
	return false
}

// claimedGradeIssue 用途 从没有分类标签的旧式说明中识别具体的等级数值违规。
// 参数 line 为一条模型说明。
// 返回值 需要复算的专项编号，其他事项返回空字符串。
func claimedGradeIssue(line string) string {
	if containsOne(line, []string{"重要数据", "核心数据", "R09"}) && containsOne(line, []string{"等级", "定级"}) &&
		containsOne(line, []string{"下限", "至少", "低于", "过低", "偏低"}) {
		return "R09"
	}
	if !claimsFinalLevelComparison(line) && (strings.Contains(line, "R14") || strings.Contains(line, "最终")) &&
		containsOne(line, []string{"较高", "最高", "取高", "等级推导", "高于分项", "低于分项"}) {
		return "R14"
	}
	return ""
}

// verifiedGradeDefect 用途 用同份报告的实填数值复算专项缺陷并统一描述。
// 参数 issue 为专项编号，sources 为该审核项真正引用的原文。
// 返回值 可复算的缺陷说明，不能确认时为空。
func verifiedGradeDefect(issue string, sources []preparedSource) string {
	if len(sources) == 0 {
		return ""
	}
	first := sources[0].Ref
	var lines []Line
	floor := ""
	for _, source := range sources {
		if source.Ref.AttachmentID != first.AttachmentID || source.Ref.FileName != first.FileName {
			return ""
		}
		if source.Ref.Kind != "" || source.Prompt.Matrix != nil {
			continue
		}
		for _, actual := range actualProtectionLines([]Line{{Text: source.Prompt.Text}}) {
			for _, clause := range strings.FieldsFunc(actual.Text, func(r rune) bool {
				return strings.ContainsRune("，,；;。|｜", r)
			}) {
				clause = strings.TrimSpace(clause)
				if !strings.Contains(source.Ref.Quote, evidenceQuote(clause)) {
					continue
				}
				lines = append(lines, Line{Text: clause, Location: source.Ref.Location}, Line{})
				text := strings.Join(strings.Fields(clause), "")
				if match := observedImportantData.FindStringSubmatch(text); match != nil {
					floor = max(floor, "3")
					if match[1] == "核心" {
						floor = "4"
					}
				}
			}
		}
	}
	grades := reportedLevelFields(Document{Lines: lines})
	business, _ := uniqueProtectionGrade(grades["business_level"])
	if issue == "R09" && floor != "" && business != "" && business < floor {
		class := "重要数据"
		if floor == "4" {
			class = "核心数据"
		}
		return "【明确缺陷】R09 报告载明包含" + class + "，业务信息安全保护等级填为" +
			protectionGradeLabel(business) + "，低于" + protectionGradeLabel(floor) + "下限。"
	}
	service, _ := uniqueProtectionGrade(grades["system_level"])
	final, _ := uniqueProtectionGrade(grades["level"])
	if issue == "R14" && (business != "" || len(grades["business_level"]) == 0) &&
		(service != "" || len(grades["system_level"]) == 0) {
		return finalGradeDefect(business, service, final)
	}
	return ""
}

// claimsFinalLevelComparison 用途 识别两份主材料最终实填等级的跨材料结论。
// 参数 line 为一条终审或比较说明。
// 返回值 同时涉及双方以及明确的最终等级口径时为真。
func claimsFinalLevelComparison(line string) bool {
	return strings.Contains(line, "备案表") && strings.Contains(line, "报告") &&
		(containsOne(line, []string{"最终等级", "最终安全保护等级", "实填最终"}) ||
			strings.Contains(comparable(line), "表三03") || strings.Contains(line, "填报等级") &&
			containsOne(line, []string{"一致", "相同", "相符", "均为", "均是", "待比对", "核对"}))
}

// otherFinalLevelChecks 用途 保留与双方最终等级并写的专家或分项核查。
// 参数 line 为含有主材料等级比较的复合说明。
// 返回值 可单独交给人工核查的独立事项。
func otherFinalLevelChecks(line string) []string {
	var checks []string
	for _, clause := range strings.FieldsFunc(line, func(r rune) bool {
		return strings.ContainsRune("，,。；;", r)
	}) {
		clause = strings.TrimSpace(clause)
		if !claimsFinalLevelComparison(clause) && containsOne(clause, []string{"专家意见", "业务信息", "系统服务", "分项"}) {
			clause = strings.TrimPrefix(strings.TrimPrefix(clause, "并"), "另")
			checks = append(checks, "【待核实】"+clause+"。")
		}
	}
	if len(checks) != 0 {
		return checks
	}
	if strings.Contains(line, "专家意见") {
		checks = append(checks, "【待核实】专家意见的实填等级需单独核验。")
	}
	if containsOne(line, []string{"业务信息", "系统服务", "分项"}) {
		checks = append(checks, "【待核实】提到的分项等级需逐项核验。")
	}
	return checks
}

// protectionMessageLines 用途 按独立结论切分传统的合并说明。
// 参数 message 为旧式模型说明。
// 返回值 去除版式空白的原有结论行。
func protectionMessageLines(message string) []string {
	lines := strings.FieldsFunc(message, func(r rune) bool { return strings.ContainsRune("\n；;", r) })
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

// protectionPendingLine 用途 区分人工待核事项及可以成立的数字缺陷。
// 参数 line 为一条审核说明。
// 返回值 属于待核、待比对或建议时为真。
func protectionPendingLine(line string) bool {
	return strings.HasPrefix(line, "【待核实】") || strings.HasPrefix(line, "【待比对】") ||
		strings.HasPrefix(line, "【建议】") || strings.HasPrefix(line, "待核事项 ")
}

// deduplicateProtectionLines 用途 消除专项证据复算后完全相同的审核结论。
// 参数 lines 为合并或核验后的说明。
// 返回值 保持原顺序的唯一结论。
func deduplicateProtectionLines(lines []string) []string {
	var unique []string
	for _, line := range lines {
		if line != "" && !slices.Contains(unique, line) {
			unique = append(unique, line)
		}
	}
	return unique
}

// guardReportedLevelComparison 用途 根据原件对象和实填值核验备案表与定级报告的最终等级结论。
// 参数 results 为当前审核结论，files 为本轮实际纳入的原件。
// 返回值 无。
func guardReportedLevelComparison(results []Result, files []reviewedDocument) {
	position := slices.IndexFunc(results, func(item Result) bool { return item.RuleID == "protection_level" })
	if position < 0 {
		return
	}
	result := &results[position]
	left, right, formRef, reportRef := matchedFinalProtectionGrades(files)
	result.findings = slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
		return finding.Field == "form_report_final_level" || claimsFinalLevelComparison(finding.Text)
	})
	var lines []string
	checked, independent, pendingOther := false, false, false
	for _, line := range protectionMessageLines(result.Message) {
		if claimsFinalLevelComparison(line) {
			checked = true
			other := otherFinalLevelChecks(line)
			pendingOther = pendingOther || len(other) != 0
			lines = append(lines, other...)
			continue
		}
		independent = independent || (!protectionPendingLine(line) && !strings.HasPrefix(line, "【已核对】"))
		lines = append(lines, line)
	}
	switch {
	case left != "" && right != "":
		if left == right {
			lines = append([]string{"【已核对】备案表最终等级与定级报告的最终等级主值均为" + protectionGradeLabel(left) + "。"}, lines...)
			if checked && !independent && result.Status == "fail" || pendingOther && result.Status == "pass" {
				result.Status, result.CrossMaterial = "manual", false
			}
		} else {
			message := "【前后不一致】备案表实填最终等级与定级报告的最终等级主值分别为" + protectionGradeLabel(left) + "和" + protectionGradeLabel(right) + "。"
			lines = append([]string{message}, lines...)
			result.Status, result.CrossMaterial = "fail", true
		}
		result.Evidence = append([]Evidence{formRef, reportRef}, slices.DeleteFunc(slices.Clone(result.Evidence), func(ref Evidence) bool {
			return ref == formRef || ref == reportRef
		})...)
	case checked:
		lines = append([]string{pendingFinalLevelComparison}, lines...)
		if result.Status == "pass" || result.Status == "fail" && !independent {
			result.Status, result.CrossMaterial = "manual", false
		}
	case result.Status == "pass":
		lines = append(lines, pendingFinalLevelComparison)
		result.Status, result.CrossMaterial = "manual", false
		checked = true
	}
	if checked || left != "" && right != "" {
		result.Message = strings.Join(deduplicateProtectionLines(lines), "\n")
	}
}

// matchedFinalProtectionGrades 用途 在唯一且无对象歧义的主材料对中提取明确实填最终等级。
// 参数 files 为本批真实材料。
// 返回值 双方明确的等级及各自出处，不能比较时返回空值。
func matchedFinalProtectionGrades(files []reviewedDocument) (string, string, Evidence, Evidence) {
	var formDoc, reportDoc *Document
	for i := range files {
		doc := &files[i].doc
		switch doc.Kind {
		case form:
			if formDoc != nil {
				return "", "", Evidence{}, Evidence{}
			}
			formDoc = doc
		case report:
			if reportDoc != nil {
				return "", "", Evidence{}, Evidence{}
			}
			reportDoc = doc
		}
	}
	if formDoc == nil || reportDoc == nil || !compatibleReportedLevelObjects(*formDoc, *reportDoc) {
		return "", "", Evidence{}, Evidence{}
	}
	left, formRef := uniqueProtectionGrade(reportedLevelFields(*formDoc)["level"])
	reportFacts := readReportProtection(*reportDoc)
	right, reportRef := primaryReportGrade(*reportDoc, reportFacts.grades["level"], reportGradeFrequency(*reportDoc, reportFacts, 2))
	return left, right, formRef, reportRef
}
