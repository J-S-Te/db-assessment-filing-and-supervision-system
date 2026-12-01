package filingaudit

import (
	"regexp"
	"strings"
)

const filingServiceAudienceRule = "备案表表二「服务对象」勾选 3「两者均包括」，表示同时包含单位内部人员和社会公众人员，" +
	"无需分别勾选 1 和 2。按同一定级对象和服务口径核对，分别描述内部人员和社会公众的段落可以互补；" +
	"只有原件明确给出排他性服务边界，且与同口径的实填范围冲突时，才判服务对象不一致。"

const filingServiceAudienceField = "filing_service_audience"
const serviceAudienceComparisonField = "service_audience_consistency"
const bothServiceAudiences = "备案表服务对象已勾选「两者均包括」，涵盖单位内部人员和社会公众人员。"

var serviceAudienceLabel = regexp.MustCompile(`^服[\s　]*务[\s　]*对[\s　]*象(?:[：:\s　]+|$)`)
var serviceAudienceOptions = regexp.MustCompile(
	`^[☑☒✓✔√□☐(（]?\s*[0０]?(?:[1１]\s*单位内部人员|[2２]\s*社会公众人员|[3３]\s*两者均包括|[9９]\s*其[他它])`)
var selectedBothAudiences = regexp.MustCompile(`[☑☒✓✔√]\s*[0０]?[3３]\s*两者均包括`)
var internalAudience = regexp.MustCompile(`内部(?:工作人员|人员|用户)|本单位员工`)
var publicAudience = regexp.MustCompile(`社会公众|公众|民众|市民`)
var audienceRestriction = regexp.MustCompile(
	`(?:仅|只)(?:限|面向|服务|供|为|向|对)|不(?:面向|服务|包括|包含|对|向)`)
var partialServiceScope = regexp.MustCompile(`后台|管理端|客户端|子系统|模块|功能|页面|工作台`)
var serviceAccessRestriction = regexp.MustCompile(`开放|提供服务`)

// serviceAudienceEvidence 用途 定位备案表服务对象栏明确勾选的「两者均包括」。
// 参数 doc 为实际处理的备案表，保留各表格行及段落的位置。
// 返回值 选中项和同栏原文的证据。
func serviceAudienceEvidence(doc Document) []Evidence {
	if doc.Kind != form {
		return nil
	}
	var refs []Evidence
	for _, item := range filingDetailFacts(doc)[filingServiceAudienceField] {
		if selectedBothAudiences.MatchString(item.text) {
			refs = append(refs, item.source)
		}
	}
	if len(refs) > 0 {
		return refs
	}
	for i, line := range doc.Lines {
		heading := fieldText(line.Text)
		label := serviceAudienceLabel.FindString(heading)
		if label == "" {
			continue
		}
		options, _, boundary := strings.Cut(heading[len(label):], "网络平台")
		if !serviceAudienceOptions.MatchString(options) {
			options = ""
		}
		quote, _, _ := strings.Cut(heading, "网络平台")
		location := line.Location
		for _, next := range doc.Lines[i+1 : min(i+5, len(doc.Lines))] {
			text, _, nextField := strings.Cut(fieldText(next.Text), "网络平台")
			if boundary || !serviceAudienceOptions.MatchString(text) || selectedBothAudiences.MatchString(options) {
				break
			}
			options += " " + text
			quote += " " + text
			location = next.Location
			if nextField {
				break
			}
		}
		if selectedBothAudiences.MatchString(options) {
			refs = append(refs, Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
				Location: location, Quote: evidenceQuote(quote)})
		}
	}
	return refs
}

// serviceAudienceReportRefs 用途 选取本份定级报告中经原文核验的正文引文。
// 参数 doc 为定级报告，refs 为模型引用通过逐字检查的原件证据。
// 返回值 同一报告的引文，能定位原句时保留范围限定词。
func serviceAudienceReportRefs(doc Document, refs []Evidence) []Evidence {
	var reportRefs []Evidence
	for _, ref := range refs {
		if ref.AttachmentID == doc.AttachmentID && ref.FileName == doc.FileName && ref.Kind == "" && ref.Quote != "" {
			for _, line := range doc.Lines {
				if line.Location != ref.Location {
					continue
				}
				fullQuote := evidenceQuote(line.Text)
				if strings.Contains(fullQuote, ref.Quote) {
					ref.Quote = fullQuote
					break
				}
			}
			reportRefs = append(reportRefs, ref)
		}
	}
	return reportRefs
}

// excludesServiceAudience 用途 从实际引文确认限制为单一群体或明确排除一类人群。
// 参数 ref 为已经核实为报告原文的引文。
// 返回值 含清晰排他表述时为真。
func excludesServiceAudience(ref Evidence) bool {
	for _, clause := range strings.FieldsFunc(ref.Quote, func(ch rune) bool {
		return strings.ContainsRune("，,。；;\n", ch)
	}) {
		if restrictedAudienceClause(clause) {
			return true
		}
	}
	return false
}

// restrictedAudienceClause 用途 检查句内限制词所直接关联的人群。
// 参数 clause 为报告引文中的独立分句。
// 返回值 确有排除或限制为一类人群时为真。
func restrictedAudienceClause(clause string) bool {
	markers := audienceRestriction.FindAllStringIndex(clause, -1)
	for i, marker := range markers {
		prefix := strings.TrimSpace(clause[:marker[0]])
		if strings.HasSuffix(prefix, "并非") || strings.HasSuffix(prefix, "不") ||
			partialServiceScope.MatchString(prefix) {
			continue
		}
		end := len(clause)
		if i+1 < len(markers) {
			end = markers[i+1][0]
		}
		audience := clause[marker[1]:end]
		internal, public := internalAudience.MatchString(audience), publicAudience.MatchString(audience)
		term := clause[marker[0]:marker[1]]
		if term == "不对" || term == "不向" {
			if (internal || public) && serviceAccessRestriction.MatchString(audience) {
				return true
			}
		} else if strings.HasPrefix(term, "不") {
			if internal || public {
				return true
			}
		} else if internal != public {
			return true
		}
	}
	return false
}
