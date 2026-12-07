package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var combinedReportSourceGap = regexp.MustCompile(
	`^(?:定级)?报告(?:正文(?:及|和|与)(?:网络)?拓扑图|(?:网络)?拓扑图(?:及|和|与)正文)(?:均|都)?` +
		`(?:未在(?:本轮|当前)(?:可用)?(?:来源|摘录)中(?:出现|展示|提供|定位)?|` +
		`未(?:纳入|出现在)(?:本轮|当前)(?:可用)?(?:来源|摘录)(?:中)?|` +
		`(?:本轮|当前)(?:来源|摘录)中未见|未获得可用(?:来源|依据|摘录))$`)

var reportTopologySectionPlace = regexp.MustCompile(
	`^(?:(?:定级)?报告)?r02(?:-0[2-7])?(?:(?:至|到|—)r02(?:-0[2-7])?)?$`)

var deferredReportTopicList = regexp.MustCompile(
	`^(?:需核对|待核对|待核实)?([\p{Han}、]{2,80}?)` +
		`(?:无法(?:图文)?(?:对照|比对|核验|核对)|仍待(?:核实|核验|核对|对照))$`)

// reconcileTopologySourceNotices 用途 将已取得当前图像回执的混合缺项还原为正文核对事项。
// 参数 check 为资产终态，docs 为原件，allObserved 表示全部应观察的原图已有当前回执。
// 返回值 无。没有同范围回执时保留缺图说明，正文和其他资产事项始终独立核对。
func reconcileTopologySourceNotices(check *Result, docs []Document, allObserved bool) {
	if !allObserved {
		return
	}
	retained := make(map[string]bool)
	var bodyReviews []string
	check.findings = slices.Clone(check.findings)
	for i := range check.findings {
		finding := &check.findings[i]
		text := independentReportBodyReview(finding.Text)
		if text == "" {
			continue
		}
		if !canReviseTopologySourceFinding(*finding, docs, *check) {
			retained[auditIssueTextKey(finding.Text)] = true
			continue
		}
		finding.Text = text
		bodyReviews = append(bodyReviews, text)
		if finding.Code == "" {
			finding.Code = "R02"
		}
	}
	lines := protectionMessageLines(check.Message)
	changed := false
	for i, line := range lines {
		if retained[auditIssueTextKey(line)] {
			continue
		}
		if text := independentReportBodyReview(line); text != "" {
			lines[i], changed = text, true
		}
	}
	if changed {
		check.Message = strings.Join(deduplicateAuditLines(lines), "\n")
	}
	for _, text := range bodyReviews {
		appendTerminalReceiptLine(check, text)
	}
}

// canReviseTopologySourceFinding 用途 确认混合提示是本批报告的通用 R02 待核。
// 参数 finding、docs、check 分别为既有事项、当前原件及可定位的图像回执。
// 返回值 归属明确且不涉及其他图像位置时为真。
func canReviseTopologySourceFinding(finding reviewFinding, docs []Document, check Result) bool {
	if finding.ForRule != "" || (finding.Kind != "pending" && finding.Kind != "compare") ||
		(finding.Code != "" && finding.Code != "R02") ||
		(finding.Field != "" && finding.Field != "report_network_structure") {
		return false
	}
	if len(finding.Evidence) == 0 {
		place := strings.ToLower(strings.Join(strings.Fields(finding.Place), ""))
		return place == "" || reportTopologySectionPlace.MatchString(place)
	}
	return topologyNoticeCovered(check, docs, finding, true)
}

// independentReportBodyReview 用途 从纯来源受限提示中提取须独立核验的 R02 正文职责。
// 参数 original 为一个完整的旧提示或终审摘要行。
// 返回值 仅含正文核验的说明；存在其他范围、事实或判断时返回空。
func independentReportBodyReview(original string) string {
	line := issueNumber.ReplaceAllString(strings.TrimSpace(original), "")
	line = issueStatusPrefix.ReplaceAllString(line, "")
	line = strings.TrimPrefix(line, "图文或报告原文缺少本项可定位依据，待核：")
	source, topics, ok := strings.Cut(strings.ReplaceAll(line, ",", "，"), "，")
	if !ok || !combinedReportSourceGap.MatchString(comparable(source)) {
		return ""
	}
	topics = strings.TrimRight(strings.Join(strings.Fields(topics), ""), "。.")
	matches := deferredReportTopicList.FindStringSubmatch(topics)
	if len(matches) == 0 {
		return ""
	}
	names := strings.FieldsFunc(matches[1], func(r rune) bool { return strings.ContainsRune("、及和与", r) })
	if len(names) == 0 || slices.ContainsFunc(names, func(name string) bool {
		return !slices.Contains([]string{"物理环境", "网络结构", "网络边界", "边界", "安全措施", "设备部署"}, name)
	}) {
		return ""
	}
	return "定级报告 R02 正文的" + strings.Join(names, "、") + "需核对相应段落。"
}
