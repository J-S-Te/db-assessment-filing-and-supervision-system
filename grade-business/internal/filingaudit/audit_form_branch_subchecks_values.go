package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var filingCompositeTechnologyLayouts = []struct {
	label  string
	format *regexp.Regexp
	keys   []string
}{
	{"云服务商规模", regexp.MustCompile(`^云服务客户数量\s*[：:]?\s*(.*?)\s*个$`),
		[]string{"cloud_provider_customer_count"}},
	{"大数据平台规模", regexp.MustCompile(`^大数据应用数量\s*[：:]?\s*(.*?)\s*个$`),
		[]string{"bigdata_platform_application_count"}},
	{"云服务商选择", regexp.MustCompile(`^云服务商为\s*[：:]?\s*(.*?)\s*平台安全等级\s*[：:]?\s*(.*?)\s*平台名称\s*[：:]?\s*(.*?)\s*平台备案编号\s*[：:]?\s*(.*)$`),
		[]string{"cloud_customer_provider", "cloud_customer_level", "cloud_customer_platform", "cloud_customer_number"}},
	{"大数据平台选择", regexp.MustCompile(`^大数据平台服务商\s*[：:]?\s*(.*?)\s*平台安全等级\s*[：:]?\s*(.*?)\s*平台名称\s*[：:]?\s*(.*?)\s*平台备案编号\s*[：:]?\s*(.*)$`),
		[]string{"bigdata_application_provider", "bigdata_application_level", "bigdata_application_platform", "bigdata_application_number"}},
}

// filingCompositeTechnologyInput 用途 按原版表四固定格内的标签顺序核对独立填写槽位。
// 参数 doc、rows、key 为备案表原件、本技术区物理行与所需字段标识。
// 返回值 所在真实格和独立槽位文本。不能完整定位原版标签时保留待核。
func filingCompositeTechnologyInput(doc Document, rows []*filingFormRow, key string) filingBranchInput {
	for _, layout := range filingCompositeTechnologyLayouts {
		index := slices.Index(layout.keys, key)
		if index < 0 {
			continue
		}
		input := branchFieldInput(doc, rows, layout.label)
		values := layout.format.FindStringSubmatch(input.text)
		if !input.known || len(values) != len(layout.keys)+1 {
			input.known = false
			return input
		}
		input.text = strings.TrimSpace(values[index+1])
		numbers := platformNumbersInText(values[0])
		for i := range input.evidence {
			input.evidence[i].Quote = maskKnownPlatformNumbers(input.evidence[i].Quote, numbers)
		}
		return input
	}
	return filingBranchInput{}
}

// checkTechnologyOtherExplanation 用途 只在本技术栏实选“其他”时核对自己的补充说明。
// 参数 outcome、selected、text、title 为回执、可确认的选项、值格原文与字段名称。
// 返回值 无，记录已填、确定缺项或说明待核的状态。
func checkTechnologyOtherExplanation(outcome *evaluation, selected []string, text, title string) {
	if !slices.Contains(selected, "其他") {
		outcome.Notes = []string{title + "已明确勾选"}
		return
	}
	explanation, found := filingSelectedOtherExplanation(text)
	switch {
	case found && branchBlank(explanation):
		outcome.Failed = []string{title + "勾选其他但未填写说明"}
	case found && branchActualValue(explanation):
		outcome.Notes = []string{title + "已填写其他说明"}
	default:
		outcome.Manual = []string{title + "的其他选项说明待核"}
	}
}

// filingSelectedOtherExplanation 用途 从唯一实选的“其他”选项尾部取得原件补充说明。
// 参数 text 为同一可读物理格里的实际选项。
// 返回值 选项后实填或空白的文本，以及是否实际找到所选项。
func filingSelectedOtherExplanation(text string) (string, bool) {
	marks := filingBranchBox.FindAllStringIndex(text, -1)
	for i, mark := range marks {
		if strings.ContainsAny(text[mark[0]:mark[1]], "□☐") {
			continue
		}
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		if tail, ok := strings.CutPrefix(strings.TrimSpace(text[mark[1]:end]), "其他"); ok {
			return strings.Trim(tail, " \t　（）():：、，,；;"), true
		}
	}
	return "", false
}
