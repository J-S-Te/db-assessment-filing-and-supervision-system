package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var topologyReportQuantityRecap = regexp.MustCompile(
	`^(?:(?:定级)?报告(?:正文)?)?第\s*([1-9][0-9]*)\s*段(?:仅|只)(?:列出|列|写明|写)(?:了)?` +
		`(?:各类)?(?:设备|资产)(?:的)?(?:类别|种类)[，,](?:未载明|未明确|未注明|未写明|未给出)` +
		`(?:各类|具体|实际)?(?:设备|资产)?(?:数量|台数)[，,](?:(?:设备)?(?:数量|台数)待(?:核实|核对|确认)|` +
		`(?:需|请)(?:核实|核对|确认)(?:各类|具体|实际)?(?:设备|资产)?(?:数量|台数))[。.]?$`)

// foldTerminalTopologyQuantityRecaps 用途 由已有的设备数量回执接收同一正文段的重复待核。
// 参数 issues、doc、removed 为当前问题卡、唯一报告及被并回主卡的标识。
// 返回值 无。原图只作为查阅位置，附带独立问题或来源不同的案语继续保留。
func foldTerminalTopologyQuantityRecaps(issues []Issue, doc Document, removed map[string]bool) {
	if doc.AttachmentID == "" {
		return
	}
	targets := plannedTopologyCounts(doc)
	if len(targets) != 1 || targets[0].target.Location == "" {
		return
	}
	for _, notice := range issues {
		location := topologyReportQuantityRecapLocation(notice, doc)
		if location == "" {
			continue
		}
		source := doc.evidenceAt(location, "")
		parent := terminalParentIssue(issues, func(issue Issue) bool {
			return issue.RuleID == "assets" && issue.Field == topologyAssetCountField &&
				issue.Status == "pending" && issue.Source != "human" &&
				terminalIssueCitesLocation(issue, source) &&
				!slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
					return ref.materialKey() != doc.materialKey()
				})
		})
		if parent < 0 {
			continue
		}
		appendTerminalReviewLocation(&issues[parent], targets[0].target, "查看定级报告拓扑图")
		removed[notice.ID] = true
	}
}

// topologyReportQuantityRecapLocation 用途 定位只复述报告正文设备类别和缺少数量的机器待核事项。
// 参数 notice、doc 为待处理问题卡及唯一报告原件。
// 返回值 与报告实际设备段一致的位置，混有独立意见或其他原件时为空。
func topologyReportQuantityRecapLocation(notice Issue, doc Document) string {
	if notice.RuleID != "assets" || notice.Status != "pending" || notice.Source == "human" ||
		notice.TerminalFinding || notice.Field != "report_equipment_deployment" &&
		(notice.Source != "summary" || notice.Field != "") {
		return ""
	}
	line := issueNumber.ReplaceAllString(strings.TrimSpace(notice.Message), "")
	match := topologyReportQuantityRecap.FindStringSubmatch(issueStatusPrefix.ReplaceAllString(line, ""))
	if len(match) == 0 {
		return ""
	}
	location := "第 " + match[1] + " 段"
	if slices.ContainsFunc(notice.Evidence, func(ref Evidence) bool {
		return ref.materialKey() != doc.materialKey() || ref.Location != location
	}) {
		return ""
	}
	if !slices.ContainsFunc(topologyAssetParagraphs(doc), func(paragraph topologyAssetParagraph) bool {
		return paragraph.location == location
	}) {
		return ""
	}
	return location
}
