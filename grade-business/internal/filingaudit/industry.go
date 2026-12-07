package filingaudit

import (
	"encoding/json"
	"regexp"
	"strings"
)

const filingIndustrySelectionRule = `分别记录表一 12 单位类型和 13 行业类别的实际勾选及位置，按同一备案法人已证实的登记性质和行业核对。表一 12 选“其他”时核对该栏说明。
表一 13 勾选两项及以上时判为缺陷，引用各选项及勾选标记。仅据可辨认的标记识别勾选。单位名称关键词、系统名称、承载业务或服务对象均不能单独证明法人类型或所属行业。
标记看不清或相关登记与行业依据不足时待核。证实错选时注明已选项、可信依据及其差异。表一 13 勾选“099 其他”（旧版“99 其他”）时，说明是否实际填写由本地核验，备注原样留存，模型和引文只使用选项及勾选标记。`

const filingIndustryPrompt = `

【备案表行业类别】
如原件表一明确填写了行业类别（旧表也可能写为行业类型），或有唯一可辨认的已选行业选项，
在 items 同级额外返回 "filingIndustry":{"sourceId":"S1","quote":"行业类别：022银行"}。
填写值引用含字段名的整条原文。选项引用包含勾选标记、行业代码（现行三位，旧表可用两位）和完整名称的连续原文，
例如 "☑022银行"；若唯一选中的是 099 或 99 其他，只引用原件实际选项“☑099其他”或“☑99其他”及原有间距。原件被分段时，仅引用当前分段内可定位的原文。
仅有备选项、选中状态不可辨认、多选、存在冲突或字段无值时省略 filingIndustry。
不得从单位名称、单位类型、主管部门或业务描述推断。filingIndustry 是审核以外的辅助识别结果。`

var filledIndustry = regexp.MustCompile(`^行业(?:类别|类型)\s*[：:]\s*(?:[0-9]{3}\s*)?([\p{Han}]{1,40})$`)
var selectedIndustry = regexp.MustCompile(`[☑☒✓✔√]\s*([0-9]{2,3})\s*(\p{Han}[\p{Han}（）()·]{0,39})`)

// verifiedFilingIndustry 用途 从模型给出的引文核对备案表实际填写或勾选的行业类别。
// 参数 raw 为可选结构化引文，sources 为本轮可引用的材料原文。
// 返回值 可确认的行业名称，原件依据不足或选项不唯一时返回空值。
func verifiedFilingIndustry(raw []byte, sources []preparedSource) string {
	var response struct {
		FilingIndustry json.RawMessage `json:"filingIndustry"`
	}
	var citation aiCitation
	if json.Unmarshal(raw, &response) != nil || len(response.FilingIndustry) == 0 ||
		json.Unmarshal(response.FilingIndustry, &citation) != nil {
		return ""
	}
	var source promptSource
	for _, entry := range sources {
		if entry.Prompt.ID == citation.SourceID {
			source = entry.Prompt
			break
		}
	}
	if source.Category != form || source.Kind == "image" || source.Kind == "image_location" {
		return ""
	}
	quote, text := industryText(citation.Quote), industryText(source.Text)
	if quote == "" || !strings.Contains(text, quote) {
		return ""
	}
	var industry string
	if quote == text {
		if match := filledIndustry.FindStringSubmatch(text); match != nil {
			industry = match[1]
		}
	}
	if industry == "" {
		matches := selectedIndustry.FindAllStringSubmatch(text, 2)
		if len(matches) == 1 && quote == matches[0][0] {
			industry = matches[0][2]
		}
	}
	switch industry {
	case "未填", "未填写", "未选择", "不详", "未知", "待确认", "待定", "无":
		return ""
	}
	if !filled(industry) {
		return ""
	}
	return industry
}

// reviewedFilingIndustry 用途 汇总可核对的备案表单件审核行业。
// 参数 files 为本批次各份材料及已核验的单件和分段结论。
// 返回值 一致且唯一的行业类别，缺少依据或原件不一致时为空。
func reviewedFilingIndustry(files []reviewedDocument) string {
	var industry string
	for _, file := range files {
		if file.doc.Kind != form {
			continue
		}
		if file.industryConflict {
			return ""
		}
		if file.industryType != "" {
			if industry != "" && industry != file.industryType {
				return ""
			}
			industry = file.industryType
		}
	}
	return industry
}

// industryText 用途 获取备案表字段可引用的正文，排除版式标记。
// 参数 text 为模型所见的正文或从正文引用的片段。
// 返回值 统一空格并清除版式标记后的文字。
func industryText(text string) string {
	for _, marker := range []string{"〔Word 符号 ", "〔合并单元格 ", "〔单元格底纹 "} {
		text, _, _ = strings.Cut(text, marker)
	}
	return strings.Join(strings.Fields(text), " ")
}

// includeIndustry 用途 合并同一备案表不同范围确认的行业，冲突时撤销该原件的行业值。
// 参数 industry 为单件或分段核验得到的行业，可为空。
// 返回值 无。
func (file *reviewedDocument) includeIndustry(industry string) {
	if industry == "" || file.industryConflict {
		return
	}
	if file.industryType != "" && file.industryType != industry {
		file.industryType, file.industryConflict = "", true
		return
	}
	file.industryType = industry
}
