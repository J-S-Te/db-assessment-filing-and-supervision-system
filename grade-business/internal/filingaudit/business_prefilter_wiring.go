package filingaudit

import "strings"

// prefilterBusinessText 用途 对备案表与报告的业务描述做 2-Gram 预筛，返回是否全部高相似及估算节省 Token。
func prefilterBusinessText(docs []Document) (localPass bool, saved int) {
	var formText, reportText strings.Builder
	for _, doc := range docs {
		sections := semanticSectionCodes(doc)
		for index, line := range doc.Lines {
			section := semanticSectionAt(sections, index)
			text := fieldText(line.Text)
			if semanticReportHeading(text) != "" || strings.Contains(text, "业务情况") {
				continue
			}
			if doc.Kind == form && (section == "F02" || section == "F03") {
				formText.WriteString(text + "\n")
			} else if doc.Kind == report && (section == "R03" || section == "R06" || section == "R10") {
				reportText.WriteString(text + "\n")
			}
		}
	}
	left := SplitTextSentences("filing", formText.String())
	right := SplitTextSentences("report", reportText.String())
	if len(left) == 0 || len(right) == 0 {
		return false, 0
	}
	result := PrefilterSentences(left, right, DefaultPrefilterThreshold)
	return result.LocalPass, result.SavedTokensEst
}

func semanticSectionAt(sections []string, index int) string {
	if index >= 0 && index < len(sections) {
		return sections[index]
	}
	return ""
}

// prefilteredBusinessReceipt 用途 在全文高度一致时用本地回执替代业务描述语义包。
func (d *DeepSeek) prefilteredBusinessReceipt(spec checkpointRegistration, object semanticObject) (semanticReceipt, bool) {
	if spec.CheckpointID != filingBusinessSummaryCheckpoint {
		return semanticReceipt{}, false
	}
	localPass, saved := prefilterBusinessText(object.documents)
	if !localPass {
		return semanticReceipt{}, false
	}
	d.savedTokensEst += int64(saved)
	var evidence []Evidence
	for _, doc := range object.documents {
		for _, line := range doc.Lines {
			text := strings.TrimSpace(fieldText(line.Text))
			if text != "" && len(evidence) < 8 {
				evidence = append(evidence, doc.evidenceAt(line.Location, text))
			}
		}
	}
	return semanticReceipt{spec: spec, result: Result{RuleID: spec.RuleID, Status: "pass",
		Message: "本地 2-Gram 业务描述预筛高度一致，已免于重复语义请求。", CheckKeys: []string{spec.CheckpointID},
		Evidence: evidence, structuredOnly: true}}, true
}
