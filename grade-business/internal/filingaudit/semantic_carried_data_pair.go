package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var carriedDataNameList = regexp.MustCompile(
	`(?:承载的数据|处理的数据|业务数据)(?:主要)?(?:包括|包含)[：:]?([^。；;\n]+)`)
var carriedDataGeneralList = regexp.MustCompile(
	`(?:其中)?([^。；;，,\n]+?)(?:均为|均属于|均划分为)一般数据`)
var contraryCarriedData = regexp.MustCompile(
	`(?:与|同)(?:其他|其它)系统(?:存在|开展|发生|进行)数据(?:流转|交换)|(?:均为|均属于|均划分为)(?:重要数据|核心数据)`)
var carriedDataQualifier = regexp.MustCompile(`[（(][^（）()]*[）)]`)

// matchingCarriedDataDeclaration 用途 比对可明确对应的表六与 R04 的实填数据。
// 参数 filing、doc 为经同对象配对的备案表和定级报告。
// 返回值 数据名称、级别及无对外交互声明均可核验时的双侧证据，其他独立职责继续核验。
func matchingCarriedDataDeclaration(filing, doc Document) []Evidence {
	groups := filingSubcheckTables(filing, 6)
	if len(groups) != 1 {
		return nil
	}
	name := carriedDataNameInput(filing, groups[0])
	grade := branchFieldInput(filing, groups[0].rows, "拟定数据级别|数据级别")
	interaction := branchFieldInput(filing, groups[0].rows, "与其他数据处理者的交互情况|与其他数据处理者交互情况")
	selectedGrade := branchSelectedOptions(grade.text, "一般数据|重要及以上数据")
	selectedInteraction := markedFilingOption.FindAllString(interaction.text, -1)
	if !name.known || !grade.known || !interaction.known || !slices.Equal(selectedGrade, []string{"一般数据"}) ||
		len(selectedInteraction) != 1 {
		return nil
	}
	choice, _, recognized := filingExternalInteractionParty(selectedInteraction[0])
	if !recognized || choice != "无交互" {
		return nil
	}
	names := carriedDataNames(name.text)
	if len(names) == 0 {
		return nil
	}
	refs := carriedDataReportAgreement(doc, names)
	if len(refs) == 0 {
		return nil
	}
	for _, input := range []filingBranchInput{name, grade, interaction} {
		var found bool
		for _, candidate := range input.evidence {
			if ref, ok := semanticOriginalAnchor(filing, candidate); ok {
				refs, found = append(refs, ref), true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return refs
}

// carriedDataNameInput 用途 读取同一物理行中数据名称之后、数据级别之前的实际格。
// 参数 filing、group 为原件与当前物理表六。
// 返回值 唯一的名称值格，多行冲突时不归并。
func carriedDataNameInput(filing Document, group filingSubcheckRows) filingBranchInput {
	var answer filingBranchInput
	for _, row := range group.rows {
		cells := filingLabeledCells(row.Cells, "01", []string{"数据名称"})
		if len(cells) < 2 {
			continue
		}
		if answer.known {
			return filingBranchInput{}
		}
		answer = branchCellInput(filing, cells[1], branchLabelEvidence(filing, cells[0]))
	}
	return answer
}

// carriedDataReportAgreement 用途 从 R04 的实填段落确认对应名单、集体分级及明确无对外流转。
// 参数 doc、names 为定级报告和备案表实填名单。
// 返回值 三个事实的原文出处，找不到唯一整组名单及级别时返回空。
func carriedDataReportAgreement(doc Document, names []string) []Evidence {
	var refs [3]Evidence
	for i, section := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		if section != "R04" || nonActualProtectionText.MatchString(line.Text) {
			continue
		}
		if contraryCarriedData.MatchString(line.Text) {
			return nil
		}
		for slot, expression := range []*regexp.Regexp{carriedDataNameList, carriedDataGeneralList, mergedReportFacts["report_data_exchange"]} {
			for _, match := range expression.FindAllStringSubmatch(line.Text, -1) {
				if slot < 2 {
					scope := match[1]
					if _, after, found := strings.Cut(scope, "其中"); found {
						scope = after
					}
					if !slices.Equal(names, carriedDataNames(scope)) {
						return nil
					}
				}
				quote := evidenceQuote(maskPersonalData(match[0]))
				if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, quote)); ok {
					refs[slot] = ref
				}
			}
		}
	}
	if slices.ContainsFunc(refs[:], func(ref Evidence) bool { return ref.Quote == "" }) {
		return nil
	}
	return refs[:]
}

// carriedDataNames 用途 比较明确列举的数据全称，忽略括号内示例和排版差异。
// 参数 text 为实填单元格或集体数据级别陈述中的名单部分。
// 返回值 规范化排序后的名单，存在未闭合括号或笼统范围时不用于确定比对。
func carriedDataNames(text string) []string {
	text = carriedDataQualifier.ReplaceAllString(text, "")
	if strings.ContainsAny(text, "（）()") {
		return nil
	}
	names := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("、，,；;\n", r) })
	for i, name := range names {
		names[i] = comparable(name)
		if !filled(names[i]) || strings.HasSuffix(names[i], "等") {
			return nil
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
