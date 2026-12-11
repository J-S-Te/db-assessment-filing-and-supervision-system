package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	form   = "filing_form"
	report = "classification_report"
)

// Document 是备案附件或其归档成员中已读取的正文。
type Document struct {
	SealObservations  []SealObservation `json:"sealObservations,omitempty"`
	AttachmentID      string
	FileName          string
	Kind              string
	ScopeID           string `json:"scopeId,omitempty"`
	Lines             []Line
	Images            []Image
	TargetImages      []Image        `json:"-"`
	LocalTopologyText []TopologyText `json:"-"`
	VisualGaps        []CoverageGap  `json:"-"`
	UnreadableReason  string         `json:",omitempty"`
	// proof 由请求内来源共享，缓存同一材料快照的分节结果；不参与序列化和指纹。
	proof *proofSections
	// objectID 仅在协议级对象作用域开启时携带本材料的定级对象标识，不进入 JSON/检查点。
	objectID string
}

// TopologyText 保存本机图像读取结果及其原件位置。
type TopologyText struct {
	Location string
	Text     string
	Failure  string
}

// Line 指向原件的物理页、文档段落或表格行。
type Line struct {
	Location              string
	PDFAnchor             PDFEvidenceAnchor `json:"pdfAnchor,omitzero"`
	Text                  string
	Matrix                *matrixCell
	FormRow               *filingFormRow
	TopologyImages        []string      `json:",omitempty"`
	WordImages            []string      `json:"-"`
	Structure             *wordLocation `json:",omitempty"`
	CertificateTechnology string        `json:",omitempty"`
	CertificateSlot       string        `json:",omitempty"`
	CertificateImages     []string      `json:",omitempty"`
}

// Unit 是业务名录中的在册责任单位。
type Unit struct {
	Name, Code, District          string
	DirectoryUnbound              bool   `json:"directoryUnbound,omitempty"`
	DirectoryAuthorityFingerprint string `json:"directoryAuthorityFingerprint,omitempty"`
}

// directoryName 用途 只返回已绑定的审核名录名称。
// 参数 无，接收者为当前办件的单位上下文。
// 返回值 已绑定名称；只有案卷登记名称时为空。
func (u Unit) directoryName() string {
	if u.DirectoryUnbound {
		return ""
	}
	return u.Name
}

// Evidence 返回可打开原件的定位和实际命中的文字。
type Evidence struct {
	AttachmentID string `json:"attachmentId"`
	FileName     string `json:"fileName"`
	ScopeID      string `json:"scopeId,omitempty"`
	Location     string `json:"location"`
	Quote        string `json:"quote"`
	Kind         string `json:"kind,omitempty"`
	// VisualRegionID 是已批准裁切图像的内容摘要。
	VisualRegionID     string             `json:"visualRegionId,omitempty"`
	WordAnchor         WordEvidenceAnchor `json:"wordAnchor,omitzero"`
	PDFAnchor          PDFEvidenceAnchor  `json:"pdfAnchor,omitzero"`
	VerificationStatus string             `json:"verificationStatus,omitempty"`
	HighlightSnippet   string             `json:"highlightSnippet,omitempty"`
	PreviewText        string             `json:"previewText,omitempty"`
	AnchorRole         string             `json:"anchorRole,omitempty"`
}

// WordEvidenceAnchor 保留 Word 原件段落、展开后的业务格位和未展开的原始单元格。
type WordEvidenceAnchor struct {
	Paragraph  int `json:"paragraph"`
	Table      int `json:"table,omitempty"`
	Row        int `json:"row,omitempty"`
	Column     int `json:"column,omitempty"`
	TableIndex int `json:"tableIndex,omitempty"`
	RawRow     int `json:"rawRow,omitempty"`
	RawCol     int `json:"rawCol,omitempty"`
}

// PDFEvidenceAnchor 是同版本原件的物理页和 PDF 用户坐标矩形。
type PDFEvidenceAnchor struct {
	Page       int                         `json:"page"`
	BBox       [4]float64                  `json:"bbox"`
	Normalized PDFNormalizedEvidenceAnchor `json:"normalized,omitzero"`
}

// PDFNormalizedEvidenceAnchor 使用左上角为原点，按页宽高归一为 [ymin,xmin,ymax,xmax]。
type PDFNormalizedEvidenceAnchor struct {
	Page int        `json:"page_num"`
	BBox [4]float64 `json:"bbox"`
}

type materialKey struct {
	attachmentID string
	fileName     string
	scopeID      string
}

// materialKey 用途为区分同一附件中的归档成员或合订材料。
// 参数 无。
// 返回值 当前材料的完整归属。
func (doc Document) materialKey() materialKey {
	return materialKey{doc.AttachmentID, doc.FileName, doc.ScopeID}
}

// materialKey 用途为识别出处所属的材料范围。
// 参数 无。
// 返回值 证据的完整材料归属。
func (ref Evidence) materialKey() materialKey {
	return materialKey{ref.AttachmentID, ref.FileName, ref.ScopeID}
}

// separateMaterialSources 用途为核实双边引文来自两个可区分的材料。
// 参数 first、second 分别为参与比较的两条原件证据。
// 返回值 两处物理来源不同，或同一原件的两个明确范围不同时为真。
func separateMaterialSources(first, second Evidence) bool {
	if first.AttachmentID != second.AttachmentID || first.FileName != second.FileName {
		return true
	}
	return first.ScopeID != "" && second.ScopeID != "" && first.ScopeID != second.ScopeID
}

// evidenceAt 用途为给原件位置附上其材料范围。
// 参数 location 和 quote 分别为原始定位与可核对的引文。
// 返回值 可在原附件中复查的材料证据。
func (doc Document) evidenceAt(location, quote string) Evidence {
	return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		ScopeID: doc.ScopeID, Location: location, Quote: quote}
}

// redactEvidence 用途 对公开发现中的文件名、位置或引文应用现行个人号码脱敏。
// 参数 ref 为已收集的实际原件依据。
// 返回值 保留材料身份、结构锚点和裁切标识的公开依据。
func redactEvidence(ref Evidence) Evidence {
	ref.FileName = maskPersonalData(ref.FileName)
	ref.Location = maskPersonalData(ref.Location)
	ref.Quote = maskPersonalData(ref.Quote)
	ref.HighlightSnippet = maskPersonalData(ref.HighlightSnippet)
	ref.PreviewText = maskPersonalData(ref.PreviewText)
	return ref
}

// Result 保存一条规则的独立结论、理由和出处。
type Result struct {
	structuredOnly      bool
	RuleID              string               `json:"ruleId"`
	Status              string               `json:"status"`
	Message             string               `json:"message"`
	Evidence            []Evidence           `json:"evidence,omitempty"`
	CheckKeys           []string             `json:"checkKeys,omitempty"`
	SingleMaterial      bool                 `json:"singleMaterial,omitempty"`
	CrossMaterial       bool                 `json:"crossMaterial,omitempty"`
	TopologyStatus      string               `json:"topologyStatus,omitempty"`
	TopologyComparisons []TopologyComparison `json:"topologyComparisons,omitempty"`
	Industry            *FilingIndustry      `json:"industry,omitempty"`
	// Issues 保存已发布的规则级问题快照，使历史批次无需重跑模型即可复核。
	Issues               []Issue `json:"issues,omitempty"`
	findings             []reviewFinding
	visualRefocus        topologyRefocusState
	topologyObservations []Evidence
}

// TopologyComparison 保存同一设备的一项图文比对与独立可定位的引文。
type TopologyComparison struct {
	Field    string     `json:"field,omitempty"`
	Subject  string     `json:"subject"`
	Status   string     `json:"status"`
	Message  string     `json:"message"`
	Evidence []Evidence `json:"evidence"`
}

var headingPrefix = regexp.MustCompile(`^(?:[（(][一二三四五六七八九十0-9]+[）)]|[0-9一二三四五六七八九十]+[、.)．]|[0-9]{2}[\t 　]+)\s*`)

var labels = map[string][]string{
	"object":                       {"定级对象编号", "对象编号"},
	"current_count":                {"本次备案的定级对象数量", "本次备案定级对象数量", "本次定级对象数量"},
	"total_count":                  {"定级对象总数", "定级对象总数（含本次备案）", "定级对象总数(含本次备案)"},
	"unit":                         {"单位名称", "定级单位名称", "运营使用单位名称", "备案单位名称"},
	"system":                       {"系统名称", "定级对象名称", "网络名称"},
	"district_code":                {"行政区划代码", "行政区划码"},
	"relation":                     {"隶属关系", "单位隶属关系"},
	"credit":                       {"统一社会信用代码", "单位统一社会信用代码", "社会信用代码"},
	"classification_date":          {"定级时间", "定级日期"},
	"commission_date":              {"投入运行时间", "投入运行日期", "上线时间", "何时投入运行使用"},
	"form_filled_date":             {"填表日期", "填表时间"},
	"seal":                         {"用章状态", "盖章状态", "盖章核验结果", "用章核验结果"},
	"person":                       {"主管人员", "直接负责的主管人员", "负责人姓名"},
	"level":                        {"安全保护等级", "定级对象安全保护等级", "网络安全保护等级", "系统定级级别", "保护等级"},
	"business_level":               {"业务保护等级", "业务信息安全保护等级", "业务信息保护等级"},
	"system_level":                 {"系统保护等级", "系统服务安全保护等级", "系统服务保护等级"},
	"object_business":              {"业务信息侵害客体论证", "业务信息受到破坏时所侵害客体的确定"},
	"object_system":                {"系统服务侵害客体论证", "系统服务受到破坏时所侵害客体的确定"},
	"assets":                       {"资产清单", "资产列表", "平台构成"},
	"topology":                     {"拓扑节点", "拓扑资产", "网络拓扑资产", "网络结构拓扑图", "网络拓扑图"},
	"network":                      {"网络性质"},
	"boundary":                     {"网络边界", "网络边界描述"},
	"business":                     {"承载业务", "业务描述", "定级对象描述", "定级对象情况"},
	"new_tech":                     {"新技术新应用", "新技术新应用场景"},
	"data":                         {"承载数据", "数据类别", "数据类型"},
	"sharing":                      {"是否单位间数据流转", "是否存在单位间数据流转", "单位间数据流转"},
	"recipient":                    {"数据流转对象", "单位间数据流转对象"},
	filingInternalFlowField:        {"本单位内部数据流转", "单位间数据流转", "与本单位内部主体的数据流转"},
	filingExternalInteractionField: {"与其他数据处理者的交互情况", "与外部数据处理者交互", "是否与外部数据处理者交互"},
	"responsible":                  {"责任主体", "网络安全保护责任主体"},
	"maintenance":                  {"运维主体", "运行维护主体"},
	"cloud":                        {"云计算场景", "是否采用云计算", "采用云计算", "是否采用云计算技术", "是否采用云计算场景"},
	"bigdata":                      {"大数据场景", "是否采用大数据", "采用大数据", "是否采用大数据技术", "是否采用大数据场景"},
	"cloud_name":                   {"云平台名称", "云服务平台名称"},
	"cloud_proof":                  {"云平台的备案证明", "云平台备案证明"},
	"bigdata_proof":                {"大数据平台的备案证明", "大数据平台备案证明"},
	"bigdata_name":                 {"大数据平台名称", "大数据系统名称"},
}

type value struct {
	text   string
	source Evidence
}

type entries map[string]map[string][]value

// collect 用途 为当前材料建立只包含已填写字段的索引。
// 参数 docs 为按附件和原件位置排序的材料正文。
// 返回值 按材料类别及字段分组的原文值。
func collect(docs []Document) entries {
	result := make(entries)
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		group := result[doc.Kind]
		if group == nil {
			group = make(map[string][]value)
			result[doc.Kind] = group
		}
		var structured map[string][]value
		if doc.Kind == form {
			structured = filingObjectFields(doc)
			if dates, known := filingStructuredCommissionDates(doc); known {
				structured["commission_date"] = dates
			}
			// 表二 01 的实填名称只在结构化行里，普通段落没有“系统名称”标签。
			if names, known := filingTableTwoNames(doc); known {
				structured["system"] = append(structured["system"], names...)
			}
			for field, values := range structured {
				group[field] = append(group[field], values...)
			}
		} else {
			group["system"] = append(group["system"], reportConclusionNames(doc)...)
		}
		for i, line := range doc.Lines {
			if doc.Kind == form && templateInstructionText(fieldText(line.Text)) {
				continue
			}
			lookahead := 1
			if doc.Kind == form {
				// 旧版 Word 备案表的标签与取值分段，允许跳过空行与版式标记。
				lookahead = 3
			}
			key, text, quote := fieldAtLookahead(doc.Lines, i, auditFieldLabels, lookahead)
			if _, found := structured[key]; found || key == "" || strings.TrimSpace(text) == "" ||
				(key != "relation" && !filled(text)) {
				continue
			}
			e := doc.evidenceAt(line.Location, evidenceQuote(quote))
			group[key] = append(group[key], value{strings.TrimSpace(text), e})
		}
	}
	return result
}

var auditFieldLabels = func() map[string]string {
	fields := make(map[string]string)
	for key, names := range labels {
		for _, name := range names {
			fields[name] = key
		}
	}
	return fields
}()

// fieldAt 用途 识别带分隔符的字段和表格内分开的标签和值。
// 参数 lines、i 为原文和行位置，fields 为支持的标签。
// 返回值 字段标识、值和带上下文的原文引证。
func fieldAt(lines []Line, i int, fields map[string]string) (string, string, string) {
	return fieldAtLookahead(lines, i, fields, 1)
}

// fieldAtLookahead 用途 识别字段标签，并在限定行数内寻找分离填写的取值。
// 参数 lines、i 为原文和行位置，fields 为支持的标签，lookahead 为向后查找行数。
// 返回值 字段标识、值和带上下文的原文引证。
func fieldAtLookahead(lines []Line, i int, fields map[string]string, lookahead int) (string, string, string) {
	text := fieldText(lines[i].Text)
	field := headingPrefix.ReplaceAllString(text, "")
	if label := filingAffiliationLabel.FindString(field); label != "" && fields["隶属关系"] == "relation" {
		value, quote, _ := filingAffiliationAt(lines, i, text, field[len(label):])
		return "relation", value, quote
	}
	if !filled(field) {
		return "", "", ""
	}
	for _, label := range []*regexp.Regexp{filingFormFieldLabel, filingTechnologyLabel} {
		if match := label.FindStringSubmatch(field); match != nil && fields[match[1]] != "" {
			field = match[1] + "：" + field[len(match[0]):]
			break
		}
	}
	separator := strings.IndexAny(field, "：:\t")
	if separator < 0 {
		separator = strings.Index(field, "  ")
	}
	if separator >= 0 {
		key := fields[strings.TrimSpace(field[:separator])]
		width := 1
		if strings.HasPrefix(field[separator:], "：") {
			width = len("：")
		}
		raw := strings.TrimSpace(field[separator+width:])
		if key != "" && raw != "" {
			return key, raw, text
		}
		field = field[:separator]
	}
	key := fields[strings.TrimSpace(field)]
	if key == "" {
		return "", "", ""
	}
	// 旧版 Word 的标签与取值之间可能夹着空行或版式标记；其他材料只看紧邻一行。
	for offset := 1; offset <= lookahead && i+offset < len(lines); offset++ {
		next := fieldText(lines[i+offset].Text)
		if !filled(next) {
			continue
		}
		nextLabel, _, _ := strings.Cut(headingPrefix.ReplaceAllString(next, ""), "：")
		if fields[nextLabel] != "" || fields[strings.SplitN(next, ":", 2)[0]] != "" ||
			filingFormFieldLabel.MatchString(next) || filingAffiliationLabel.MatchString(next) ||
			filingTechnologyLabel.MatchString(next) || (key == "district_code" && filingCodeNextHeading.MatchString(next)) ||
			strings.HasPrefix(next, "表") || (offset > 1 && len([]rune(next)) > 40) {
			return "", "", ""
		}
		return key, next, text + " " + next
	}
	return "", "", ""
}

// fieldText 用途 从原件文字剥离可选的格式证据后缀。
// 参数 text 为材料原文。
// 返回值 不带版式说明的实填文字。
func fieldText(text string) string {
	for _, marker := range []string{"〔Word 符号 ", "〔合并单元格 ", "〔单元格底纹 "} {
		if before, _, ok := strings.Cut(text, marker); ok {
			text = before
		}
	}
	return strings.TrimSpace(text)
}

// filled 过滤空白、模板占位和说明段落。
// 参数 text 为原始标签、值或候选段落。
// 返回值 有值得核对的正文时为真。
func filled(text string) bool {
	value := strings.ToUpper(strings.Trim(text, " \t　_—-□【】"))
	return value != "" && !strings.Contains(value, "XXX") &&
		!strings.HasPrefix(value, "填写说明") && !strings.HasPrefix(value, "请填写") &&
		!strings.HasPrefix(value, "请选择") && !strings.HasPrefix(value, "示例")
}

// evidenceQuote 限制展示原文长度并隐去完整身份证号码。
// 参数 text 为从原件获取的真实文本。
// 返回值 可展示的有界证据摘录。
func evidenceQuote(text string) string {
	return boundedEvidenceQuote(text, 240)
}

// boundedEvidenceQuote 用途为给不同的证据来源应用相同的脱敏和长度限制。
// 参数 text 为证据来源的文字，limit 为允许显示的最大字符数。
// 返回值 已脱敏的证据摘录，超出限制时追加省略号。
func boundedEvidenceQuote(text string, limit int) string {
	text = maskPersonalData(text)
	characters := []rune(strings.Join(strings.Fields(text), " "))
	if len(characters) > limit {
		return string(characters[:limit]) + "…"
	}
	return string(characters)
}

// comparable 归一化版式空白和标点，保留实际字词。
// 参数 text 为参与比较的文档值。
// 返回值 用于确定性一致性比对的字符串。
func comparable(text string) string {
	return strings.Map(func(ch rune) rune {
		if unicode.IsSpace(ch) || unicode.IsPunct(ch) || unicode.Is(unicode.Cf, ch) {
			return -1
		}
		if ch >= '０' && ch <= '９' {
			return ch - '０' + '0'
		}
		return unicode.ToLower(ch)
	}, text)
}

// valuesFor 读取同一组字段可解析的去重值，并携带实际证据。
// 参数 values 为匹配条目，normalize 为当前字段的归一化逻辑。
// 返回值 可比较值及支撑它们的材料。
func valuesFor(values []value, normalize func(string) string) ([]string, []Evidence) {
	var matched []string
	var evidence []Evidence
	for _, item := range values {
		key := normalize(item.text)
		if key == "" {
			continue
		}
		if !slices.Contains(matched, key) {
			matched = append(matched, key)
		}
		evidence = append(evidence, item.source)
	}
	return matched, evidence
}

// splitFormReports 用途 按材料类别拆分备案表和定级报告，保持各自原始顺序。
// 参数 docs 为本轮已解析的原件。
// 返回值 备案表与定级报告，其他类型材料不在返回值中。
func splitFormReports(docs []Document) (forms, reports []Document) {
	for _, doc := range docs {
		switch doc.Kind {
		case form:
			forms = append(forms, doc)
		case report:
			reports = append(reports, doc)
		}
	}
	return forms, reports
}
