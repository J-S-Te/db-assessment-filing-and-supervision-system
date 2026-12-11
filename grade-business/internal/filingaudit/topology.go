package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

// TopologyEvidenceLimit 是单份报告保留的拓扑图证据位置上限。
const TopologyEvidenceLimit = 8

const (
	topologyPending    = "pending"
	topologyObserved   = "observed"
	topologyPartial    = "partial"
	topologyUnreadable = "unreadable"
	topologyFailed     = "failed"
)

const (
	topologyLocalReadSummary       = "拓扑图已定位，资产名称和数量仍待图文核验。"
	topologyLocalOCRSummary        = "已在本机识别拓扑图中的文字标签，资产名称和数量仍待图文核验。"
	legacyTopologyLocalReadSummary = "拓扑图已定位，原图证据列出本机文字读取情况，设备连线和边界仍待图文核验。"
	legacyTopologyPendingSummary   = "拓扑图已定位，待送检，请核对当前附件版本的批准区域和裁切配置。"
	legacyTopologyPartialSummary   = "拓扑图已送检，部分内容可读，未读清的节点、连线或边界需人工图文对照。"
)

var absentTopologyNotice = regexp.MustCompile(`^(?:第[0-9]+段仅有网络拓扑图如下(?:所示)?)?` +
	`(?:本轮无可用拓扑图像|本轮没有可用拓扑图像|本轮拓扑图未送检)` +
	`(?:待人工核对网络分区设备位置和数量边界及定级范围|待人工核对(?:设备|资产)名称和数量|待人工进行图文对照|需人工进行图文对照)?$`)

var scopedAbsentTopologyNotice = regexp.MustCompile(
	`^(?:(?:定级)?报告((?:第\s*[0-9]+\s*段[、和及与]?)+已(?:文字)?说明[^，,。；;]{1,180})[，,]\s*但(?:是)?)?` +
		`(?:(?:定级)?报告)?第\s*([0-9]+)\s*段(?:的)?(?:网络)?拓扑图(?:无可用图像|没有可用图像|未获图像依据)` +
		`(?:[，,]\s*(?:待|需)人工核对(?:图中)?([^。；;（）()]+)(?:[（(]R02(?:-0[2-7])?(?:、R02(?:-0[2-7])?)*[）)])?)?[。.]?$`)

var topologyFigureIntro = regexp.MustCompile(`^(?:本系统|系统)?(?:网络)?拓扑图(?:如下(?:所示)?|见下图)$`)

// FilingTopologyImageLocation 用途为按同一原件的唯一媒体引用获取 Word 段落证据位置。
// 参数 lines、name 为解析段落及获准核验的内嵌媒体名称。
// 返回值 可唯一定位的段落，重复引用或没有关联段落时为空。
func FilingTopologyImageLocation(lines []Line, name string) string {
	var location string
	for _, line := range lines {
		if !slices.Contains(line.TopologyImages, name) {
			continue
		}
		if location != "" {
			return ""
		}
		location = line.Location
	}
	return location
}

// isReportTopology 用途为界定图像理解和补 OCR 仅检查报告的拓扑区域。
// 参数 doc、image 为实际材料与已经选中的图像区域。
// 返回值 当前图像与报告拓扑核对相关时为真。
func isReportTopology(doc Document, image Image) bool {
	return doc.Kind == report && image.RuleID == "assets" &&
		(image.Topology || strings.Contains(image.Question, "拓扑"))
}

// topologyOutcome 用途为合并同一报告内多个已送检区域的实际结果。
// 参数 states 为各个真实尝试的核验状态。
// 返回值 当前报告对应的汇总状态，未尝试时为空。
func topologyOutcome(states []string) string {
	if len(states) == 0 {
		return ""
	}
	if !slices.ContainsFunc(states, func(state string) bool { return state != states[0] }) {
		return states[0]
	}
	if slices.Contains(states, topologyObserved) || slices.Contains(states, topologyPartial) {
		return topologyPartial
	}
	return topologyFailed
}

// attachTopologyReview 用途为把本地发现的图像及实际核验状态绑定到报告资产项。
// 参数 doc、checks、observations、status 为报告、已核验结论、视觉依据和执行状态。
// 返回值 保留可点击出处的结论，可用性状态不依赖模型是否引用图像。
func attachTopologyReview(doc Document, checks []Result, observations []preparedSource, status string) []Result {
	if doc.Kind != report {
		return checks
	}
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "assets" })
	if index < 0 {
		return checks
	}
	checks = slices.Clone(checks)
	check := &checks[index]
	check.Evidence = slices.Clone(check.Evidence)
	for _, source := range observations {
		if source.Prompt.RuleID == "assets" && !slices.Contains(check.Evidence, source.Ref) {
			check.Evidence = append(check.Evidence, source.Ref)
		}
		if source.Prompt.RuleID == "assets" && source.VisualStatus == topologyObserved &&
			!source.ocrFallback && topologyImageObservation(source.Ref) {
			check.topologyObservations = appendUniqueTopologyEvidence(check.topologyObservations, source.Ref)
		}
	}
	for _, candidate := range topologyLocationEvidence(doc) {
		if slices.ContainsFunc(observations, func(source preparedSource) bool {
			return source.Ref.materialKey() == candidate.materialKey() &&
				visualLocationIncludes(candidate.Location, source.Ref.Location) &&
				currentVisualRegion(doc, "assets", source.Ref)
		}) {
			continue
		}
		status = incompleteTopologyStatus(status)
		if !slices.Contains(check.Evidence, candidate) {
			check.Evidence = append(check.Evidence, candidate)
		}
	}
	for _, image := range doc.Images {
		if image.Approved && isReportTopology(doc, image) &&
			!slices.ContainsFunc(observations, func(source preparedSource) bool {
				return source.Prompt.RuleID == image.RuleID && source.Ref.materialKey() == doc.materialKey() &&
					source.Ref.Location == image.Location && source.Ref.VisualRegionID == visualRegionID(image)
			}) {
			status = incompleteTopologyStatus(status)
		}
	}
	check.TopologyStatus = status
	return checks
}

// directTopologyObservations 用途 提取视觉阶段保留的完整拓扑观察，供本地规则和续审检查点使用。
// 参数 checks 为同一份报告续审后的单件结果。
// 返回值 具有完整原图观察的引用，不含后续模型对观察的二次摘录。
func directTopologyObservations(checks []Result) []Evidence {
	for _, check := range checks {
		if check.RuleID == "assets" {
			return check.topologyObservations
		}
	}
	return nil
}

// incompleteTopologyStatus 用途为在仅发现定位或另一批准位置仍未观察时更新报告摘要。
// 参数 status 为报告截至当前区域的视觉核验状态。
// 返回值 对应的待核或部分核验摘要，保留已知失败原因。
func incompleteTopologyStatus(status string) string {
	switch status {
	case "":
		return topologyPending
	case topologyObserved:
		return topologyPartial
	default:
		return status
	}
}

// topologyLocationEvidence 用途为生成能打开报告内嵌图的本地位置依据。
// 参数 doc 为解析过媒体关系的实际报告。
// 返回值 最多八处图像段落及存在标记。
func topologyLocationEvidence(doc Document) []Evidence {
	var references []Evidence
	for _, line := range doc.Lines {
		for _, name := range line.TopologyImages {
			if len(references) == TopologyEvidenceLimit {
				return references
			}
			ref := doc.evidenceAt(line.Location+" · 内嵌图像 "+name, "R02 网络拓扑图（内嵌图像）")
			ref.Kind = "image_location"
			references = append(references, ref)
		}
	}
	return references
}

// preserveUnsentTopologies 用途为执行本地规则时也能提供已发现拓扑图的位置。
// 参数 results、docs 为本地规则结果和原件。
// 返回值 无，仅记录本轮本地已知的图像及待核验状态。
func preserveUnsentTopologies(results []Result, docs []Document) {
	var reports []reviewedDocument
	for _, doc := range docs {
		if doc.Kind == report {
			items := attachTopologyReview(doc, []Result{{RuleID: "assets"}}, nil, "")
			reports = append(reports, reviewedDocument{doc: doc, checks: items})
		}
	}
	preserveTopologyReviews(results, reports)
}

// preserveTopologyReviews 用途为在终审中保留系统确认的图像状态、观察与原件位置。
// 参数 results、files 为终审和之前各材料的核对结果。
// 返回值 无，缺少完整图像核验的规则保留待核，其他已证实问题仍显示。
func preserveTopologyReviews(results []Result, files []reviewedDocument) {
	index := slices.IndexFunc(results, func(check Result) bool { return check.RuleID == "assets" })
	if index < 0 {
		return
	}
	result := &results[index]
	var statusLines []string
	var states []string
	for _, file := range files {
		if file.doc.Kind != report {
			continue
		}
		for _, item := range file.checks {
			if item.RuleID != "assets" || item.TopologyStatus == "" {
				continue
			}
			states = append(states, item.TopologyStatus)
			statusLines = append(statusLines, maskPersonalData(file.doc.FileName)+" · "+topologyStatusText(item.TopologyStatus))
			preserveMergedTopology(result, item)
		}
	}
	if len(statusLines) > 0 {
		result.TopologyStatus = topologyOutcome(states)
		result.Message = strings.Join(statusLines, "\n") + "\n" + result.Message
		if result.TopologyStatus != topologyObserved && result.Status != "fail" {
			result.Status = "manual"
		}
	}
}

// AppendLocalTopologyEvidence 用途为给最终资产结论补充本机图像读取状态及原图出处。
// 参数 results 为准备交付的检查结论，docs 为本次读取的材料及本机识别结果。
// 返回值 无，保留已有视觉核验状态和明确发现的问题。
func AppendLocalTopologyEvidence(results []Result, docs []Document) {
	index := slices.IndexFunc(results, func(check Result) bool { return check.RuleID == "assets" })
	if index < 0 {
		return
	}
	check := &results[index]
	var labels, found bool
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		read, located := appendTopologyText(check, doc)
		labels = labels || read
		found = found || located
	}
	allObserved := check.TopologyStatus == topologyObserved && allReportTopologiesObserved(docs, *check)
	clearStaleTopologyNotices(check, docs, allObserved)
	publishTopologyCountFindings(check, docs)
	publishTopologyComparisons(check)
	if check.TopologyStatus == topologyObserved {
		return
	}
	if !found {
		return
	}
	if check.TopologyStatus == "" {
		check.TopologyStatus = topologyPending
	}
	if check.Status != "fail" {
		check.Status = "manual"
	}
	if labels {
		check.Message = topologyLocalOCRSummary + "\n" + check.Message
	} else {
		check.Message = topologyLocalReadSummary + "\n" + check.Message
	}
}

type topologyComparisonKey struct {
	field   string
	subject string
	place   string
	status  string
	message string
}

// publishTopologyComparisons 用途为在发布资产结论时保留逐项的真实图文引文。
// 参数 check 为本轮合并后的资产规则及已经验真的结构化事项。
// 返回值 无。分别保存资产名称和数量核对事项及可追溯的两侧原文。
func publishTopologyComparisons(check *Result) {
	check.TopologyComparisons = nil
	seen := make(map[topologyComparisonKey][][]Evidence)
	for _, finding := range topologyInventoryFindings(check.findings) {
		if (!isTopologyAssetComparisonField(finding.Field) && !isPairedTopologyLocation(finding)) ||
			finding.Subject == "" {
			continue
		}
		comparison := TopologyComparison{Subject: finding.Subject, Field: finding.Field, Message: finding.Text}
		pending := finding.Kind == "pending" || finding.Kind == "compare"
		for _, ref := range finding.Evidence {
			if ref.Kind == "" || topologyImageObservation(ref) || pending && isTopologyOCRHint(ref) {
				comparison.Evidence = appendUniqueTopologyEvidence(comparison.Evidence, ref)
			}
		}
		switch finding.Kind {
		case "checked", "defect", "cross_defect":
			finding.Evidence = comparison.Evidence
			comparison.Evidence = topologyAssetFindingEvidence(finding)
			comparison.Status = "different"
			if finding.Kind == "checked" {
				comparison.Status = "matched"
			}
		case "pending", "compare":
			comparison.Status = "pending"
		}
		if comparison.Status == "" || len(comparison.Evidence) == 0 {
			continue
		}
		key := topologyComparisonKey{finding.Field, finding.Subject, finding.Place, comparison.Status, comparison.Message}
		if slices.ContainsFunc(seen[key], func(prior []Evidence) bool {
			return len(prior) == len(comparison.Evidence) &&
				issueEvidenceMatches(prior, comparison.Evidence, true) &&
				issueEvidenceMatches(comparison.Evidence, prior, true)
		}) {
			continue
		}
		seen[key] = append(seen[key], comparison.Evidence)
		check.TopologyComparisons = append(check.TopologyComparisons, comparison)
		check.Evidence = appendUniqueTopologyEvidence(check.Evidence, comparison.Evidence...)
	}
}

// isPairedTopologyLocation 用途 只把有双边确定性依据的部署位置放进逐设备对照。
// 参数 finding 为设备核验的结构化发现。
// 返回值 有图文部署位置可比较时为真，普通位置待核归入风险卡片。
func isPairedTopologyLocation(finding reviewFinding) bool {
	return finding.Field == topologyAssetLocationField &&
		(finding.Kind == "checked" || finding.Kind == "defect" || finding.Kind == "cross_defect")
}

// topologyInventoryFindings 用途 在逐设备清单中拆开同一张图的未匹配设备提示。
// 参数 findings 为资产规则里经过验收的发现及实际出处。
// 返回值 每个有独立图像出处的设备条目，原待核记录不变。
func topologyInventoryFindings(findings []reviewFinding) []reviewFinding {
	var rows []reviewFinding
	for _, finding := range findings {
		if finding.Field != topologyAssetIdentityField || finding.Kind != "pending" ||
			finding.Subject != "图中未匹配设备" || finding.DiagramAssetName == "" {
			rows = append(rows, finding)
			continue
		}
		start := len(rows)
		for _, label := range strings.Split(finding.DiagramAssetName, "、") {
			if strings.TrimSpace(label) == "" {
				continue
			}
			refs := slices.DeleteFunc(slices.Clone(finding.Evidence), func(ref Evidence) bool {
				return (!topologyImageObservation(ref) && !isTopologyOCRHint(ref)) ||
					!containsTopologyAssetSubject(ref.Quote, label)
			})
			if len(refs) == 0 {
				continue
			}
			row := finding
			row.Subject, row.DiagramAssetName, row.Evidence = label, label, refs
			row.Text = "图中标注「" + label + "」，尚未与 R02 中的设备可靠对应。"
			rows = append(rows, row)
		}
		if len(rows) == start {
			rows = append(rows, finding)
		}
	}
	return rows
}

// allReportTopologiesObserved 用途为核对本批每份报告均有同附件同材料范围的真实图像证据。
// 参数 docs、check 为保留本地图像清单的原报告和合并后的资产结论。
// 返回值 所有报告及其已知拓扑位置均有图像依据时为真。
func allReportTopologiesObserved(docs []Document, check Result) bool {
	seenReport := false
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		seenReport = true
		if !reportTopologyLocationsObserved(doc, check) {
			return false
		}
	}
	return seenReport
}

// reportTopologyLocationsObserved 用途为核对报告已知图像位置，并保留尚未核实的图题和本机识别范围。
// 参数 doc、check 为同批原报告及保留这些图像出处的资产结论。
// 返回值 当前报告中的实际拓扑证据完整时为真。
func reportTopologyLocationsObserved(doc Document, check Result) bool {
	if doc.AttachmentID == "" || slices.ContainsFunc(doc.VisualGaps, func(gap CoverageGap) bool {
		return strings.Contains(gap.Reason, "拓扑")
	}) {
		return false
	}
	var locations []string
	for _, line := range doc.Lines {
		for _, name := range line.TopologyImages {
			locations = append(locations, line.Location+" · 内嵌图像 "+name)
		}
	}
	for _, image := range doc.Images {
		if image.Approved && isReportTopology(doc, image) {
			if !hasApprovedImageEvidence(doc, image, []Result{check}) {
				return false
			}
			locations = append(locations, image.Location)
		}
	}
	for _, text := range doc.LocalTopologyText {
		locations = append(locations, text.Location)
	}
	return len(locations) != 0 && !slices.ContainsFunc(locations, func(location string) bool {
		return location == "" || !hasVisualEvidence(doc, location, "assets", []Result{check})
	})
}

// clearStaleTopologyNotices 用途为移除已有真实图像证据的旧拓扑待核提示。
// 参数 check、docs 为资产审核结论及实际原件，allObserved 表示本批无其他拓扑位置待核。
// 返回值 无。独立数量、差异和仍然缺少图像的事项继续保留。
func clearStaleTopologyNotices(check *Result, docs []Document, allObserved bool) {
	resolved, remaining := make(map[string]bool), make(map[string]bool)
	check.findings = slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		if (finding.Kind != "pending" && finding.Kind != "compare") ||
			(finding.Code != "" && finding.Code != "R02") || !staleTopologyNotice(finding.Text) {
			return false
		}
		key := auditIssueTextKey(finding.Text)
		if topologyNoticeCovered(*check, docs, finding, allObserved) {
			resolved[key] = true
			return true
		}
		remaining[key] = true
		return false
	})
	lines := protectionMessageLines(check.Message)
	retained := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		key := auditIssueTextKey(line)
		return !remaining[key] && (staleTopologyNotice(line) && (allObserved || resolved[key]) ||
			scopedTopologyNoticeObserved(*check, docs, line))
	})
	if len(retained) < len(lines) {
		check.Message = strings.Join(retained, "\n")
	}
}

// scopedTopologyNoticeObserved 用途为按唯一报告和 Word 段落消除已观察图像的旧摘要。
// 参数 check、docs、line 分别为当前资产结论、原件和旧的单条摘要。
// 返回值 摘要仅说明缺图及其通用影响，且目标原图已有当前观察时为真。
func scopedTopologyNoticeObserved(check Result, docs []Document, line string) bool {
	line = issueStatusPrefix.ReplaceAllString(strings.TrimSpace(line), "")
	line = issueNumber.ReplaceAllString(line, "")
	line = issueStatusPrefix.ReplaceAllString(line, "")
	match := scopedAbsentTopologyNotice.FindStringSubmatch(line)
	if len(match) == 0 || containsOne(match[1], []string{
		"不一致", "不符", "冲突", "错误", "缺少", "未", "不清", "待核", "无法", "不能", "另",
	}) || !onlyGenericTopologyReviewTopics(match[3]) {
		return false
	}
	index := slices.IndexFunc(docs, func(doc Document) bool { return doc.Kind == report })
	if index < 0 || slices.ContainsFunc(docs[index+1:], func(doc Document) bool { return doc.Kind == report }) {
		return false
	}
	doc := docs[index]
	location := topologyNoticeFigureLocation(doc, "第 "+match[2]+" 段")
	return location != "" && topologyLocationObserved(doc, doc.evidenceAt(location, ""), check)
}

// onlyGenericTopologyReviewTopics 用途为识别缺图时附带的通用核验范围。
// 参数 text 为待人工核验的项目列表。
// 返回值 仅列常规核验主题，且没有具体问题或特殊范围时为真。
func onlyGenericTopologyReviewTopics(text string) bool {
	topics := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("、及和与", r) })
	return !slices.ContainsFunc(topics, func(topic string) bool {
		return !slices.Contains([]string{
			"业务区", "网络分区", "设备名称", "设备数量", "设备位置", "位置",
			"链路", "互联", "边界", "边界控制点", "定级范围",
		}, comparable(topic))
	})
}

// topologyNoticeFigureLocation 用途为解析旧摘要所指的原图段或紧邻的拓扑图引导段。
// 参数 doc、paragraph 分别为已唯一归属的原件和摘要所指 Word 段落。
// 返回值 唯一内嵌拓扑图的位置，无图、歧义或引导关系不足时为空。
func topologyNoticeFigureLocation(doc Document, paragraph string) string {
	index := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Location == paragraph })
	if index < 0 {
		return ""
	}
	line := doc.Lines[index]
	if len(line.TopologyImages) == 0 && topologyFigureIntro.MatchString(comparable(line.Text)) && index+1 < len(doc.Lines) {
		line = doc.Lines[index+1]
	}
	if len(line.TopologyImages) != 1 || line.Location == "" {
		return ""
	}
	return line.Location + " · 内嵌图像 " + line.TopologyImages[0]
}

// topologyNoticeCovered 用途为核实旧提示指向的具体图像已在本次被证实。
// 参数 check、docs、finding、allObserved 为当前检查、原件、待核事项及本批全部图像的状态。
// 返回值 已有匹配区域的当前图像，或同批全部报告已核图且范围无歧义时为真。
func topologyNoticeCovered(check Result, docs []Document, finding reviewFinding, allObserved bool) bool {
	if len(finding.Evidence) == 0 {
		return allObserved && finding.Place == ""
	}
	exactImage := false
	for _, ref := range finding.Evidence {
		index := slices.IndexFunc(docs, func(doc Document) bool {
			return doc.Kind == report && doc.materialKey() == ref.materialKey()
		})
		if index < 0 {
			return false
		}
		if ref.Kind != "image_location" {
			continue
		}
		doc := docs[index]
		if !topologyLocationObserved(doc, ref, check) {
			return false
		}
		exactImage = true
	}
	return exactImage || allObserved
}

// topologyLocationObserved 用途为核实一个原图位置或其指定版本已取得真实观察。
// 参数 doc、ref、check 为原件、待核图像的位置及最终图像证据。
// 返回值 精准版本已观察，或该原图位置下现有已批准的图像均已有实际观察时为真。
func topologyLocationObserved(doc Document, ref Evidence, check Result) bool {
	checks := []Result{check}
	if ref.VisualRegionID != "" {
		return hasVisualEvidenceMatching(doc, "assets", checks, func(observed Evidence) bool {
			return observed.VisualRegionID == ref.VisualRegionID &&
				visualLocationIncludes(ref.Location, observed.Location) && currentVisualRegion(doc, "assets", observed)
		})
	}
	return hasVisualEvidence(doc, ref.Location, "assets", checks) &&
		!slices.ContainsFunc(doc.Images, func(image Image) bool {
			return image.Approved && isReportTopology(doc, image) && visualLocationIncludes(ref.Location, image.Location) &&
				!hasApprovedImageEvidence(doc, image, checks)
		})
}

// staleTopologyNotice 用途为识别只声称本轮缺少图像依据的通用说明和建议。
// 参数 line 为单条原有审核说明。
// 返回值 精确匹配通用等待措辞时为真，具体图像问题不匹配。
func staleTopologyNotice(line string) bool {
	text := auditIssueTextKey(line)
	text = strings.TrimPrefix(text, "前序审核意见")
	text = strings.TrimPrefix(text, "待核事项")
	text = strings.TrimPrefix(text, "建议")
	switch text {
	case "提供可读拓扑图后逐项核对设备与边界", "提供可读拓扑图后逐项核对资产名称和数量",
		"拓扑图无法核验需人工进行图文对照":
		return true
	default:
		return absentTopologyNotice.MatchString(text)
	}
}

// appendTopologyText 用途为在同一范围和原图出处展示本地转写或明确的未读取原因。
// 参数 check 为最终资产结论，doc 为有本机图像读取结果的定级报告。
// 返回值 是否得到可引用的标签，以及是否记录了原图位置。
func appendTopologyText(check *Result, doc Document) (labels, found bool) {
	for _, item := range doc.LocalTopologyText {
		text := strings.TrimSpace(item.Text)
		if item.Location == "" || text == "" && item.Failure == "" {
			continue
		}
		unverified := !hasVisualEvidence(doc, item.Location, "assets", []Result{*check})
		quote := "R02 网络拓扑图（内嵌图像）已定位。" + item.Failure
		if text != "" {
			quote = "本机 OCR 转写（仅文字）：" + text
			labels = labels || unverified
		}
		ref := doc.evidenceAt(item.Location, boundedEvidenceQuote(quote, 480))
		ref.Kind = "image_location"
		index := slices.IndexFunc(check.Evidence, func(existing Evidence) bool {
			return existing.Kind == ref.Kind && existing.materialKey() == ref.materialKey() &&
				existing.Location == ref.Location
		})
		if index < 0 {
			check.Evidence = append(check.Evidence, ref)
		} else {
			check.Evidence[index] = ref
		}
		found = found || unverified
	}
	return labels, found
}

// topologyStatusLine 用途为识别材料视觉核验状态摘要，避免将其列为独立的报告问题。
// 参数 line 为规则结论中的一行。
// 返回值 由后台记录的逐材料拓扑状态时为真。
func topologyStatusLine(line string) bool {
	if strings.HasPrefix(line, legacyTopologyLocalReadSummary) ||
		strings.HasSuffix(line, " · "+legacyTopologyPendingSummary) ||
		strings.HasSuffix(line, " · "+legacyTopologyPartialSummary) ||
		strings.HasSuffix(line, " · 拓扑图已送检，未取得可读证据，请在原件中核对。") {
		return true
	}
	for _, state := range [...]string{
		topologyPending, topologyObserved, topologyPartial, topologyUnreadable, topologyFailed,
	} {
		if strings.HasSuffix(line, " · "+topologyStatusText(state)) {
			return true
		}
	}
	return false
}

// topologyStatusText 用途为把后台实际执行状态转换为可追溯的审核提示。
// 参数 status 为报告拓扑图的已知核验状态。
// 返回值 对应该次实际处理状态的说明。
func topologyStatusText(status string) string {
	switch status {
	case topologyPending:
		return "拓扑图已定位，尚待核验图中资产名称和数量。"
	case topologyObserved:
		return "拓扑图已送检并取得可引用的图像观察。"
	case topologyPartial:
		return "拓扑图已送检，图像仅局部可读，尚需结合原图与正文核对资产名称和数量。"
	case topologyUnreadable:
		return "拓扑图已送检，尚未取得可核对资产名称和数量的图像证据。"
	default:
		return "拓扑图核验请求失败，请查看图像核验记录或在原件中核对。"
	}
}
