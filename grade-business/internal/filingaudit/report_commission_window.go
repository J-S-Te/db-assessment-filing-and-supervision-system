package filingaudit

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var reportPlannedCommission = regexp.MustCompile(
	`预计(?:将)?(?:于|在)?\s*([0-9]{4})\s*年\s*([0-9]{1,2})\s*月\s*(初|上旬|中旬|下旬)?(?:正式)?(?:上线运行|上线|投入运行|投运)`)

var reportRecordedCommission = regexp.MustCompile(
	`^([^，。；：:]{1,80}?)(?:已)?于\s*([0-9]{4})\s*年\s*([0-9]{1,2})\s*月\s*(?:正式)?(?:上线运行|上线|投入运行|投运)$`)

// matchingCommissionWindow 用途 核对备案表实际日期与报告实载月份或预计上线时间是否相容。
// 参数 filing、reportDoc 为同对象双边材料，object 为已确认的对象键。
// 返回值 带双方原件的日期粒度核对，保持报告的实际、预计及其精度。
func matchingCommissionWindow(filing, reportDoc Document, object string) (crossDateResolution, bool) {
	actual, left := uniqueSemanticCoreValue(filing, coreCommissionDates(filing), dateValue)
	day, err := time.Parse(time.DateOnly, actual)
	if object == "" || err != nil || len(coreCommissionDates(reportDoc)) != 0 {
		return crossDateResolution{}, false
	}
	month, right, recorded := reportRecordedCommissionMonth(reportDoc)
	var message string
	if recorded && day.Year() == month.Year() && day.Month() == month.Month() {
		message = fmt.Sprintf("备案表投入运行日期 %s 与定级报告记载的 %d 年 %d 月上线运行在月份上相符。",
			actual, month.Year(), month.Month())
	} else if start, end, planned, ok := reportCommissionWindow(reportDoc); !recorded && ok && !day.Before(start) && !day.After(end) {
		right = planned
		message = fmt.Sprintf("备案表投入运行日期 %s 落在定级报告预计上线窗口 %s 至 %s 内，时序一致。报告记载的是预计上线时间。",
			actual, start.Format(time.DateOnly), end.Format(time.DateOnly))
	}
	if message == "" || !separateMaterialSources(left, right) {
		return crossDateResolution{}, false
	}
	return crossDateResolution{label: "投入运行日期", statement: message, finding: reviewFinding{
		Kind: "checked", Field: crossDateFieldPrefix + "commission_date", Subject: object,
		Text: message, Source: "local_rules", Evidence: []Evidence{left, right},
	}}, true
}

// reportRecordedCommissionMonth 用途 读取报告 R01 已实际上线的唯一月份及其归属。
// 参数 doc 为同一对象的报告原件。
// 返回值 实际月份、可跳转的连续原文及是否确认，预计、建设或多义记录不采用。
func reportRecordedCommissionMonth(doc Document) (time.Time, Evidence, bool) {
	name, _ := uniqueSemanticCoreValue(doc, coreObjectNames(doc), dateObjectName)
	var month time.Time
	var anchor Evidence
	sections := semanticSectionCodes(doc)
	for i, line := range actualProtectionLines(doc.Lines) {
		if sections[i] != "R01" {
			continue
		}
		for _, clause := range strings.FieldsFunc(line.Text, func(r rune) bool {
			return strings.ContainsRune("，,。；;", r)
		}) {
			quote := strings.TrimSpace(clause)
			match := reportRecordedCommission.FindStringSubmatch(quote)
			if len(match) == 0 || dateObjectName(match[1]) != name && !reportDatePresentSubject.MatchString(match[1]) {
				continue
			}
			found, err := time.Parse("2006-1", match[2]+"-"+match[3])
			ref, located := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, quote))
			if err != nil || !located {
				continue
			}
			if !month.IsZero() && month != found {
				return time.Time{}, Evidence{}, false
			}
			month, anchor = found, ref
		}
	}
	return month, anchor, !month.IsZero()
}

// reportCommissionWindow 用途 只从同对象 R01 正文读取唯一、可定位的预计上线时间。
// 参数 doc 为已按定级对象拆分的报告。
// 返回值 公历窗口的起止日期和原句，多个不同窗口或缺原件证据时返回假。
func reportCommissionWindow(doc Document) (time.Time, time.Time, Evidence, bool) {
	var start, end time.Time
	var anchor Evidence
	sections := semanticSectionCodes(doc)
	for i, line := range actualProtectionLines(doc.Lines) {
		if sections[i] != "R01" {
			continue
		}
		for _, m := range reportPlannedCommission.FindAllStringSubmatch(line.Text, -1) {
			year, _ := strconv.Atoi(m[1])
			month, _ := strconv.Atoi(m[2])
			if month < 1 || month > 12 || year < 1900 {
				continue
			}
			lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
			first, last := 1, lastDay
			switch m[3] {
			case "初", "上旬":
				last = 10
			case "中旬":
				first, last = 11, 20
			case "下旬":
				first = 21
			}
			from := time.Date(year, time.Month(month), first, 0, 0, 0, 0, time.UTC)
			to := time.Date(year, time.Month(month), last, 0, 0, 0, 0, time.UTC)
			if !start.IsZero() && (!start.Equal(from) || !end.Equal(to)) {
				return time.Time{}, time.Time{}, Evidence{}, false
			}
			ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, strings.TrimSpace(m[0])))
			if ok {
				start, end, anchor = from, to, ref
			}
		}
	}
	return start, end, anchor, !start.IsZero()
}
