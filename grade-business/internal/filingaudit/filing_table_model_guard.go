package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const filingWholeTableScope = `表[一二三四五六1-6](?:表)?`
const filingWholeTableMissing = `(?:缺整表|整表缺失|缺失整表|未见(?:到)?|未找到|未读到|未检出|` +
	`未提供|未提交|未上传|没有|缺少|缺失)`
const filingWholeTableCaption = `(?:单位基本情况|定级对象情况|定级对象定级情况|` +
	`新技术新应用场景信息表|定级对象提交材料情况|数据摸底调查表)?`
const filingWholeTableQuantity = `[0-9一二三四五六七八九十]+张`

var filingWholeTableClaim = regexp.MustCompile(
	filingWholeTableScope + `(?:的)?(?:张数|应有` + filingWholeTableQuantity + `|重复(?:提交|填写)|` +
		`(?:多[出了]|少了?|仅有|只应有)` + filingWholeTableQuantity + `)` +
		`|(?:` + filingWholeTableScope + filingWholeTableCaption + filingWholeTableMissing +
		`|(?:` + filingWholeTableMissing + `|(?:还需|应当?|须)(?:上传|提交|提供|补交))` +
		filingWholeTableScope + filingWholeTableCaption + `)(?:` + filingWholeTableQuantity + `|整表|全表|整张)?$`)

// releaseFilingTableCountsToLocal 用途 将模型对整张物理表的计数及缺失猜测交回原件清点。
// 参数 item 为本轮结构化或旧格式的模型单规则结果。
// 返回值 保留栏位缺陷及其他事项，剔除只能由批次全量原件判断的张数结论。
func releaseFilingTableCountsToLocal(item aiItem) aiItem {
	var findings []aiFinding
	removed := false
	for _, finding := range item.Findings {
		if strings.HasPrefix(finding.Field, filingTableCountPrefix) && strings.HasSuffix(finding.Field, "_count") {
			removed = true
			continue
		}
		remaining, changed := splitLegacyTableReviewMessage(finding.Text)
		removed = removed || changed
		if changed && !hasRemainingFilingModelDefect(remaining, nil) &&
			(finding.Kind == "defect" || finding.Kind == "cross_defect") {
			continue
		}
		if changed {
			finding.Text = strings.Join(remaining, "。")
		}
		if !changed || len(remaining) != 0 {
			findings = append(findings, finding)
		}
	}
	remaining, changed := splitLegacyTableReviewMessage(item.Message)
	if !removed && !changed {
		return item
	}
	item.Findings = findings
	item.Message = "备案表适用性、张数与缺整表以本地原件清点为准。"
	if len(remaining) > 0 {
		item.Message = strings.Join(remaining, "。\n") + "。"
	}
	if item.Status == "fail" && !hasRemainingFilingModelDefect(remaining, findings) {
		item.Status = "manual"
	}
	return item
}

// splitLegacyTableReviewMessage 用途 去掉整表推断，保留同句中可独立核验的其他栏位。
// 参数 message 为模型返回的案语或结构化发现文本。
// 返回值 去除推断后的句子和是否发生删除。
func splitLegacyTableReviewMessage(message string) ([]string, bool) {
	var remaining []string
	removed := false
	for _, line := range strings.FieldsFunc(message, func(r rune) bool {
		return strings.ContainsRune("。；;\n", r)
	}) {
		clauses := strings.FieldsFunc(line, func(r rune) bool { return r == '，' || r == ',' })
		kept := slices.DeleteFunc(clauses, func(clause string) bool {
			match := filingWholeTableClaim.MatchString(comparable(clause))
			removed = removed || match
			return match
		})
		if len(kept) > 0 {
			remaining = append(remaining, strings.TrimSpace(strings.Join(kept, "，")))
		}
	}
	return remaining, removed
}

// hasRemainingFilingModelDefect 用途 保留同一规则下与张数无关的独立缺陷。
// 参数 lines、findings 为移除整表猜测后剩余的原案语及结构化发现。
// 返回值 存在明确独立问题时为真。
func hasRemainingFilingModelDefect(lines []string, findings []aiFinding) bool {
	return slices.ContainsFunc(findings, func(finding aiFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	}) || slices.ContainsFunc(lines, func(line string) bool {
		return !protectionPendingLine(line) && !skipIssueLine(line) &&
			containsOne(line, []string{"不一致", "冲突", "不符", "缺失", "缺少", "漏填", "未填", "空白", "错误"})
	})
}
