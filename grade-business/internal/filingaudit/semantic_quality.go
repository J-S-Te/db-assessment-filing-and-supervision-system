package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// QualityReview 是独立于合规规则的语义质量审核结果。
type QualityReview struct {
	Status   string           `json:"status"`
	Findings []QualityFinding `json:"findings,omitempty"`
	Dropped  int              `json:"dropped,omitempty"`
}

// QualityFinding 是一条可回查的语义质量问题。
type QualityFinding struct {
	Category    string     `json:"category"`
	Type        string     `json:"type"`
	Severity    string     `json:"severity"`
	Message     string     `json:"message"`
	Wrong       string     `json:"wrong,omitempty"`
	Correct     string     `json:"correct,omitempty"`
	Alternative string     `json:"alternative,omitempty"`
	Location    string     `json:"location,omitempty"`
	CarriedOver bool       `json:"carriedOver,omitempty"`
	Evidence    []Evidence `json:"evidence,omitempty"`
}

const qualityWindowPrompt = qualitySemanticPrompt

const qualityRequestTimeout = 5 * time.Second
const qualityReviewTimeout = 10 * time.Second
const maxQualityWindowChars = 3500

const qualitySemanticPrompt = `审阅网络安全等级保护备案表和定级报告的实填文字。非必要不输出，默认 {"findings":[]}。逐字核对明显错字、漏字及技术术语，发现确凿问题应报告。
只允许以下四类问题：
- fact_conflict：同一对象、同一时间和同一字段的两处明确事实不能同时成立。evidence 必须分别引用两侧实际声明，保留实填值。不把互联与数据交换、功能与模块、正式名称与别称、不同范围或层次的描述当作矛盾。
- spelling_error：明显错别字、漏字或技术术语拼写写错，例如 laaS 写成了小写 l，正确为 IaaS。wrong 是原文中的错词，correct 是具体改法。同义词、大小写、空格或连字符差异不报。
- citation_error：有把握确认法律法规或标准的名称、编号确实写错，wrong 抄引原引用，correct 给出能确认的正确名称或编号。不确定则不报。
- material_ambiguity：原句严重不通，能读出两种不同含义，且会改变对对象、责任、范围、等级、数量或时间等事实的判断。wrong 引用原句，correct 与 alternative 分别写出这两种解释。只有一种清楚意思即不报。
附件文件名仅用作定位标识，只审核文档内部实填正文，严禁将附件文件名作为拼写或遗漏问题。禁止文风润色、建议进一步细化或补充说明、主观评价笼统或冗余、要求列举案例或制度细节、格式统一、标点与复选框排版、正常的重复说明。模板预印说明、选项、矩阵固定内容不属于实填正文。单个窗口未展示的章节、字段或实填值不报缺失，由合规检查点负责核验。
口径：表四公有云包含政务云及第三方行业云。表六数据存储位置不是部署模式。输入中的【*已脱敏】是系统隐私占位符，不得报脱敏残留、乱码、无关内容或编号缺失。
每条只报一个问题，message 不超过60字。evidence 使用本次输入中的文件名、位置和逐字可找到的最短引文；缺证据不报。仅能证实的定级事实矛盾可为 defect，其余 advisory。
只输出 JSON：{"findings":[{"category":"text|business_description|system_description|classification","type":"fact_conflict|spelling_error|citation_error|material_ambiguity","severity":"advisory|defect","message":"具体问题","wrong":"原词或原句","correct":"更正或第一种明确含义","alternative":"第二种明确含义，仅严重歧义使用","evidence":[{"fileName":"文件名","location":"段落位置","quote":"原文连续片段"}]}]}。`

// ReviewQuality 用途 在合规审核之外并发审核各原文窗口的实质质量问题。
// 参数 ctx、docs 为调用上下文和本批原件。
// 返回值 合并后的结构化质量意见；未启用时 status=disabled。
func (d *DeepSeek) ReviewQuality(ctx context.Context, docs []Document) (QualityReview, error) {
	if !d.config.SemanticQuality {
		return QualityReview{Status: "disabled"}, nil
	}
	hasReport := false
	for _, doc := range docs {
		if doc.Kind == report {
			hasReport = true
			break
		}
	}
	if !hasReport {
		return QualityReview{Status: "skipped"}, nil
	}
	docs = slices.Clone(docs)
	for index := range docs {
		if docs[index].proof == nil {
			docs[index].proof = &proofSections{doc: docs[index]}
		}
	}
	chunks, skipped := planQualitySourceChunks(docs, 0)
	if len(chunks) == 0 {
		return QualityReview{Status: "partial"}, errors.New("没有可审核的报告正文")
	}
	ctx, cancel := context.WithTimeout(ctx, qualityReviewTimeout)
	defer cancel()
	allowed := map[string]bool{"text": true, "business_description": true, "system_description": true, "classification": true}
	prefix := qualitySharedPrefix(docs)
	results := make([]qualityCallResult, len(chunks))
	var wait sync.WaitGroup
	// 每个自然窗口同时覆盖四类质量维度，在原有上游准入额度下并发。
	semaphore := make(chan struct{}, min(max(4, min(8, len(chunks))), len(chunks)))
	for index := range chunks {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			results[index].findings, results[index].dropped, results[index].err =
				d.reviewQualityWindow(ctx, prefix, chunks[index], docs, allowed, true)
		}()
	}
	wait.Wait()
	status := "complete"
	var findings []QualityFinding
	var errs []error
	if skipped > 0 {
		status = "partial"
		errs = append(errs, fmt.Errorf("质量复核有 %d 处单句超出窗口长度，需核对原件", skipped))
	}
	dropped := 0
	for _, result := range results {
		dropped += result.dropped
		findings = append(findings, result.findings...)
		if result.err != nil {
			status = "partial"
			errs = append(errs, result.err)
		}
	}
	return QualityReview{Status: status, Findings: mergeQualityFindings(findings), Dropped: dropped}, errors.Join(errs...)
}

type qualityCallResult struct {
	findings []QualityFinding
	dropped  int
	err      error
}

// reviewQualityCall 用途 执行一次限定类别的质量模型调用。
// 参数 ctx、prefix、source、docs、allowed 为上下文、共享背景、本窗正文、原件和允许类别。
// 返回值 合法意见、被丢弃条数及调用错误。
func (d *DeepSeek) reviewQualityCall(ctx context.Context, prefix, source string, docs []Document,
	allowed map[string]bool,
) ([]QualityFinding, int, error) {
	input := completionInput{
		Model: d.config.Model, ReasoningEffort: qualityDefaultReasoningEffort, MaxTokens: 8192,
		Messages: []aiMessage{{Role: "system", Content: qualityWindowPrompt},
			{Role: "user", Content: prefix + "\n【本窗原文】\n" + source +
				"\n仅核验本窗，使用最短连续引文，按规定 JSON 交回可证实问题。"}},
		ResponseFormat: map[string]string{"type": "json_object"},
	}
	wire, err := stageCompletion(input, d.config.QualityRequest)
	if err != nil {
		return nil, 0, err
	}
	raw, err := d.complete(withUsageCallKind(withUsageStage(ctx, "deepseek"), "quality"), wire, nil)
	if err != nil {
		return nil, 0, err
	}
	review, dropped, err := validateQualityResponse(raw, docs, allowed)
	if err != nil {
		return nil, dropped, err
	}
	return review.Findings, dropped, nil
}

// reviewQualityWindow 用途 执行质量窗口并对截断回执按连续原文分半恢复。
// 参数 ctx、prefix、source、docs、allowed 为上下文、共享背景、本窗正文、原件和允许类别。
// 参数 retry 为是否允许对超时或不完整回包执行一次半切。
// 返回值 合并后有效意见、丢弃数以及未恢复窗口的错误。
func (d *DeepSeek) reviewQualityWindow(ctx context.Context, prefix, source string,
	docs []Document, allowed map[string]bool, retry bool,
) ([]QualityFinding, int, error) {
	callCtx, cancel := context.WithTimeout(ctx, qualityRequestTimeout)
	findings, dropped, err := d.reviewQualityCall(callCtx, prefix, source, docs, allowed)
	cancel()
	retryable := errors.Is(err, modelOutputLimit) || errors.Is(err, modelIncomplete) || IsReviewTimeout(err)
	if ctx.Err() != nil || !retry || !retryable {
		return findings, dropped, err
	}
	left, right := splitQualityWindow(source)
	if left == "" || right == "" {
		return findings, dropped, err
	}
	var halves [2]qualityCallResult
	var wait sync.WaitGroup
	for i, half := range [2]string{left, right} {
		wait.Go(func() {
			halves[i].findings, halves[i].dropped, halves[i].err =
				d.reviewQualityWindow(ctx, prefix, half, docs, allowed, false)
		})
	}
	wait.Wait()
	return append(halves[0].findings, halves[1].findings...),
		dropped + halves[0].dropped + halves[1].dropped, errors.Join(halves[0].err, halves[1].err)
}

// splitQualityWindow 用途 在完整原文记录边界半切已送审窗口。
// 参数 source 为带原件锚点的窗口文字。
// 返回值 有两个或更多连续记录时返回两半，否则为空。
func splitQualityWindow(source string) (string, string) {
	lines := strings.Split(strings.TrimSpace(source), "\n")
	if len(lines) < 2 {
		label, sentence, ok := strings.Cut(source, "] ")
		if !ok {
			return "", ""
		}
		// 单行可含多个完整句子。只在句末切，给两半保留同一原件出处。
		middle, boundary, distance := len(sentence)/2, 0, len(sentence)
		for i, ch := range sentence {
			end := i + utf8.RuneLen(ch)
			if end == len(sentence) || !strings.ContainsRune("。！？；!?;", ch) {
				continue
			}
			if gap := max(middle-end, end-middle); gap < distance {
				boundary, distance = end, gap
			}
		}
		if boundary == 0 {
			return "", ""
		}
		return label + "] " + sentence[:boundary], label + "] " + strings.TrimSpace(sentence[boundary:])
	}
	mid, size := 1, len(lines[0])
	for mid < len(lines)-1 && size < len(source)/2 {
		size += len(lines[mid]) + 1
		mid++
	}
	return strings.Join(lines[:mid], "\n"), strings.Join(lines[mid:], "\n")
}

// validateQualityResponse 用途 校验一次质量回包，只保留能在原件中逐字定位的允许类别意见。
// 参数 raw、docs、allowed 为模型正文、本批原件和本次调用允许的类别。
// 返回值 合法质量意见、被丢弃条数及解析错误。
func validateQualityResponse(raw []byte, docs []Document, allowed map[string]bool) (QualityReview, int, error) {
	var response qualityWireResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return QualityReview{}, 0, fmt.Errorf("解析质量回包: %w", err)
	}
	out := QualityReview{Status: "complete"}
	dropped := 0
	for _, rawFinding := range response.Findings {
		kind := strings.TrimSpace(rawFinding.Type)
		category := strings.TrimSpace(rawFinding.Category)
		if kind == "spelling_error" || kind == "typo" {
			category = "text"
		}
		if !allowed[category] {
			dropped++
			continue
		}
		message := strings.TrimSpace(rawFinding.Message)
		if message == "" || strings.TrimSpace(rawFinding.Location) == "文件名" {
			dropped++
			continue
		}
		severity := "advisory"
		if category == "classification" && (kind == "fact_conflict" || !materialQualityKind(kind)) &&
			strings.Contains(strings.ToLower(rawFinding.Severity), "defect") {
			severity = "defect"
		}
		wrong := strings.TrimSpace(rawFinding.Wrong)
		evidence := make([]Evidence, 0, len(rawFinding.Evidence))
		for _, ref := range rawFinding.Evidence {
			if strings.TrimSpace(ref.Location) == "文件名" {
				continue
			}
			if valid, ok := bindQualityEvidence(ref, docs, kind); ok {
				if kind == "typo" || kind == "spelling_error" {
					valid.HighlightSnippet = qualityWrongHighlight(valid.Quote, wrong)
				}
				evidence = append(evidence, valid)
			}
		}
		if len(evidence) == 0 || qualityPlaceholderComplaint(rawFinding, evidence) {
			dropped++
			continue
		}
		out.Findings = append(out.Findings, QualityFinding{
			Category: category, Type: kind, Severity: severity,
			Message: message, Wrong: wrong, Correct: strings.TrimSpace(rawFinding.Correct),
			Alternative: strings.TrimSpace(rawFinding.Alternative),
			Location:    strings.TrimSpace(rawFinding.Location), Evidence: evidence,
		})
	}
	out.Dropped = dropped
	slog.Info("语义质量回包", "rawFindings", len(response.Findings), "kept", len(out.Findings), "dropped", dropped)
	return out, dropped, nil
}

var qualityPrivacyPlaceholder = regexp.MustCompile(`【[^【】\r\n]{1,20}已脱敏】`)

// qualityPlaceholderComplaint 用途 排除仅把系统隐私占位符误判为原文质量问题的意见。
// 参数 finding 为回包意见，evidence 为已定位的原件引文。
// 返回值 意见针对脱敏标记且缺乏独立原文依据时为真。
func qualityPlaceholderComplaint(finding qualityWireFinding, evidence []Evidence) bool {
	text := finding.Message + " " + finding.Wrong
	if !qualityPrivacyPlaceholder.MatchString(text) ||
		!containsOne(text, []string{"脱敏残留", "乱码", "无关内容", "编号缺失"}) {
		return false
	}
	return !slices.ContainsFunc(evidence, func(ref Evidence) bool {
		return !qualityPrivacyPlaceholder.MatchString(ref.Quote)
	})
}

// mergeQualityFindings 用途 合并两次质量调用并按事实去重。
// 参数 groups 为各次调用的合法意见。
// 返回值 保留首次顺序的合并意见。
func mergeQualityFindings(groups ...[]QualityFinding) []QualityFinding {
	seen := make(map[string]bool)
	var out []QualityFinding
	for _, group := range groups {
		for _, finding := range group {
			key := finding.Category + "\x00" + finding.Type + "\x00" + finding.Message
			for _, ref := range finding.Evidence {
				key += "\x00" + ref.Location + "\x00" + ref.Quote
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, finding)
			if len(out) >= 60 {
				return out
			}
		}
	}
	return out
}

type qualityWireFinding struct {
	Category    string     `json:"category"`
	Type        string     `json:"type"`
	Severity    string     `json:"severity"`
	Message     string     `json:"message"`
	Wrong       string     `json:"wrong"`
	Correct     string     `json:"correct"`
	Alternative string     `json:"alternative"`
	Location    string     `json:"location"`
	Evidence    []Evidence `json:"evidence"`
}

type qualityWireResponse struct {
	Findings []qualityWireFinding `json:"findings"`
}

// qualitySourceChunks 用途 取得按自然段组织的质量复核窗口。
// 参数 docs 为原件，maxLines 为可选段落数上限。
// 返回值 带文件名和物理位置的正文块。
func qualitySourceChunks(docs []Document, maxLines int) []string {
	chunks, _ := planQualitySourceChunks(docs, maxLines)
	return chunks
}

// planQualitySourceChunks 用途 优先保持一节原文完整，保证每个窗口不超过 3500 字符。
// 参数 docs 为原件，maxLines 为可选段落数上限。
// 返回值 保留原始顺序和出处的窗口及无法按句切分的超长条目数。
func planQualitySourceChunks(docs []Document, maxLines int) ([]string, int) {
	var chunks, window, section []string
	characters, skipped := 0, 0
	flush := func() {
		if len(window) != 0 {
			chunks = append(chunks, strings.Join(window, "\n"))
		}
		window, characters = nil, 0
	}
	flushSection := func() {
		size := 0
		for _, entry := range section {
			size += utf8.RuneCountInString(entry) + 1
		}
		if size <= maxQualityWindowChars+1 && characters+size > maxQualityWindowChars+1 {
			flush()
		}
		for _, entry := range section {
			length := utf8.RuneCountInString(entry) + 1
			if characters+length > maxQualityWindowChars+1 || maxLines > 0 && len(window) == maxLines {
				flush()
			}
			window = append(window, entry)
			characters += length
		}
		section = nil
	}
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		codes := semanticSectionCodes(doc)
		currentSection := ""
		for i, masked := range maskedLinesFor(doc) {
			line, text := doc.Lines[i], fieldText(masked)
			if text == "" || line.Matrix != nil || (doc.Kind == form && templateInstructionText(text)) {
				continue
			}
			if codes[i] != currentSection {
				flushSection()
				currentSection = codes[i]
			}
			label := fmt.Sprintf("[%s | %s] ", doc.FileName, line.Location)
			parts, missed := qualityParagraphParts(text, maxQualityWindowChars-utf8.RuneCountInString(label))
			skipped += missed
			for _, part := range parts {
				section = append(section, label+part)
			}
		}
		flushSection()
	}
	flush()
	return chunks, skipped
}

// qualityParagraphParts 用途 保存自然行和长段的完整句子，避免以字符截断语义。
// 参数 text、limit 为段落及扣除出处标签后的字符上限。
// 返回值 可发送片段及本身已超限的完整句子数。
func qualityParagraphParts(text string, limit int) ([]string, int) {
	var parts []string
	skipped := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) <= limit {
			parts = append(parts, line)
			continue
		}
		start := 0
		add := func(end int) {
			sentence := strings.TrimSpace(line[start:end])
			start = end
			if utf8.RuneCountInString(sentence) > limit {
				skipped++
			} else if sentence != "" {
				parts = append(parts, sentence)
			}
		}
		for i, ch := range line {
			if strings.ContainsRune("。！？；!?;", ch) {
				add(i + utf8.RuneLen(ch))
			}
		}
		if start < len(line) {
			add(len(line))
		}
	}
	return parts, skipped
}

// qualitySharedPrefix 用途 为同一个已确认对象的质量窗口建立可复用、不可引用的背景。
// 参数 docs 为本轮同版原件。
// 返回值 固定顺序的脱敏摘要和业务短文。材料归属不清时为空。
func qualitySharedPrefix(docs []Document) string {
	objects := semanticObjects(docs)
	if len(objects) != 1 || objects[0].unresolved {
		return ""
	}
	summary := buildSemanticObjectSummary(objects[0].documents)
	if summary == nil {
		return ""
	}
	base := *summary
	core := base.BusinessSummary
	base.BusinessSummary = ""
	raw, _ := json.Marshal(struct {
		ObjectSummary semanticObjectSummary `json:"object_summary"`
		SharedCore    string                `json:"shared_core,omitempty"`
	}{base, core})
	return "同对象共享背景，仅辅助理解术语。证据只能取自本窗原文。\n" + string(raw)
}

// qualitySourceText 用途 为质量审核拼接带文件及位置的脱敏正文。
// 参数 docs 为本批原件。
// 返回值 拼接后的正文以及是否截断。
func qualitySourceText(docs []Document) (string, bool) {
	var out strings.Builder
	truncated := false
	const limit = 120000
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		for i, masked := range maskedLinesFor(doc) {
			line, text := doc.Lines[i], fieldText(masked)
			if text == "" {
				continue
			}
			entry := fmt.Sprintf("[%s | %s] %s\n", doc.FileName, line.Location, text)
			if out.Len()+len(entry) > limit {
				truncated = true
				break
			}
			out.WriteString(entry)
		}
		if truncated {
			break
		}
	}
	return out.String(), truncated
}

// qualityEvidence 用途 把模型引用锚定到实际文件、位置和脱敏原文。
// 参数 ref、docs 为模型引用和本批原件。
// 返回值 可回查的引用；找不到时为假。
func qualityEvidence(ref Evidence, docs []Document) (Evidence, bool) {
	quote := strings.TrimSpace(ref.Quote)
	if quote == "" {
		return Evidence{}, false
	}
	find := func(requireFile, requireLocation bool) (Evidence, bool) {
		for _, doc := range docs {
			if requireFile && ref.FileName != "" && doc.FileName != ref.FileName {
				continue
			}
			for i, masked := range maskedLinesFor(doc) {
				line := doc.Lines[i]
				if requireLocation && ref.Location != "" && line.Location != ref.Location {
					continue
				}
				if qualityQuoteMatches(fieldText(masked), quote) {
					return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
						ScopeID: doc.ScopeID, Location: line.Location, Quote: quote, Kind: "text"}, true
				}
			}
		}
		return Evidence{}, false
	}
	// 优先使用模型给的文件和位置；模型常把章节位置写成表栏或跨行，逐级放宽但仍要求原文命中。
	if valid, ok := find(true, true); ok {
		return valid, true
	}
	if valid, ok := find(true, false); ok {
		return valid, true
	}
	if valid, ok := find(false, false); ok {
		return valid, true
	}
	// 引文跨行时按整份原件的连续文字回查，位置落到引用首段。
	for _, doc := range docs {
		var text strings.Builder
		for _, masked := range maskedLinesFor(doc) {
			text.WriteString(fieldText(masked))
			text.WriteByte('\n')
		}
		if !qualityQuoteMatches(text.String(), quote) {
			continue
		}
		location := ref.Location
		if location == "" && len(doc.Lines) != 0 {
			location = doc.Lines[0].Location
		}
		return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			ScopeID: doc.ScopeID, Location: location, Quote: quote, Kind: "text"}, true
	}
	return Evidence{}, false
}

// qualityQuoteMatches 用途 允许模型引用与原文存在空白、标点或全半角差异。
// 参数 text、quote 为原件脱敏文字和模型引用。
// 返回值 原样包含或忽略排版差异后包含时为真。
func qualityQuoteMatches(text, quote string) bool {
	if strings.Contains(text, quote) {
		return true
	}
	normalized := comparable(quote)
	return len([]rune(normalized)) >= 2 && strings.Contains(comparable(text), normalized)
}
