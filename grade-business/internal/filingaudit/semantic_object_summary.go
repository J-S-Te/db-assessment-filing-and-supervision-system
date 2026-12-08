package filingaudit

import (
	"slices"
	"strings"
)

// semanticObjectSummary 为各语义包提供同一对象的共享识别特征。
type semanticObjectSummary struct {
	Name          string   `json:"objectName,omitempty"`
	Level         string   `json:"protectionLevel,omitempty"`
	Subsystems    []string `json:"subsystems,omitempty"`
	ExternalLinks []string `json:"externalLinks,omitempty"`
}

// buildSemanticObjectSummary 用途 从同一已分配对象的报告提取不作为证据的跨包基础信息。
// 参数 docs 为只属于当前对象的材料集合。
// 返回值 经本机掩码、不含其他对象且不从文案猜测的基础摘要。
func buildSemanticObjectSummary(docs []Document) *semanticObjectSummary {
	var summary *semanticObjectSummary
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		if summary != nil {
			return nil // 一个请求的多份报告归属不明确，不加入跨包摘要。
		}
		names := reportConclusionNames(doc)
		if len(names) == 0 {
			names = collect([]Document{doc})[report]["system"]
		}
		name, _ := uniqueSemanticCoreValue(doc, names, dateObjectName)
		level, _ := filingCurrentReportGrade(doc)
		summary = &semanticObjectSummary{Name: maskPersonalData(name), Level: level}
		for _, row := range reportSubsystemRows(doc) {
			value := maskPersonalData(strings.TrimSpace(row.text))
			if value != "" && !slices.Contains(summary.Subsystems, value) {
				summary.Subsystems = append(summary.Subsystems, value)
			}
		}
		claims := reportInterconnectionClaims(doc)
		for _, ref := range append(slices.Clone(claims.present), claims.exchange...) {
			if text := evidenceQuote(maskPersonalData(ref.Quote)); text != "" && !slices.Contains(summary.ExternalLinks, text) {
				summary.ExternalLinks = append(summary.ExternalLinks, text)
			}
			if len(summary.ExternalLinks) >= 16 {
				break
			}
		}
	}
	return summary
}
