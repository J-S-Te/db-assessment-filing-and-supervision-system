package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const (
	cloudDeploymentPairKey    = "form_report_cloud_deployment"
	reportR02HeadingNumberKey = "report_r02_heading_number"
)

var cloudDeploymentStatement = regexp.MustCompile(
	`^(?:(?:本|该)(?:定级对象|系统|网络)(?:的)?[\s　]*)?((?:云计算|云)?部署模式[\s　]*(?:为|是|[：:])[\s　]*(.+))$`)
var currentCloudDeploymentSubject = regexp.MustCompile(`^(?:本|该)(?:定级对象|系统|网络)`)
var emptyR02HeadingNumber = regexp.MustCompile(`^(?:\([\s　]*\)|（[\s　]*）)[\s　]*定级对象构成$`)

// planCloudDeploymentComparisons 用途 逐个配对核对表四实选云部署模式和报告 R02 实填模式。
// 参数 docs 为本批独立材料范围。
// 返回值 双方均有唯一明确原文时的核对回执。
func planCloudDeploymentComparisons(docs []Document) []AuditSubcheck {
	forms, reports := splitFormReports(docs)
	var checks []AuditSubcheck
	for _, filing := range forms {
		other := semanticPairedReport(filing, forms, reports)
		if other.Kind != report || !interconnectionSameObject(filing, other) ||
			interconnectionDifferentPeriod(filing, other) {
			continue
		}
		selected, filingRef := readFilingCloudDeployment(filing)
		stated, reportRef := readReportCloudDeployment(other)
		if selected == "" || stated == "" || !filingRef.HasDirectQuote() || !reportRef.HasDirectQuote() {
			continue
		}
		const title = "备案表表四与定级报告 R02 云计算部署模式"
		item := AuditSubcheck{RuleID: "assets", Key: cloudDeploymentPairKey, Title: title,
			Status: "checked", Message: title + "一致", Evidence: []Evidence{filingRef, reportRef}}
		setFieldOccurrence(&item, filing, filingRef.Location)
		if selected != stated {
			item.Status = "issue_found"
			item.Message = "备案表表四勾选“" + selected + "”，定级报告 R02 明确写为“" + stated +
				"”，两处填报的云计算部署模式不一致。请按实际部署模式核实并统一填写。"
			item.finding = reviewFinding{Kind: "cross_defect", FindingType: "mismatch", Code: "R02",
				Field: item.Key, CheckKey: item.Key, AuditScope: item.ScopeKey, Place: title}
		}
		checks = append(checks, item)
	}
	return checks
}

// readFilingCloudDeployment 用途 仅在一张逻辑表四上读取明确启用且唯一勾选的云部署模式。
// 参数 doc 为同对象的备案表。
// 返回值 可比较的模式与确切选项的原件锚点，无法确认时为空。
func readFilingCloudDeployment(doc Document) (string, Evidence) {
	groups := filingSubcheckTables(doc, 4)
	if len(groups) != 1 {
		return "", Evidence{}
	}
	count := 0
	for _, caption := range filingFormCaptions(doc.Lines) {
		if caption.number == 4 {
			count++
		}
	}
	if count > 1 {
		return "", Evidence{}
	}
	rows := groups[0].rows
	adoption := branchFieldInput(doc, rows, filingCloudAdoptionLabels)
	if !adoption.known || technologyChoice(adoption.text) != filingTechAdopted {
		return "", Evidence{}
	}
	deployment := branchFieldInput(doc, rows, filingCloudDeploymentField.labels)
	choices := branchSelectedOptions(deployment.text, filingCloudDeploymentField.options)
	if !deployment.known || len(choices) != 1 {
		return "", Evidence{}
	}
	selected := choices[0]
	if selected == "其他" {
		selected, _ = filingSelectedOtherExplanation(deployment.text)
		selected = strings.Trim(selected, " 　_＿")
	}
	mode := cloudDeploymentName(selected)
	return mode, locatedCloudDeploymentChoice(doc, deployment.evidence, mode)
}

// locatedCloudDeploymentChoice 用途 在表四值格原文中定位已选模式的单独勾选片段。
// 参数 doc、refs、mode 为备案表、已读取值格的各段及唯一归一模式。
// 返回值 含实际选中符号及物理格位的引文，无法定位时为空。
func locatedCloudDeploymentChoice(doc Document, refs []Evidence, mode string) Evidence {
	if mode == "" {
		return Evidence{}
	}
	for _, line := range doc.Lines {
		if !slices.ContainsFunc(refs, func(ref Evidence) bool { return ref.Location == line.Location }) {
			continue
		}
		text := fieldText(line.Text)
		marks := filingBranchBox.FindAllStringIndex(text, -1)
		for index, mark := range marks {
			if strings.ContainsAny(text[mark[0]:mark[1]], "□☐") {
				continue
			}
			end := len(text)
			if index+1 < len(marks) {
				end = marks[index+1][0]
			}
			choice := strings.TrimSpace(text[mark[0]:end])
			option := strings.TrimSpace(text[mark[1]:end])
			if other, found := filingSelectedOtherExplanation(choice); found {
				option = strings.Trim(other, " 　_＿")
			}
			if cloudDeploymentName(option) != mode {
				continue
			}
			if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, choice)); ok {
				return ref
			}
		}
	}
	return Evidence{}
}

// cloudDeploymentName 用途 归一表四选项与报告声明中的明确部署模式。
// 参数 raw 为某一已选选项或报告部署模式字段的原文。
// 返回值 独立模式名称，平台名、并列选择和未辨明说明返回空。
func cloudDeploymentName(raw string) string {
	name := strings.TrimSuffix(strings.TrimSuffix(comparable(raw), "模式"), "部署")
	switch name {
	case "公有", "公有云":
		return "公有云"
	case "私有", "私有云":
		return "私有云"
	case "混合", "混合云":
		return "混合云"
	case "政务", "政务云":
		// 政务云是第三方公有云的一种部署形态，不能和“公有云”判成两种互斥模式。
		return "公有云"
	}
	return ""
}

// readReportCloudDeployment 用途 在报告 R02 正文唯一定位同一对象直接声明的部署模式。
// 参数 doc 为与同一备案表配对的定级报告。
// 返回值 规范模式与具体原句位置，模板、多个模式或不可定位时返回空。
func readReportCloudDeployment(doc Document) (string, Evidence) {
	var mode string
	var ref Evidence
	for i, section := range semanticSectionCodes(doc) {
		if section != "R02" {
			continue
		}
		line := doc.Lines[i]
		if reportAnnexHeading.MatchString(fieldText(line.Text)) {
			break
		}
		for _, statement := range reportCloudDeploymentStatements(line.Text) {
			value := cloudDeploymentName(statement[2])
			if value == "" || mode != "" && mode != value {
				return "", Evidence{}
			}
			if anchored, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, statement[1])); ok {
				mode, ref = value, anchored
			}
		}
	}
	return mode, ref
}

// reportCloudDeploymentStatements 用途 排除计划、示例和其他对象，只保留明确的部署模式声明。
// 参数 text 为报告 R02 的一个实际段落。
// 返回值 每条部署模式的连续原文及实填值。
func reportCloudDeploymentStatements(text string) [][]string {
	var result [][]string
	for _, sentence := range strings.FieldsFunc(fieldText(text), func(ch rune) bool {
		return strings.ContainsRune("。；;\n", ch)
	}) {
		sentence = strings.TrimSpace(sentence)
		if nonActualProtectionText.MatchString(sentence) || containsOne(sentence,
			[]string{"规划", "计划", "拟", "曾", "历史", "此前", "原系统", "其他系统", "外部系统", "子系统", "建议", "可能"}) {
			continue
		}
		current := currentCloudDeploymentSubject.MatchString(sentence)
		for index, part := range strings.FieldsFunc(sentence, func(ch rune) bool { return ch == '，' || ch == ',' }) {
			clause := strings.TrimSpace(part)
			if index > 0 && !current && !currentCloudDeploymentSubject.MatchString(clause) {
				continue
			}
			if statement := cloudDeploymentStatement.FindStringSubmatch(clause); statement != nil {
				result = append(result, statement)
			}
		}
	}
	return result
}

// planReportR02HeadingNumber 用途 确认原件 R02 在题名仍可识别时实写了空括号编号。
// 参数 doc 为本批定级报告及其可读原件段落。
// 返回值 带题名锚点的独立格式缺陷。没有显式空括号时保持原有语义识别。
func planReportR02HeadingNumber(doc Document) []AuditSubcheck {
	for _, line := range doc.Lines {
		if line.Structure != nil && line.Structure.Table != 0 ||
			!emptyR02HeadingNumber.MatchString(fieldText(line.Text)) {
			continue
		}
		ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, fieldText(line.Text)))
		if !ok {
			continue
		}
		item := AuditSubcheck{RuleID: "assets", Key: reportR02HeadingNumberKey,
			Title: "定级报告 R02 章节编号", Status: "issue_found", Evidence: []Evidence{ref},
			Message: "定级报告 R02“定级对象构成”的标题括号内缺少章节序号，请补填“二”。"}
		setFieldOccurrence(&item, doc, line.Location)
		item.finding = reviewFinding{Kind: "defect", FindingType: "format", Code: "R02",
			Field: item.Key, CheckKey: item.Key, AuditScope: item.ScopeKey, Place: item.Title,
			Actual: ref.Quote, Expected: "（二）定级对象构成"}
		return []AuditSubcheck{item}
	}
	return nil
}
