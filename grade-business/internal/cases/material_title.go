package cases

import (
	"path"
	"strings"

	"grade-business/internal/filingaudit"
)

const (
	materialKindForm   = "filing_form"
	materialKindReport = "classification_report"
)

// materialTitleKind 用途 统一按标题或文件名识别备案材料类别。
// 参数 name 为标题或文件名，可含附件前缀、版本、模板和用章后缀。
// 返回值 filing_form、classification_report、expert_opinion、authorization_letter 或空。
func materialTitleKind(name string) string {
	if filingPackageMetadata(name) {
		return ""
	}
	stem := materialTitleStem(name)
	switch strings.ToLower(stem) {
	case "filing_form", "备案表", "备案登记表", "等保备案表",
		"信息系统安全等级保护备案表", "网络安全等级保护备案表",
		"信息系统安全等级保护备案登记表", "网络安全等级保护备案登记表",
		"信息系统安全等级保护定级备案表", "网络安全等级保护定级备案表":
		return materialKindForm
	case "classification_report", "定级报告", "系统定级报告", "信息系统定级报告",
		"等级保护定级报告", "等保定级报告",
		"信息系统安全等级保护定级报告", "网络安全等级保护定级报告":
		return materialKindReport
	}
	switch {
	case strings.HasSuffix(stem, "专家意见书"), strings.HasSuffix(stem, "专家意见表"),
		strings.HasSuffix(stem, "定级专家意见"), strings.HasSuffix(stem, "定级评审专家意见"),
		strings.HasSuffix(stem, "专家评审意见"), strings.HasSuffix(stem, "专家评审意见书"),
		strings.HasSuffix(stem, "专家评审意见表"), stem == "专家意见",
		strings.EqualFold(stem, filingaudit.ExpertOpinion):
		return filingaudit.ExpertOpinion
	case strings.HasSuffix(stem, "委托书"), strings.HasSuffix(stem, "委托授权书"),
		strings.HasSuffix(stem, "备案授权书"), strings.HasSuffix(stem, "备案委托函"),
		strings.EqualFold(stem, filingaudit.AuthorizationLetter):
		return filingaudit.AuthorizationLetter
	}
	return ""
}

// materialTitleStem 用途 去除附件前缀、版本、模板标记和用章后缀，保留标题主干。
// 参数 name 为标题或文件名。
// 返回值 可用于类别比对的主干。
func materialTitleStem(name string) string {
	base := path.Base(name)
	stem := strings.TrimSpace(strings.TrimSuffix(base, path.Ext(base)))
	stem = filingTemplatePrefix.ReplaceAllString(stem, "")
	stem = strings.TrimSpace(filingTemplateEdition.ReplaceAllString(stem, ""))
	stem = strings.TrimSuffix(strings.TrimSuffix(stem, "模板"), "模版")
	stem = supplementalTitlePrefix.ReplaceAllString(stem, "")
	for {
		trimmed := supplementalTitleSuffix.ReplaceAllString(stem, "")
		if trimmed == stem {
			break
		}
		stem = trimmed
	}
	digits := strings.TrimLeft(stem, "0123456789")
	withoutNumber := strings.TrimLeft(digits, "._-、 　")
	if len(withoutNumber) < len(digits) && len(digits) < len(stem) {
		stem = withoutNumber
	}
	return strings.TrimSpace(stem)
}
