package filingaudit

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type sourceMetadata struct {
	ObjectID       string `json:"objectId"`
	DocType        string `json:"docType"`
	SectionCode    string `json:"sectionCode"`
	SubsectionCode string `json:"subsectionCode,omitempty"`
}

type semanticObject struct {
	id         string
	documents  []Document
	unresolved bool
}

// semanticObjects 用途 按唯一编号或名称与责任单位配对已拆分的备案表和定级报告。
// 参数 docs 为当前快照中的独立物理材料范围。
// 返回值 每个可确认对象或无法配对的独立材料范围。
func semanticObjects(docs []Document) []semanticObject {
	forms, reports := splitFormReports(docs)
	used := make(map[materialKey]bool)
	var objects []semanticObject
	if len(forms) > 1 && len(reports) > 1 {
		pairs := semanticMaxObjectPairs(forms, reports)
		for formIndex, doc := range forms {
			object := semanticSingleObject(doc)
			if reportIndex, ok := pairs[formIndex]; ok && reportIndex < len(reports) &&
				!used[reports[reportIndex].materialKey()] {
				object.documents = append(object.documents, reports[reportIndex])
				used[reports[reportIndex].materialKey()] = true
			}
			objects = append(objects, object)
		}
	} else {
		for _, doc := range forms {
			match := semanticPairedReport(doc, forms, reports)
			object := semanticSingleObject(doc)
			if match.Kind == report && !used[match.materialKey()] {
				object.documents = append(object.documents, match)
				used[match.materialKey()] = true
			}
			objects = append(objects, object)
		}
	}
	for _, doc := range reports {
		if !used[doc.materialKey()] {
			objects = append(objects, semanticSingleObject(doc))
		}
	}
	return objects
}

// semanticMaxObjectPairs 用途 在多对象批次上按编号、单位和名称相似度做一对一匹配。
// 参数 forms、reports 为同批备案表与报告；返回值 备案表下标到报告下标的贪心最大权匹配。
func semanticMaxObjectPairs(forms, reports []Document) map[int]int {
	type edge struct {
		form, report int
		score        float64
	}
	var edges []edge
	for formIndex, form := range forms {
		for reportIndex, report := range reports {
			if score := semanticObjectPairScore(form, report); score > 0 {
				edges = append(edges, edge{formIndex, reportIndex, score})
			}
		}
	}
	sort.SliceStable(edges, func(i, j int) bool { return edges[i].score > edges[j].score })
	usedForms, usedReports := make(map[int]bool), make(map[int]bool)
	pairs := make(map[int]int)
	for _, edge := range edges {
		if usedForms[edge.form] || usedReports[edge.report] {
			continue
		}
		usedForms[edge.form], usedReports[edge.report] = true, true
		pairs[edge.form] = edge.report
	}
	return pairs
}

func semanticObjectPairScore(form, report Document) float64 {
	if !separateMaterialSources(form.evidenceAt("", ""), report.evidenceAt("", "")) {
		return 0
	}
	leftNumbers, _ := valuesFor(reportedLevelFields(form)["object"], codeValue)
	rightNumbers, _ := valuesFor(reportedLevelFields(report)["object"], codeValue)
	if len(leftNumbers) == 1 && len(rightNumbers) == 1 && leftNumbers[0] != rightNumbers[0] {
		return 0
	}
	leftUnit, _ := uniqueSemanticCoreValue(form, unitComparisonReadings(form), unitComparisonNameKey)
	rightUnit, _ := uniqueSemanticCoreValue(report, unitComparisonReadings(report), unitComparisonNameKey)
	if leftUnit != "" && rightUnit != "" &&
		NormalizeObjectCoreName(leftUnit) != NormalizeObjectCoreName(rightUnit) {
		return 0
	}
	leftName, _ := uniqueSemanticCoreValue(form, coreObjectNames(form), dateObjectName)
	rightName, _ := uniqueSemanticCoreValue(report, coreObjectNames(report), dateObjectName)
	score := 1.0
	if len(leftNumbers) == 1 && leftNumbers[0] == rightNumbers[0] {
		score += 4
	}
	if leftUnit != "" && rightUnit != "" {
		score += 2
	}
	if leftName != "" && rightName != "" {
		score += 4 * ObjectNameSimilarity(leftName, rightName)
	}
	if score < 3 {
		return 0
	}
	return score
}

// semanticSingleObject 用途 锁定单份材料的范围并隔离归属无法确认的原件。
// 参数 doc 为一个已拆分的原件范围。
// 返回值 带对象标识的材料组，歧义材料不可送模型。
func semanticSingleObject(doc Document) semanticObject {
	object := documentObjectIdentity(doc)
	names, _ := valuesFor(coreObjectNames(doc), dateObjectName)
	ambiguous := hasAmbiguousObjectNumbers([]Document{doc}) || len(names) > 1 ||
		(object.id == "" && len(names) != 1) || isGlobalObjectID(object.id)
	digest := sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%q", doc.AttachmentID, doc.FileName, doc.ScopeID)))
	id := fmt.Sprintf("O%x", digest[:8])
	return semanticObject{id: id, documents: []Document{doc}, unresolved: ambiguous}
}

// semanticPairedReport 用途 仅在文件范围和归属均唯一时建立双边关系。
// 参数 doc、forms、reports 为当前备案表及批次中候选材料。
// 返回值 已核实的报告，或表示无安全配对的空值。
func semanticPairedReport(doc Document, forms, reports []Document) Document {
	if semanticSingleObject(doc).unresolved {
		return Document{}
	}
	var matches []Document
	for _, candidate := range reports {
		if !separateMaterialSources(doc.evidenceAt("", ""), candidate.evidenceAt("", "")) ||
			!semanticSameObject(doc, candidate) {
			continue
		}
		count := 0
		for _, other := range forms {
			if semanticSameObject(other, candidate) {
				count++
			}
		}
		if count == 1 {
			matches = append(matches, candidate)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	// 已备案材料为主：唯一备案表与唯一报告时，报告没有任何对象身份时继承备案表对象。
	if len(matches) == 0 && len(forms) == 1 && len(reports) == 1 {
		candidate := reports[0]
		if separateMaterialSources(doc.evidenceAt("", ""), candidate.evidenceAt("", "")) &&
			(semanticIdentityAbsent(candidate) ||
				semanticObjectNumberAbsent(candidate) && semanticParenthesizedSameName(doc, candidate)) {
			return candidate
		}
	}
	// 单对象批次兜底：唯一备案表与唯一报告，单位一致且核心系统名相似度达到门槛。
	if len(forms) == 1 && len(reports) == 1 &&
		separateMaterialSources(doc.evidenceAt("", ""), reports[0].evidenceAt("", "")) {
		candidate := reports[0]
		leftName, _ := uniqueSemanticCoreValue(doc, coreObjectNames(doc), dateObjectName)
		rightName, _ := uniqueSemanticCoreValue(candidate, coreObjectNames(candidate), dateObjectName)
		if leftName != "" && rightName != "" && semanticSameUnit(doc, candidate) &&
			!internalNameQualifier(rightName) && ObjectNameSimilarity(leftName, rightName) >= 0.65 {
			return candidate
		}
	}
	return Document{}
}

// internalNameQualifier 用途 判断系统名括号内是否为区别于主体的业务限定词。
// 参数 raw 为系统名；返回值仅在括号内容不是名称本体、空白或纯排版标点时为其。
func internalNameQualifier(raw string) bool {
	for _, pair := range [][2]string{{"（", "）"}, {"(", ")"}} {
		start := strings.Index(raw, pair[0])
		if start < 0 {
			continue
		}
		end := strings.Index(raw[start+len(pair[0]):], pair[1])
		if end < 0 {
			continue
		}
		qualifier := NormalizeObjectCoreName(raw[start+len(pair[0]) : start+len(pair[0])+end])
		base := NormalizeObjectCoreName(raw[:start] + raw[start+len(pair[0])+end+len(pair[1]):])
		if base == "" {
			continue // 整个名称被括号包住是排版，不是内部限定词。
		}
		if qualifier != "" && qualifier != base {
			return true
		}
	}
	return false
}

// semanticIdentityAbsent 用途 判断材料是否完全没有对象编号、名称或歧义身份。
// 参数 doc 为待判断报告或附件。
// 返回值 无任何对象身份、且不存在多对象编号时为真。
func semanticIdentityAbsent(doc Document) bool {
	identity := documentObjectIdentity(doc)
	names, _ := valuesFor(coreObjectNames(doc), dateObjectName)
	return identity.id == "" && len(names) == 0 && !hasAmbiguousObjectNumbers([]Document{doc})
}

// semanticObjectNumberAbsent 用途 判断材料是否缺少对象编号；名称差异留给身份规则核验。
// 参数 doc 为待判断报告。
// 返回值 报告没有对象编号时为真。
func semanticObjectNumberAbsent(doc Document) bool {
	values, _ := valuesFor(reportedLevelFields(doc)["object"], codeValue)
	return len(values) == 0
}

// semanticParenthesizedSameName 用途 允许仅括号排版不同的报告继承备案表对象。
// 参数 first、second 为备案表与报告。
// 返回值 名称去括号后一致且责任单位一致时为真；内部限定词不会被视为排版差异。
func semanticParenthesizedSameName(first, second Document) bool {
	strip := strings.NewReplacer("（", "", "）", "", "(", "", ")", "", " ", "", "　", "").Replace
	leftNames, _ := valuesFor(coreObjectNames(first), dateObjectName)
	rightNames, _ := valuesFor(coreObjectNames(second), dateObjectName)
	matched := false
	for _, left := range leftNames {
		if left == "" {
			continue
		}
		for _, right := range rightNames {
			if right != "" && strip(left) == strip(right) {
				matched = true
			}
		}
	}
	if !matched {
		return false
	}
	leftUnit, _ := uniqueSemanticCoreValue(first, unitComparisonReadings(first), unitComparisonNameKey)
	rightUnit, _ := uniqueSemanticCoreValue(second, unitComparisonReadings(second), unitComparisonNameKey)
	return leftUnit == "" || rightUnit == "" || leftUnit == rightUnit
}

// semanticSameObject 用途 以唯一编号或真实名称及责任单位确认同一对象。
// 参数 first、second 为备案表与报告的不同物理材料。
// 返回值 在材料不存在歧义且身份具备正面依据时为真。
func semanticSameObject(first, second Document) bool {
	if semanticSingleObject(first).unresolved || semanticSingleObject(second).unresolved {
		return false
	}
	left, _ := valuesFor(reportedLevelFields(first)["object"], codeValue)
	right, _ := valuesFor(reportedLevelFields(second)["object"], codeValue)
	return len(left) == 1 && len(right) == 1 && left[0] == right[0] || semanticSameNamedUnit(first, second)
}

// semanticSinglePairName 用途 在单位一致时允许同批次单对象的核心系统名高度重合。
func semanticSinglePairName(first, second Document) bool {
	leftName, _ := uniqueSemanticCoreValue(first, coreObjectNames(first), dateObjectName)
	rightName, _ := uniqueSemanticCoreValue(second, coreObjectNames(second), dateObjectName)
	return leftName != "" && rightName != "" && semanticUnitsCompatible(first, second) &&
		!internalNameQualifier(rightName) && ObjectNameSimilarity(leftName, rightName) >= 0.65
}

// semanticUnitsCompatible 用途 单对象兜底时允许一侧单位未解析，但两侧均有值时仍要求一致。
func semanticUnitsCompatible(first, second Document) bool {
	left, _ := uniqueSemanticCoreValue(first, unitComparisonReadings(first), unitComparisonNameKey)
	right, _ := uniqueSemanticCoreValue(second, unitComparisonReadings(second), unitComparisonNameKey)
	if left == "" || right == "" {
		return true
	}
	return NormalizeObjectCoreName(left) == NormalizeObjectCoreName(right)
}

// semanticSameNamedUnit 用途 以两侧独立的名称与责任单位确认对象，编号差异留给字段核验。
// 参数 first、second 为已经按物理范围拆分的双边材料。
// 返回值 两个身份字段均唯一、有原文锚点且字面一致时为真。
func semanticSameNamedUnit(first, second Document) bool {
	leftName, _ := uniqueSemanticCoreValue(first, coreObjectNames(first), dateObjectName)
	rightName, _ := uniqueSemanticCoreValue(second, coreObjectNames(second), dateObjectName)
	if leftName == "" || rightName == "" || NormalizeObjectCoreName(leftName) != NormalizeObjectCoreName(rightName) {
		return false
	}
	return semanticSameUnit(first, second)
}

// semanticSameUnit 用途 只比较两侧责任单位，供单对象低相似度名称兜底使用。
func semanticSameUnit(first, second Document) bool {
	leftUnit, _ := uniqueSemanticCoreValue(first, unitComparisonReadings(first), unitComparisonNameKey)
	rightUnit, _ := uniqueSemanticCoreValue(second, unitComparisonReadings(second), unitComparisonNameKey)
	return leftUnit != "" && rightUnit != "" &&
		NormalizeObjectCoreName(leftUnit) == NormalizeObjectCoreName(rightUnit)
}

var semanticReportHeadings = []string{
	"责任主体", "定级对象构成", "承载业务情况", "承载数据情况", "安全责任",
	"业务信息描述", "业务信息受到破坏时所侵害客体的确定", "业务信息受到破坏时的侵害程度", "业务信息安全保护等级的确定",
	"系统服务描述", "系统服务受到破坏时所侵害客体的确定", "系统服务受到破坏时的侵害程度", "系统服务安全保护等级的确定",
	"定级结论",
}

// semanticReportHeading 用途 匹配模板的章节题名及原件已写出的正式 R 编号。
// 参数 raw 为不含表内单元格的段落。
// 返回值 目录码或空值，空值保持当前章节。
func semanticReportHeading(raw string) string {
	text := strings.TrimSpace(fieldText(raw))
	if strings.HasPrefix(text, "R") && len(text) >= 3 && (len(text) == 3 || strings.ContainsRune(" -：:　", []rune(text[3:])[0])) {
		if strings.HasPrefix(text, "R") {
			if n, err := strconv.Atoi(text[1:3]); err == nil && n >= 1 && n <= 14 {
				return text[:3]
			}
		}
	}
	prefix := headingPrefix.FindString(text)
	title := comparable(strings.TrimPrefix(text, prefix))
	if strings.HasPrefix(prefix, "（") && (title == semanticReportHeadings[8] || title == semanticReportHeadings[12]) {
		return ""
	}
	for i, heading := range semanticReportHeadings {
		if title == heading {
			return fmt.Sprintf("R%02d", i+1)
		}
	}
	switch title {
	case "承载业务", "业务描述", "业务情况":
		return "R03"
	case "承载数据", "数据情况":
		return "R04"
	case "网络安全责任", "安全责任说明", "安全责任划分", "安全责任主体", "安全保护责任", "安全责任情况":
		return "R05"
	case "业务信息受到破坏时对侵害客体的侵害程度的确定":
		return "R08"
	case "系统服务受到破坏时对侵害客体的侵害程度的确定":
		return "R12"
	case "安全保护等级的确定", "定级对象安全保护等级的确定", "定级结论及定级情况":
		return "R14"
	}
	return ""
}

// semanticSectionCodes 用途 保持原件物理顺序并标记模板章或真实备案题签。
// 参数 doc 为已解析的单件材料。
// 返回值 与原件行一一对应的章节编号。
func semanticSectionCodes(doc Document) []string {
	sections := make([]string, len(doc.Lines))
	captions := filingCaptionNumbers(doc.Lines)
	subsystem := subsystemSourceLines(doc, nil)
	section := "COVER"
	for i, line := range doc.Lines {
		if doc.Kind == form {
			n := captions[i]
			if line.FormRow != nil && line.FormRow.Table > 0 && line.FormRow.Table < len(filingTableTitles) {
				n = line.FormRow.Table
			}
			if n != 0 {
				section = fmt.Sprintf("F%02d", n)
			} else if title := comparable(line.Text); section == "COVER" &&
				(title == "填表说明" || title == "填写说明") {
				section = "INSTRUCTIONS"
			}
		} else if line.Structure == nil || line.Structure.Table == 0 {
			if heading := semanticReportHeading(line.Text); heading != "" {
				section = heading
			}
		}
		sections[i] = section
		if subsystem[i] {
			sections[i] = "R03"
		}
	}
	return sections
}

var explicitSemanticSubheading = regexp.MustCompile(`^(R[0-9]{2}-[0-9]{2})(?:[[:space:]　：:]|$)`)

// semanticReportSubsections 用途 记录原件实际存在的子标题而保留父章节归属。
// 参数 doc、sections 为原件及各行已确认的父章节。
// 返回值 已声明小节的行号索引；合写而无子标题的行保留空值。
func semanticReportSubsections(doc Document, sections []string) []string {
	result := make([]string, len(sections))
	active, parent := "", ""
	for i, line := range doc.Lines {
		if sections[i] != parent {
			active, parent = "", sections[i]
		}
		if line.Structure == nil || line.Structure.Table == 0 {
			if match := explicitSemanticSubheading.FindStringSubmatch(strings.TrimSpace(line.Text)); len(match) == 2 &&
				strings.HasPrefix(match[1], parent+"-") {
				active = match[1]
			} else if semanticReportHeading(line.Text) == parent {
				active = ""
			}
		}
		result[i] = active
	}
	return result
}

// semanticSources 用途 为整章取证建立脱敏原文、结构坐标和可信来源编号。
// 参数 doc、owner 为已拆分材料及本机创建的对象标识。
// 返回值 未按长度截断的出处，后续按注册表分包并继续应用本地剪枝。
func (d *DeepSeek) semanticSources(doc Document, owner string) []preparedSource {
	proof := &proofSections{doc: doc}
	proof.doc.proof = proof
	doc.proof = proof
	sections, texts := semanticSectionCodes(doc), maskedLinesFor(doc)
	var subsections []string
	if doc.Kind == report && d.productionSemantic {
		subsections = semanticReportSubsections(doc, sections)
	}
	subsystem := subsystemSourceLines(doc, nil)
	business := make(map[int]string)
	for _, passage := range proof.loadBusinessPassages() {
		business[passage.line] = passage.section
	}
	flow := reportCarriedDataFlowContext(doc)
	rationale := reportProtectionRationale(doc)
	var sources []preparedSource
	for i, line := range doc.Lines {
		if texts[i] == "" && line.Structure == nil && line.Matrix == nil {
			continue
		}
		src := aiSource(i+1, doc, line.Location)
		src.Ref.WordAnchor, src.Ref.PDFAnchor = originalWordAnchor(line), line.PDFAnchor
		src.Prompt.Text, src.Prompt.Structure, src.Prompt.Matrix = texts[i], line.Structure, line.Matrix
		src.Prompt.BusinessSection = business[i]
		src.Prompt.DataSection = flow[i]
		src.Prompt.ProtectionContext = rationale[i] != 0
		src.subsystemCell = subsystem[i]
		if src.subsystemCell {
			src.Prompt.BusinessSection = carriedBusiness
		}
		bindSemanticSource(&src, owner, sections[i], i+1)
		if len(subsections) != 0 {
			src.Prompt.Metadata.SubsectionCode = subsections[i]
		}
		sources = append(sources, src)
	}
	if d.productionSemantic {
		for i, source := range topologyOCRSources(doc, nil) {
			bindSemanticSource(&source, owner, "R02", len(doc.Lines)+i+1)
			sources = append(sources, source)
		}
	}
	maskProofSourceNumbers(sources, proof.loadPlatformNumbers())
	return d.phase2Sources(sources)
}

// bindSemanticSource 用途 写入只由服务端生成的对象、文种和章节以及跨材料唯一编号。
// 参数 src 为来源，owner、section、ordinal 为本地对象、章号和物理序号。
// 返回值 无。
func bindSemanticSource(src *preparedSource, owner, section string, ordinal int) {
	ref := src.Ref
	digest := sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%q/%q", ref.AttachmentID, ref.FileName, ref.ScopeID, src.Prompt.Category)))
	src.Prompt.ID = fmt.Sprintf("S%x-%d", digest[:8], ordinal)
	src.Prompt.ObjectID = owner
	if src.Prompt.Category == form && slices.Contains([]string{"COVER", "F01"}, section) && globalPublicSource(*src) &&
		!containsOne(src.Prompt.Text, []string{"系统名称", "定级对象", "网络名称", "负责人"}) {
		src.Prompt.ObjectID = "GLOBAL"
	}
	src.Prompt.Metadata = &sourceMetadata{ObjectID: src.Prompt.ObjectID, DocType: src.Prompt.Category, SectionCode: section}
}

var semanticFormSections = map[checkpointBundle][]string{
	bundleA: {"COVER", "F01", "F02", "F03"},
	bundleB: {"COVER", "F02", "F03", "F04", "F05"},
	bundleC: {"F02"},
	bundleD: {"F03"},
	bundleE: {"F03", "F06"},
}

// semanticBundleSources 用途 按声明的证据依赖完整选取本主题所读的章节。
// 参数 sources 为同一对象的来源，bundle 为注册表里的主题。
// 返回值 同一个请求中的备案表与报告证据。
func semanticBundleSources(sources []preparedSource, bundle checkpointBundle) []preparedSource {
	var selected []preparedSource
	for _, source := range sources {
		meta := source.Prompt.Metadata
		if meta.DocType == report && (slices.Contains(checkpointBundleReportSections[bundle], meta.SectionCode) ||
			bundle == bundleA && meta.SectionCode == "COVER") ||
			meta.DocType == form && slices.Contains(semanticFormSections[bundle], meta.SectionCode) {
			selected = append(selected, source)
		}
	}
	return selected
}

// bindSemanticSummarySources 用途 给终审引文和补入的原件字段保留原语义出处边界。
// 参数 files、sources 为同一对象的已核验材料及终审原件引用。
// 返回值 保持与终审结论编号一致的来源，去掉缺少服务端归属的候选。
func bindSemanticSummarySources(files []reviewedDocument, sources []preparedSource) []preparedSource {
	if len(files) == 0 || files[0].semanticOwner == "" {
		return sources
	}
	type locationKey struct {
		material materialKey
		location string
	}
	sections := make(map[locationKey]string)
	docs := make(map[materialKey]Document)
	for _, file := range files {
		docs[file.doc.materialKey()] = file.doc
		for i, section := range semanticSectionCodes(file.doc) {
			sections[locationKey{file.doc.materialKey(), file.doc.Lines[i].Location}] = section
		}
	}
	kept := sources[:0]
	for _, source := range sources {
		doc, found := docs[source.Ref.materialKey()]
		if !found || doc.Kind != source.Prompt.Category {
			continue
		}
		section := sections[locationKey{source.Ref.materialKey(), source.Ref.Location}]
		if section == "" {
			section = "UNCLASSIFIED"
		}
		id := source.Prompt.ID
		bindSemanticSource(&source, files[0].semanticOwner, section, 0)
		source.Prompt.ID = id
		source.checkpointScoped = true
		kept = append(kept, source)
	}
	return kept
}
