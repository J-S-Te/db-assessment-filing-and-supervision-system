package aireview

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const matrixCountMismatch = "PARSED_REPORT_MATRIX_DETAIL_FOUR_STATE_MISMATCH"

var matrixViewStates = []string{"CONFORM", "PARTIAL", "NONCONFORM", "NOT_APPLICABLE"}
var matrixViewLabels = map[string]string{
	"CONFORM": "符合", "PARTIAL": "部分符合", "NONCONFORM": "不符合", "NOT_APPLICABLE": "不适用",
}

type matrixViewMember struct {
	Status       string   `json:"status"`
	State        string   `json:"state"`
	Count        *int     `json:"count"`
	PhysicalCell string   `json:"physical_cell"`
	Locator      string   `json:"report_locator"`
	SourceIDs    []string `json:"source_ids"`
}

// matrixFindingView 用途：从正式检查的已证坐标和原件锚点补充对象、控制点及两边的分类数量。
// 参数：title、cause 为已有说明；observed、expected 为已发布差异；labels、members、anchors、refs 为同一检查的证据。
// 返回值：详细问题、原因和优先原件。证据不足时保留原有差异说明。
func matrixFindingView(title, cause string, observed, expected json.RawMessage, labels map[string]string,
	members []matrixViewMember, anchors map[string]reportAnchor, refs sourceRefs) (string, string, sourceRefs) {
	object, control := strings.TrimSpace(labels["OBJECT"]), strings.TrimSpace(labels["CONTROL_POINT"])
	prefix := ""
	if object != "" && control != "" {
		title = "「" + object + "」的「" + control + "」结果汇总与明细不一致"
		prefix = "测评对象「" + object + "」的「" + control + "」控制点。"
	} else if object != "" {
		title = "「" + object + "」的结果汇总与明细不一致"
		prefix = "测评对象「" + object + "」。"
	}
	cause = prefix + cause
	cState, firstC, cOK := recordedMatrixCount(findingText(observed, false), "附录 C ")
	dState, firstD, dOK := recordedMatrixCount(findingText(expected, false), "同对象同控制点附录 D ")
	if !cOK || !dOK || cState != dState {
		return title, cause, refs
	}
	cCounts, primary := matrixViewPrintedCounts(members, anchors, refs.Primary, cState)
	dCounts := matrixViewDetailCounts(anchors, refs.Primary)
	if len(cCounts) != len(matrixViewStates) || dCounts == nil || cCounts[cState] != firstC || dCounts[dState] != firstD || firstC == firstD {
		return title, cause, refs
	}
	var cParts, dParts, different []string
	for _, state := range matrixViewStates {
		label := matrixViewLabels[state]
		cParts = append(cParts, fmt.Sprintf("%s %d 项", label, cCounts[state]))
		dParts = append(dParts, fmt.Sprintf("%s %d 项", label, dCounts[state]))
		if cCounts[state] != dCounts[state] {
			different = append(different, "「"+label+"」")
		}
	}
	cause = prefix + "附录 C 汇总为" + strings.Join(cParts, "、") +
		"。附录 D 逐项统计为" + strings.Join(dParts, "、") +
		"。两边的" + strings.Join(different, "和") + "数量不同。"
	if primary != "" {
		refs.Primary = slices.Concat([]string{primary}, slices.DeleteFunc(slices.Clone(refs.Primary),
			func(id string) bool { return id == primary }))
	}
	return title, cause, refs
}

func recordedMatrixCount(text, prefix string) (string, int, bool) {
	value, ok := strings.CutPrefix(text, prefix)
	if !ok {
		return "", 0, false
	}
	state, count, ok := strings.Cut(value, " 为 ")
	n, err := strconv.Atoi(count)
	return state, n, ok && err == nil && n >= 0 && matrixViewLabels[state] != "" && strconv.Itoa(n) == count
}

// matrixViewPrintedCounts 用途：以本次发现已引用的附录 C 原格定位 Reviewer 已核实的实印数量。
// 参数：members 为同一矩阵坐标的已验成员；anchors 和 sourceIDs 定位同原件证据；firstState 为差异的首个状态。
// 返回值：四类数量及首个差异的原格。缺值、格位重用或来源冲突时返回空。
func matrixViewPrintedCounts(members []matrixViewMember, anchors map[string]reportAnchor, sourceIDs []string,
	firstState string) (map[string]int, string) {
	counts := make(map[string]int, len(matrixViewStates))
	seen := make(map[string]bool, len(matrixViewStates))
	primary := ""
	for _, cell := range members {
		_, exists := counts[cell.Status]
		if exists || matrixViewLabels[cell.Status] == "" || cell.State != "IDENTIFIED" || cell.Count == nil ||
			*cell.Count < 0 || cell.PhysicalCell == "" || seen[cell.PhysicalCell] ||
			!strings.HasPrefix(cell.Locator, "#/count_matrices/matrices/") {
			return nil, ""
		}
		seen[cell.PhysicalCell] = true
		matched := ""
		for _, id := range cell.SourceIDs {
			a := anchors[id]
			if a.Locator == cell.Locator+"/value" && a.Quote != nil && strings.TrimSpace(*a.Quote) != "" &&
				slices.Contains(sourceIDs, id) {
				// 数值已由 Reviewer 对原格验源，平台保留中文、全角等不同实印写法。
				matched = id
				break
			}
		}
		if matched == "" {
			return nil, ""
		}
		counts[cell.Status] = *cell.Count
		if cell.Status == firstState {
			primary = matched
		}
	}
	return counts, primary
}

// matrixViewDetailCounts 用途：按同一发现所引用的附录 D 测评行去重复算四态。
// 参数：anchors 和 sourceIDs 提供同原件的行和判定栏证据。
// 返回值：已验行的数量；行缺判定、状态不明或同格冲突时返回空。
func matrixViewDetailCounts(anchors map[string]reportAnchor, sourceIDs []string) map[string]int {
	items := map[string]bool{}
	states := map[string]string{}
	for _, id := range sourceIDs {
		a := anchors[id]
		base, field, ok := strings.Cut(strings.TrimPrefix(a.Locator, "#/item_records/records/"), "/")
		if !strings.HasPrefix(a.Locator, "#/item_records/records/") || !ok || base == "" {
			continue
		}
		switch field {
		case "item":
			items[base] = true
		case "conformance":
			if a.Quote == nil {
				return nil
			}
			var state string
			switch strings.Join(strings.Fields(*a.Quote), "") {
			case "符合", "COMPLIANT":
				state = "CONFORM"
			case "部分符合", "PARTIALLY_COMPLIANT", "PARTIAL":
				state = "PARTIAL"
			case "不符合", "NONCOMPLIANT":
				state = "NONCONFORM"
			case "不适用", "NOT_APPLICABLE", "N/A":
				state = "NOT_APPLICABLE"
			}
			if state == "" || states[base] != "" && states[base] != state {
				return nil
			}
			states[base] = state
		}
	}
	if len(items) == 0 || len(items) != len(states) {
		return nil
	}
	counts := make(map[string]int, len(matrixViewStates))
	for row := range items {
		if states[row] == "" {
			return nil
		}
		counts[states[row]]++
	}
	return counts
}
