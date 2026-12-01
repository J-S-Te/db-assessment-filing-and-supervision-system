package filingaudit

import (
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

const topologyLocalReadSummary = "拓扑图已定位，原图证据列出本机文字读取情况，设备连线和边界仍待图文核验。"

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
	}
	for _, candidate := range topologyLocationEvidence(doc) {
		if slices.ContainsFunc(observations, func(source preparedSource) bool {
			return source.Ref.materialKey() == candidate.materialKey() &&
				strings.HasPrefix(source.Ref.Location, candidate.Location+" · ")
		}) {
			continue
		}
		switch status {
		case "":
			status = topologyPending
		case topologyObserved:
			status = topologyPartial
		}
		if !slices.Contains(check.Evidence, candidate) {
			check.Evidence = append(check.Evidence, candidate)
		}
	}
	check.TopologyStatus = status
	return checks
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
		for _, item := range file.checks {
			if item.RuleID != "assets" || item.TopologyStatus == "" {
				continue
			}
			states = append(states, item.TopologyStatus)
			statusLines = append(statusLines, maskPersonalData(file.doc.FileName)+" · "+topologyStatusText(item.TopologyStatus))
			for _, ref := range item.Evidence {
				if (ref.Kind == "image" || ref.Kind == "image_location") && !slices.Contains(result.Evidence, ref) {
					result.Evidence = append(result.Evidence, ref)
				}
			}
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
	if !found || check.TopologyStatus == topologyObserved {
		return
	}
	if check.TopologyStatus == "" {
		check.TopologyStatus = topologyPending
	}
	if check.Status != "fail" {
		check.Status = "manual"
	}
	if labels {
		check.Message = "已在本机识别拓扑图中的文字标签，设备连线和边界仍待图文核验。\n" + check.Message
	} else {
		check.Message = topologyLocalReadSummary + "\n" + check.Message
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
		quote := "R02 网络拓扑图（内嵌图像）已定位。" + item.Failure
		if text != "" {
			quote = "本机 OCR 转写（仅文字）：" + text
			labels = true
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
		found = true
	}
	return labels, found
}

// topologyStatusText 用途为把后台实际执行状态转换为可追溯的审核提示。
// 参数 status 为报告拓扑图的已知核验状态。
// 返回值 对应该次实际处理状态的说明。
func topologyStatusText(status string) string {
	switch status {
	case topologyPending:
		return "拓扑图已定位，待送检，请核对当前附件版本的批准区域和裁切配置。"
	case topologyObserved:
		return "拓扑图已送检并取得可引用的图像观察。"
	case topologyPartial:
		return "拓扑图已送检，部分内容可读，未读清的节点、连线或边界需人工图文对照。"
	case topologyUnreadable:
		return "拓扑图已送检，未取得可读证据，请在原件中核对。"
	default:
		return "拓扑图核验请求失败，请查看图像核验记录或在原件中核对。"
	}
}
