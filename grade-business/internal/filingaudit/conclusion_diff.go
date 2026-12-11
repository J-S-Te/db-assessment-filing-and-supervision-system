package filingaudit

import "strings"

// ConclusionRecall 保存一个结论类别的跨批次召回统计。
type ConclusionRecall struct {
	Expected int     `json:"expected"`
	Matched  int     `json:"matched"`
	Rate     float64 `json:"rate"`
}

// ConclusionDiff 汇总本次与上一批次的统一结论变化。
type ConclusionDiff struct {
	New             int                         `json:"new"`
	Changed         int                         `json:"changed"`
	Existing        int                         `json:"existing"`
	Fixed           int                         `json:"fixed"`
	PreviousTotal   int                         `json:"previousTotal"`
	CurrentTotal    int                         `json:"currentTotal"`
	Matched         int                         `json:"matched"`
	ConsistencyRate float64                     `json:"consistencyRate"`
	PreviousCounts  map[string]int              `json:"previousCounts"`
	CurrentCounts   map[string]int              `json:"currentCounts"`
	Recalls         map[string]ConclusionRecall `json:"recalls"`
	RecallExpected  int                         `json:"recallExpected"`
	RecallMatched   int                         `json:"recallMatched"`
	RecallRate      float64                     `json:"recallRate"`
}

// CompareAuditConclusions 用途 将本次统一结论与上一批次对照，标记新增、变化、仍存在和已修复。
// 参数 current、previous 为本次和上一批次结论。
// 返回值 更新后的本次结论、已修复结论及汇总。
func CompareAuditConclusions(current, previous []AuditConclusion) ([]AuditConclusion, []AuditConclusion, ConclusionDiff) {
	used := make([]bool, len(previous))
	diff := ConclusionDiff{PreviousTotal: len(previous), CurrentTotal: len(current),
		PreviousCounts: conclusionCounts(previous), CurrentCounts: conclusionCounts(current),
		Recalls: make(map[string]ConclusionRecall)}
	expected := make(map[string]int)
	matchedByType := make(map[string]int)
	for _, prior := range previous {
		expected[prior.Conclusion]++
	}
	for index := range current {
		item := &current[index]
		match := -1
		best := 0
		for priorIndex, prior := range previous {
			if used[priorIndex] || prior.Domain != item.Domain {
				continue
			}
			score := auditConclusionMatchScore(*item, prior)
			if score > best {
				best, match = score, priorIndex
			}
		}
		if match < 0 {
			item.Change = "new"
			diff.New++
			continue
		}
		used[match] = true
		prior := previous[match]
		diff.Matched++
		matchedByType[prior.Conclusion]++
		item.PreviousConclusion = prior.Conclusion
		if item.Conclusion != prior.Conclusion || auditConclusionTextKey(item.Reason) != auditConclusionTextKey(prior.Reason) {
			item.Change = "changed"
			diff.Changed++
		} else {
			item.Change = "existing"
			diff.Existing++
		}
	}
	var fixed []AuditConclusion
	for index, prior := range previous {
		if !used[index] {
			prior.Change = "fixed"
			fixed = append(fixed, prior)
			diff.Fixed++
		}
	}
	for kind, total := range expected {
		recall := ConclusionRecall{Expected: total, Matched: matchedByType[kind]}
		if total > 0 {
			recall.Rate = float64(recall.Matched) / float64(total)
		}
		diff.Recalls[kind] = recall
	}
	allRecall := ConclusionRecall{Expected: len(previous), Matched: diff.Matched}
	if allRecall.Expected > 0 {
		allRecall.Rate = float64(allRecall.Matched) / float64(allRecall.Expected)
	}
	diff.Recalls["all"] = allRecall
	if diff.PreviousTotal > 0 {
		diff.ConsistencyRate = float64(diff.Matched) / float64(diff.PreviousTotal)
	}
	if defect := diff.Recalls["defect"]; defect.Expected > 0 {
		diff.RecallExpected, diff.RecallMatched, diff.RecallRate = defect.Expected, defect.Matched, defect.Rate
	}
	return current, fixed, diff
}

func auditConclusionTextsOverlap(first, second string) bool {
	a, b := auditConclusionTextKey(first), auditConclusionTextKey(second)
	return a != "" && b != "" && (a == b || strings.Contains(a, b) || strings.Contains(b, a))
}

func conclusionCounts(items []AuditConclusion) map[string]int {
	counts := map[string]int{"defect": 0, "pending": 0, "attention": 0, "conflict": 0}
	for _, item := range items {
		counts[item.Conclusion]++
	}
	return counts
}

// auditConclusionMatchScore 用途 优先按检查点和范围匹配跨批次同一事实，文字或位置变化不算修复。
func auditConclusionMatchScore(current, previous AuditConclusion) int {
	evidence := auditConclusionEvidenceOverlap(current.Evidence, previous.Evidence)
	text := auditConclusionTextsOverlap(current.Reason, previous.Reason)
	// 质量意见的同一原件位置可能只改写了措辞；先按位置和类型认作同一事项。
	if current.Quality && previous.Quality && auditConclusionSameLocation(current.Evidence, previous.Evidence) {
		if current.Title == previous.Title {
			return 5
		}
		return 4
	}
	if current.CheckKey != "" && current.CheckKey == previous.CheckKey {
		if current.ScopeKey != "" && current.ScopeKey == previous.ScopeKey {
			return 7
		}
		if evidence {
			return 6
		}
		if text {
			return 5
		}
		return 0
	}
	if evidence {
		if text {
			return 4
		}
		return 3
	}
	if len(current.Evidence) == 0 && len(previous.Evidence) == 0 && text {
		return 2
	}
	return 0
}

// auditConclusionSameLocation 用途 查找两条结论共用的实际原件位置。
// 参数 left、right 为两组待对账的证据。
// 返回值 至少有一个相同的材料与物理位置时为真。
func auditConclusionSameLocation(left, right []Evidence) bool {
	for _, first := range left {
		for _, second := range right {
			if sameConclusionEvidencePosition(first, second) {
				return true
			}
		}
	}
	return false
}

// sameConclusionEvidencePosition 用途 以完整材料身份和物理坐标核对出处。
// 参数 first、second 为两条证据，兼容只保存段号的历史出处。
// 返回值 同一格位、页框或同一原文段时为真。
func sameConclusionEvidencePosition(first, second Evidence) bool {
	if first.AttachmentID != second.AttachmentID ||
		first.FileName != "" && second.FileName != "" && first.FileName != second.FileName ||
		first.ScopeID != "" && second.ScopeID != "" && first.ScopeID != second.ScopeID {
		return false
	}
	// 旧结论有时只有带材料或段落信息的文字位置，仍可用于内部去重。
	if first.AttachmentID == "" {
		return first.Location != "" && first.Location == second.Location &&
			first.FileName == second.FileName && first.ScopeID == second.ScopeID
	}
	a, b := evidencePosition(first), evidencePosition(second)
	if a.table > 0 && b.table > 0 {
		// 一边只有旧版逻辑坐标时，由原段号接续兼容。
		if (first.WordAnchor.TableIndex > 0) == (second.WordAnchor.TableIndex > 0) {
			return a.table == b.table && a.row == b.row && a.column == b.column
		}
	}
	if a.pdf.Page > 0 && b.pdf.Page > 0 {
		return a.pdf == b.pdf
	}
	sameQuote := first.Quote != "" && first.Quote == second.Quote
	return first.Location != "" && first.Location == second.Location &&
		(sameQuote || hasPhysicalReviewLocation(first) && hasPhysicalReviewLocation(second))
}
