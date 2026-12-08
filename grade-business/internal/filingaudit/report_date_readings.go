package filingaudit

import (
	"maps"
	"regexp"
	"strings"
)

var reportDateFieldLabels = func() map[string]string {
	fields := maps.Clone(auditFieldLabels)
	fields["本次定级日期"] = "classification_date"
	fields["本次定级时间"] = "classification_date"
	fields["实际投入运行日期"] = "commission_date"
	fields["实际投入运行时间"] = "commission_date"
	fields["实际投运日期"] = "commission_date"
	fields["实际投运时间"] = "commission_date"
	fields["投运日期"] = "commission_date"
	fields["投运时间"] = "commission_date"
	fields["正式投运日期"] = "commission_date"
	fields["正式投运时间"] = "commission_date"
	fields["正式上线日期"] = "commission_date"
	return fields
}()

const reportCurrentObject = `本系统|本定级对象|本次定级对象|该定级对象`

var reportDatedEvent = regexp.MustCompile(
	`^(?:` + reportCurrentObject + `)\s*(?:已)?(?:于|自)\s*(?P<day>` +
		strings.Trim(knownDate.String(), "^$") +
		`)\s*(?:起)?\s*(?P<event>完成(?:了)?(?:本次|本轮)(?:网络安全等级保护)?定级|(?:正式)?(?:投入运行|投入使用|投运)|正式上线)$`)

var reportDatePresentSubject = regexp.MustCompile(`^(?:` + reportCurrentObject + `)\s*`)

// appendReportDateReadings 用途 将明确记录本次时点的报告正文加入独立日期字段。
// 参数 fields、doc、line、quote 为日期索引、报告、原段落及去掉版式说明的原文。
// 返回值 无。只保留同一原句中清楚表明的实填日期及其真实报告出处。
func appendReportDateReadings(fields map[string][]value, doc Document, line Line, quote string) {
	if line.Location == "" || nonActualProtectionText.MatchString(quote) {
		return
	}
	for _, part := range strings.FieldsFunc(quote, func(r rune) bool {
		return strings.ContainsRune("。；;\n", r)
	}) {
		part = strings.TrimSpace(part)
		if key, day := reportDateClause(part); day != "" {
			fields[key] = append(fields[key], value{day, doc.evidenceAt(line.Location, evidenceQuote(part))})
		}
	}
}

// reportDateClause 用途 识别当前对象有明确日期标签或已发生事件的报告短句。
// 参数 clause 为已排除示例、占位及版式说明的原文。
// 返回值 日期字段与原件精度，无法区分时点或只记录计划时为空。
func reportDateClause(clause string) (string, string) {
	text := headingPrefix.ReplaceAllString(clause, "")
	if match := reportDatedEvent.FindStringSubmatch(text); match != nil {
		key, day := "commission_date", match[reportDatedEvent.SubexpIndex("day")]
		if strings.HasPrefix(match[reportDatedEvent.SubexpIndex("event")], "完成") {
			key = "classification_date"
		}
		return key, dateValue(day)
	}
	label := reportDatePresentSubject.ReplaceAllString(text, "")
	if match := protectionFieldDeclaration.FindStringSubmatch(label); match != nil {
		key := reportDateFieldLabels[strings.TrimSpace(match[1])]
		if key == "classification_date" || key == "commission_date" {
			return key, crossComparableDate(match[2])
		}
	}
	return "", ""
}
