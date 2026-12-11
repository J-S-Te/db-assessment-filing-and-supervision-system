package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

// sharedSemanticCore 用途 从多个已剪枝包共同读取的本对象原文中选择精简背景。
// 参数 jobs、owner 为分包结果及对象标识。
// 返回值 按原始顺序排列的脱敏短段，不提供可被误用的证据 ID。
func sharedSemanticCore(jobs []semanticJob, owner string) []string {
	if owner == "" {
		return nil
	}
	var ordered []preparedSource
	counts := make(map[string]int)
	for _, job := range jobs {
		if len(job.checks) == 0 {
			continue
		}
		seen := make(map[string]bool)
		for _, source := range job.sources {
			p := source.Prompt
			if p.Metadata == nil || p.Metadata.ObjectID != owner || p.ID == "" ||
				p.Text == "" || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			if counts[p.ID] == 0 {
				ordered = append(ordered, source)
			}
			counts[p.ID]++
		}
	}
	var core []string
	budget := 480
	for _, src := range ordered {
		if counts[src.Prompt.ID] < 2 || slices.Contains(core, src.Prompt.Text) {
			continue
		}
		size := len([]rune(src.Prompt.Text))
		if size > budget {
			continue
		}
		core = append(core, src.Prompt.Text)
		budget -= size
	}
	return core
}

// semanticReportDependency 用途 确定某个待审原子项可读取的报告章节。
// 参数 spec、src、sources 为计划项、原文出处和同包可用出处。
// 返回值 该章是本项直接证据或明确的联读依赖时为真。
func semanticReportDependency(spec checkpointRegistration, src preparedSource, sources []preparedSource) bool {
	if isTopologyOCRHint(src.Ref) {
		return spec.CheckpointID == topologyOCRCheck
	}
	section := src.Prompt.Metadata.SectionCode
	if spec.Bundle == bundleD {
		// 两条等级论证和最终结论必须同包完整联读。
		return slices.Contains(checkpointBundleReportSections[bundleD], section)
	}
	if semanticTargetSource(spec, src, sources) || semanticCrossSectionSource(spec, src) {
		return true
	}
	switch spec.CheckpointID {
	case "report_system_name":
		return section == "COVER" || section == "R14"
	case "report_duty_consistency":
		return section == "R01"
	case "filing_report_data_pair":
		return section == "R04" || section == "R06"
	default:
		return false
	}
}

const filingBusinessSummaryCheckpoint = "filing_business_description"

// pairedSemanticBusinessSummary 用途 确认本轮能联读同一定级对象的备案表与报告。
// 参数 spec、job 为检查点和已经按对象划分的语义任务。
// 返回值 双边业务摘要检查成立时为真。
func pairedSemanticBusinessSummary(spec checkpointRegistration, job semanticJob) bool {
	return spec.CheckpointID == filingBusinessSummaryCheckpoint &&
		len(job.docs) == 2 && job.docs[0].Kind == form && job.docs[1].Kind == report
}

// semanticBusinessSummarySource 用途 区分报告的业务信息、系统服务正文及其章节标题。
// 参数 src 为服务端定位的同对象来源。
// 返回值 来源是 R06 或 R10 的非空正文时为真。
func semanticBusinessSummarySource(src preparedSource) bool {
	meta := src.Prompt.Metadata
	text := strings.TrimSpace(src.Prompt.Text)
	return meta != nil && meta.DocType == report &&
		(meta.SectionCode == "R06" || meta.SectionCode == "R10") &&
		src.Ref.Kind == "" && text != "" && semanticReportHeading(text) == "" &&
		!causalExampleText.MatchString(text)
}

var semanticScaleQuantity = regexp.MustCompile(`(?i)[0-9０-９]+(?:\.[0-9０-９]+)?\s*(?:万条|万件|万笔|条|GB|TB|MB|人次|笔|件)`)

// semanticCrossSectionSource 用途 选出三个检查点可用的跨章节原件事实。
// 参数 spec、src 为当前检查点和原件片段。
// 返回值 同一报告相关章节含实际规模、流转或存储部署描述时为真。
func semanticCrossSectionSource(spec checkpointRegistration, src preparedSource) bool {
	meta := src.Prompt.Metadata
	if meta == nil || meta.DocType != report || src.Ref.Kind != "" {
		return false
	}
	text := src.Prompt.Text
	switch spec.CheckpointID {
	case filingBusinessSummaryCheckpoint:
		return semanticBusinessSummarySource(src)
	case dataCallFlowField:
		return meta.SectionCode == "R04" && (meta.SubsectionCode == "R04-06" ||
			containsOne(text, []string{"流转", "交换", "共享", "交互", "调用", "调取"}))
	case "business_impact_subject":
		return (meta.SectionCode == "R07" || meta.SectionCode == "R08") && semanticImpactStatement(text)
	case "service_impact_subject":
		return (meta.SectionCode == "R11" || meta.SectionCode == "R12") && semanticImpactStatement(text)
	case "report_data_system_scope":
		return (meta.SectionCode == "R04" || meta.SectionCode == "R01" || meta.SectionCode == "R05") &&
			containsOne(text, []string{"本系统", "该系统", "业务数据", "承载的数据"}) &&
			containsOne(text, []string{"承载", "处理", "归属", "产生", "数据包括", "数据包含", "数据流转"})
	case "report_data_responsibility":
		return (meta.SectionCode == "R04" || meta.SectionCode == "R01" || meta.SectionCode == "R05") &&
			containsOne(text, []string{"数据安全", "数据管理", "数据保护", "数据处理"}) &&
			containsOne(text, []string{"负责", "职责", "承担", "责任部门", "主管"})
	case "report_support_system_levels":
		return (meta.SectionCode == "R01" || meta.SectionCode == "R02" || meta.SectionCode == "R03") &&
			supportRoleClaim(text)
	case "report_business_scale":
		return meta.SectionCode == "R06" && semanticScaleQuantity.MatchString(text)
	case "report_system_data_call":
		return meta.SectionCode == "R04" && containsOne(text,
			[]string{"数据流转", "数据调用", "数据交换", "数据交互", "数据共享", "数据接口"})
	case "report_business_data_volume":
		return (meta.SectionCode == "R04" || meta.SectionCode == "R06") && reportDataVolumeClause(text) != ""
	case "report_data_storage_location":
		return meta.SectionCode == "R04" && reportStorageClause(text) != "" ||
			meta.SectionCode == "R02" && (containsOne(text, []string{"数据库", "存储"}) &&
				containsOne(text, []string{"部署", "存放", "位于"}) || strings.Contains(text, "部署在") &&
				containsOne(text, []string{"云平台", "数据中心", "机房"}))
	default:
		return false
	}
}

// semanticLinkedProofRequired 用途 标识必须有明确范围或论证原句的语义检查点。
// 参数 checkpoint 为当前检查点标识。
// 返回值 需要相关原句支持通过回执时为真。
func semanticLinkedProofRequired(checkpoint string) bool {
	return checkpoint == "business_impact_subject" || checkpoint == "service_impact_subject" ||
		checkpoint == "report_data_system_scope"
}

// semanticImpactStatement 用途 识别同时说明侵害对象和后果的原文。
// 参数 text 为同一报告的实际影响论证。
// 返回值 包含客体与影响陈述时为真，章节名和模板说明不成立。
func semanticImpactStatement(text string) bool {
	// 具体侵害论证可以用“如果”说明失效情形，仍须指向实际客体及后果。
	return !containsOne(text, []string{"样例", "示例", "填写说明", "填表说明", "模板", "□", "☐"}) &&
		containsOne(text, []string{"公民", "法人", "合法权益", "社会秩序", "公共利益", "国家安全"}) &&
		containsOne(text, []string{"侵害", "损害", "影响", "后果", "造成", "导致", "危害"})
}

// semanticTargetSource 用途 允许同份报告的目标小节和父章节正文，缺少目标小节时采用整章。
// 参数 spec、src、sources 为预期检查点、目标出处和一轮同对象可用来源。
// 返回值 出处属于本检查点的报告证据范围时为真。
func semanticTargetSource(spec checkpointRegistration, src preparedSource, sources []preparedSource) bool {
	meta := src.Prompt.Metadata
	if meta == nil || meta.DocType != report || meta.SectionCode == "" ||
		!strings.HasPrefix(spec.ReportCheck, meta.SectionCode) {
		return false
	}
	if meta.SubsectionCode == "" || meta.SubsectionCode == spec.ReportCheck ||
		!strings.Contains(spec.ReportCheck, "-") {
		return true
	}
	return !slices.ContainsFunc(sources, func(other preparedSource) bool {
		return other.Prompt.Metadata != nil && other.Prompt.Metadata.SubsectionCode == spec.ReportCheck &&
			other.Ref.materialKey() == src.Ref.materialKey()
	})
}

// semanticFormDependency 用途 选择实际待审检查点依赖的备案表范围。
// 参数 spec、section 为计划项和原文题签编号。
// 返回值 备案表章节承担该项取证职责时为真。
func semanticFormDependency(spec checkpointRegistration, section string) bool {
	switch spec.CheckpointID {
	case "filing_cover_seal":
		return section == "COVER"
	case unitLeadResponsibilityField, "filing_industry_identity":
		return section == "F01"
	case filingBusinessSummaryCheckpoint, "filing_interconnection_consistency":
		return section == "F02"
	case "form_report_technology_usage":
		return section == "F02" || section == "F04"
	case "filing_report_data_pair", dataCallFlowField, "report_data_exchange":
		return section == "F06"
	}
	switch spec.Trigger {
	case onBigDataUser, onCloudCustomer:
		return section == "F04"
	case onForm, onPairedObject, onBoundUnit:
		return slices.Contains(semanticFormSections[spec.Bundle], section)
	default:
		return false
	}
}

// compactSemanticSources 用途 只保留本包待审职责的原件，且收窄独立表一字段的取证行。
// 参数 sources、job 为分包前完整脱敏原文及本轮实际计划。
// 返回值 可直接用于送审及同一轮回执核验的来源集。
func compactSemanticSources(sources []preparedSource, job semanticJob) []preparedSource {
	var kept []preparedSource
	lead := make(map[materialKey]map[string]bool)
	if slices.ContainsFunc(job.checks, func(spec checkpointRegistration) bool {
		return spec.CheckpointID == unitLeadResponsibilityField
	}) {
		for _, doc := range job.docs {
			if doc.Kind == form {
				lead[doc.materialKey()] = semanticUnitLeadLocations(doc)
			}
		}
	}
	for _, src := range sources {
		meta := src.Prompt.Metadata
		if meta == nil || meta.SectionCode == "INSTRUCTIONS" {
			continue
		}
		if slices.ContainsFunc(job.checks, func(spec checkpointRegistration) bool {
			if meta.DocType == report {
				if spec.CheckpointID == filingBusinessSummaryCheckpoint {
					return pairedSemanticBusinessSummary(spec, job) && semanticBusinessSummarySource(src)
				}
				return semanticReportDependency(spec, src, sources)
			}
			if meta.DocType != form || !semanticFormDependency(spec, meta.SectionCode) {
				return false
			}
			return spec.CheckpointID != unitLeadResponsibilityField || lead[src.Ref.materialKey()][src.Ref.Location]
		}) {
			kept = append(kept, src)
		}
	}
	return kept
}

// semanticUnitLeadLocations 用途 选中表一 06 实体行和对应的负责人职务、分管说明。
// 参数 doc 为备案表的物理原件。
// 返回值 同一栏位所有可用段落位置，普通文本仅使用已识别的行。
func semanticUnitLeadLocations(doc Document) map[string]bool {
	locations := make(map[string]bool)
	for _, table := range filingSubcheckTables(doc, 1) {
		for _, row := range table.rows {
			cells := filingLabeledCells(row.Cells, "06", []string{"单位负责人"})
			if len(cells) == 0 {
				continue
			}
			for _, cell := range cells {
				for i := max(0, cell.Line); i < min(cell.End, len(doc.Lines)); i++ {
					locations[doc.Lines[i].Location] = true
				}
			}
		}
	}
	if len(locations) != 0 {
		return locations
	}
	sections := semanticSectionCodes(doc)
	for i, line := range doc.Lines {
		if sections[i] == "F01" && strings.HasPrefix(strings.TrimPrefix(comparable(line.Text), "06"), "单位负责人") {
			locations[line.Location] = true
		}
	}
	return locations
}

// compactReportInstructions 用途 按实际声明的 R 编号只注入对应规则条文一次。
// 参数 checks 为已过滤本机结清项的章节包待审清单。
// 返回值 本包适用的条文；共享条文只出现一次。
func compactReportInstructions(checks []checkpointRegistration) string {
	var selected []string
	for _, line := range strings.Split(classificationReportReviewPrompt, "\n") {
		code, _, _ := strings.Cut(line, " ")
		if len(code) < 3 || code[0] != 'R' || code[1] < '0' || code[1] > '9' || code[2] < '0' || code[2] > '9' {
			continue
		}
		if len(code) != 3 && (len(code) != 6 || code[3] != '-' ||
			code[4] < '0' || code[4] > '9' || code[5] < '0' || code[5] > '9') {
			continue
		}
		for _, spec := range checks {
			if spec.ReportCheck == code || len(code) == 3 && strings.HasPrefix(spec.ReportCheck, code+"-") {
				if !slices.Contains(selected, line) {
					selected = append(selected, line)
				}
				break
			}
		}
	}
	if len(selected) == 0 {
		return ""
	}
	return "\n" + strings.Join(selected, "\n")
}

// compactSemanticWireSources 用途 只编码模型取证所需的来源属性，物理回跳信息留在本机索引。
// 参数 sources 为本轮供应的已脱敏真实原文。
// 返回值 精简的来源列表，sourceId 与服务端证据索引完全一致。
func compactSemanticWireSources(sources []preparedSource, includeRead bool) []semanticPromptSource {
	out := make([]semanticPromptSource, 0, len(sources))
	for _, src := range sources {
		p := src.Prompt
		item := semanticPromptSource{
			ID: p.ID, Text: p.Text, Metadata: p.Metadata, Kind: p.Kind, RuleID: p.RuleID,
			Structure: p.Structure, Matrix: p.Matrix, DataSection: p.DataSection, AssetContext: p.AssetContext,
			BusinessSection: p.BusinessSection, ProtectionContext: p.ProtectionContext,
			CertificateTechnology: p.CertificateTechnology,
		}
		if includeRead {
			item.FileName, item.Location = p.File, p.Location
		}
		out = append(out, item)
	}
	return out
}

type semanticPromptSource struct {
	ID                    string          `json:"sourceId"`
	Text                  string          `json:"text,omitempty"`
	Metadata              *sourceMetadata `json:"metadata"`
	Kind                  string          `json:"kind,omitempty"`
	RuleID                string          `json:"ruleId,omitempty"`
	Structure             *wordLocation   `json:"wordStructure,omitempty"`
	Matrix                *matrixCell     `json:"matrixCell,omitempty"`
	AssetContext          bool            `json:"assetContext,omitempty"`
	DataSection           string          `json:"dataSection,omitempty"`
	BusinessSection       string          `json:"businessSection,omitempty"`
	ProtectionContext     bool            `json:"protectionContext,omitempty"`
	CertificateTechnology string          `json:"certificateImageFor,omitempty"`
	FileName              string          `json:"fileName,omitempty"`
	Location              string          `json:"location,omitempty"`
}
