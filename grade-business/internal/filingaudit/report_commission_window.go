package filingaudit

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var reportPlannedCommission = regexp.MustCompile(
	`预计(?:将)?(?:于|在)?\s*([0-9]{4})\s*年\s*([0-9]{1,2})\s*月\s*(初|上旬|中旬|下旬)(?:正式)?(?:上线运行|上线|投入运行|投运)`)

// matchingPlannedCommission 用途 核对备案表实际日期是否落在同对象报告明确预计的旬。
// 参数 filing、reportDoc 为同对象双边材料，object 为已确认的对象键。
// 返回值 有双边原件坐标的时序回执。预计窗口不写入实际日期字段。
func matchingPlannedCommission(filing, reportDoc Document, object string) (crossDateResolution, bool) {
	actual, left := uniqueSemanticCoreValue(filing, coreCommissionDates(filing), dateValue)
	day, err := time.Parse(time.DateOnly, actual)
	if object == "" || err != nil || len(coreCommissionDates(reportDoc)) != 0 {
		return crossDateResolution{}, false
	}
	start, end, right, ok := reportCommissionWindow(reportDoc)
	if !ok || day.Before(start) || day.After(end) || !separateMaterialSources(left, right) {
		return crossDateResolution{}, false
	}
	message := fmt.Sprintf("备案表投入运行日期 %s 落在定级报告预计上线窗口 %s 至 %s 内，时序一致。报告记载的是预计上线时间。",
		actual, start.Format(time.DateOnly), end.Format(time.DateOnly))
	return crossDateResolution{label: "投入运行日期", statement: message, finding: reviewFinding{
		Kind: "checked", Field: crossDateFieldPrefix + "commission_date", Subject: object,
		Text: message, Source: "local_rules", Evidence: []Evidence{left, right},
	}}, true
}

// reportCommissionWindow 用途 只从同对象 R01 正文读取唯一、可定位的预计上线旬。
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
			first, last := 1, 10
			switch m[3] {
			case "中旬":
				first, last = 11, 20
			case "下旬":
				first, last = 21, time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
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
