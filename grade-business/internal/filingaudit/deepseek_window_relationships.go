package filingaudit

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

const windowTableRelationsProtocol = "window-table-relations-v1"
const windowTableRelationsPrompt = "\nwindow.mergedTableContext 仅保留同一物理表中纵向合并格的原文标签。" +
	"按 table、column、columnSpan、anchorRow 和 rows 区分其作用范围。只读作后续行语境，" +
	"不能引用为后续行独立填写值，也不重复统计填报项。若 missingTableRelations 大于零，" +
	"表示部分关系无法从原文结构核实，相关字段保留待核。"

type windowMergedTableContext struct {
	Table      int      `json:"table"`
	AnchorRow  int      `json:"anchorRow"`
	Column     int      `json:"column"`
	ColumnSpan int      `json:"columnSpan"`
	Rows       []int    `json:"rows"`
	Text       []string `json:"text"`
}

type windowTableRow struct {
	table, row int
}

type windowTableCellPosition struct {
	windowTableRow
	column int
}

type windowMergeCell struct {
	position windowTableCellPosition
	span     int
	mode     string
	lastLine int

	valid, continuation bool
	text, locations     []string
}

type windowTableLinks map[windowTableRow][]*windowMergeCell
type windowTableLinksKey struct{}

// documentWindowTableLinks 用途 为可解析 DOCX 原件索引已识别的物理纵向合并关系。
// 参数 doc、masked 为当前单份原件及其顺序一致的脱敏行。
// 返回值 按物理表行组织的续行关系，含无法可靠回溯的关系。
// 仅处理带明确物理坐标的 DOCX，旧版 Word 等原有路径照常运行。
func documentWindowTableLinks(doc Document, masked []string) windowTableLinks {
	if doc.UnreadableReason != "" || !strings.EqualFold(filepath.Ext(doc.FileName), ".docx") {
		return nil
	}
	if !slices.ContainsFunc(doc.Lines, func(line Line) bool {
		return line.Structure != nil && line.Structure.VerticalMerge == "continue"
	}) {
		return nil
	}
	cells := make(map[windowTableCellPosition]*windowMergeCell)
	var ordered []*windowMergeCell
	numbers := documentPlatformNumbers(doc)
	for index, line := range doc.Lines {
		loc := line.Structure
		if loc == nil || loc.Table < 1 || loc.Row < 1 || loc.Column < 1 {
			continue
		}
		position := windowTableCellPosition{windowTableRow{loc.Table, loc.Row}, loc.Column}
		cell := cells[position]
		if cell == nil {
			cell = &windowMergeCell{position: position, span: max(1, loc.ColumnSpan),
				mode: loc.VerticalMerge, lastLine: index - 1, valid: true}
			cells[position] = cell
			ordered = append(ordered, cell)
		}
		cell.addLine(index, line, maskKnownPlatformNumbers(masked[index], numbers))
	}
	return linkWindowMergeCells(cells, ordered)
}

// addLine 用途 收集同一物理格的连续段落，识别跨度或结构冲突。
// 参数 index、line、text 为原始行号、结构行和对应脱敏原文。
// 返回值 无，结构异常时保留该处的不可核对标识。
func (cell *windowMergeCell) addLine(index int, line Line, text string) {
	loc := line.Structure
	cell.continuation = cell.continuation || loc.VerticalMerge == "continue"
	cell.valid = cell.valid && cell.mode == loc.VerticalMerge && cell.span == max(1, loc.ColumnSpan) &&
		cell.lastLine+1 == index && len(loc.Symbols) == 0 &&
		len(line.WordImages)+len(line.TopologyImages)+len(line.CertificateImages) == 0 &&
		!strings.ContainsRune(text, '�') && !strings.Contains(text, "〔Word 符号")
	cell.lastLine = index
	if text != "" {
		cell.text = append(cell.text, text)
		cell.locations = append(cell.locations, line.Location)
	}
}

// linkWindowMergeCells 用途 只沿同一物理表、同列同跨度的连续行查找起始单元格。
// 参数 cells、ordered 为完整原件中带坐标的单元格索引和原件格序列。
// 返回值 各续行对应的确定起点或缺口。
func linkWindowMergeCells(cells map[windowTableCellPosition]*windowMergeCell, ordered []*windowMergeCell) windowTableLinks {
	slices.SortFunc(ordered, func(a, b *windowMergeCell) int {
		return cmp.Or(cmp.Compare(a.position.table, b.position.table), cmp.Compare(a.position.row, b.position.row),
			cmp.Compare(a.position.column, b.position.column))
	})
	links := make(windowTableLinks)
	anchors := make(map[windowTableCellPosition]*windowMergeCell)
	for _, cell := range ordered {
		if !cell.continuation {
			continue
		}
		previous := cell.position
		previous.row--
		var anchor *windowMergeCell
		if prior := cells[previous]; cell.valid && len(cell.text) == 0 &&
			prior != nil && prior.valid && prior.span == cell.span {
			if prior.mode == "restart" && len(prior.text) != 0 {
				anchor = prior
			} else {
				anchor = anchors[previous]
			}
		}
		links[cell.position.windowTableRow] = append(links[cell.position.windowTableRow], anchor)
		anchors[cell.position] = anchor
	}
	return links
}

// includeWindowTableRelations 用途 为当前窗口保留位于主证据范围之外的已解析纵向合并语境。
// 参数 meta、lines、sources、links 为窗口定位、计划主文、实际来源及单一原件的合并关系。
// 返回值 无。超出边界的关系会单列覆盖缺口，主文和原路由保持完整。
func includeWindowTableRelations(meta *reviewWindow, lines []Line, sources []preparedSource, links windowTableLinks) {
	const maxMergedAnchors = 16
	const maxMergedWireBytes = 4 << 10

	seenRows := make(map[windowTableRow]bool)
	visibleAnchors := make(map[*windowMergeCell]bool)
	anchorIndexes := make(map[windowTableCellPosition]int)
	for _, line := range lines {
		if line.Structure == nil {
			continue
		}
		row := windowTableRow{line.Structure.Table, line.Structure.Row}
		if seenRows[row] {
			continue
		}
		seenRows[row] = true
		for _, anchor := range links[row] {
			if anchor == nil {
				meta.MissingTableRelations++
				continue
			}
			visible, checked := visibleAnchors[anchor]
			if !checked {
				visible = anchor.inWindow(sources)
				visibleAnchors[anchor] = visible
			}
			if visible {
				continue
			}
			if index, ok := anchorIndexes[anchor.position]; ok {
				cell := &meta.MergedTableContext[index]
				cell.Rows = append(cell.Rows, row.row)
				continue
			}
			anchorIndexes[anchor.position] = len(meta.MergedTableContext)
			meta.MergedTableContext = append(meta.MergedTableContext, windowMergedTableContext{
				Table: anchor.position.table, AnchorRow: anchor.position.row, Column: anchor.position.column,
				ColumnSpan: anchor.span, Rows: []int{row.row}, Text: anchor.text})
		}
	}
	wire, _ := json.Marshal(meta.MergedTableContext)
	if len(meta.MergedTableContext) > maxMergedAnchors || len(wire) > maxMergedWireBytes {
		meta.MissingTableRelations += meta.mergedTableRelationCount()
		meta.MergedTableContext = nil
	}
}

// inWindow 用途 检查起始格每个需要阅读的原始段落均在当前实际主来源表。
// 参数 sources 为窗口实际可引用的主文来源。
// 返回值 起始格的同表同位置原文全部存在时为真，无需作为辅助语境重发。
func (cell *windowMergeCell) inWindow(sources []preparedSource) bool {
	for index, text := range cell.text {
		if !slices.ContainsFunc(sources, func(source preparedSource) bool {
			loc := source.Prompt.Structure
			return loc != nil && loc.Table == cell.position.table && loc.Row == cell.position.row &&
				loc.Column == cell.position.column && source.Ref.Location == cell.locations[index] && source.Prompt.Text == text
		}) {
			return false
		}
	}
	return true
}

// mergedTableRelationCount 用途 计算窗口辅助语境涵盖的实体续行关系数。
// 参数 无，meta 为窗口及按物理起始格去重后的语境。
// 返回值 当前请求中关联到各续行的关系数。
func (meta reviewWindow) mergedTableRelationCount() int {
	count := 0
	for _, context := range meta.MergedTableContext {
		count += len(context.Rows)
	}
	return count
}

// hasTableRelationships 用途 判断本窗口是否采用新关系协议。
// 参数 无，meta 为窗口发送候选及已知缺口。
// 返回值 有补充语境或无法确定的已识别关系时为真。
func (meta reviewWindow) hasTableRelationships() bool {
	return len(meta.MergedTableContext) != 0 || meta.MissingTableRelations != 0
}

// addWindowTableRelationshipPrompt 用途 为实际携带合并关系的请求说明辅助语境的证据边界。
// 参数 wire、meta 为原有模型载荷、窗口关系及覆盖缺口。
// 返回值 保留原请求全部字段的模型载荷或序列化错误。
func addWindowTableRelationshipPrompt(wire []byte, meta reviewWindow) ([]byte, error) {
	if !meta.hasTableRelationships() {
		return wire, nil
	}
	var request completionInput
	if err := json.Unmarshal(wire, &request); err != nil {
		return nil, err
	}
	if len(request.Messages) == 0 {
		return nil, modelInvalid
	}
	prompt, ok := request.Messages[0].Content.(string)
	if !ok {
		return nil, modelInvalid
	}
	request.Messages[0].Content = prompt + windowTableRelationsPrompt
	return json.Marshal(request)
}

// withWindowTableLinks 用途 在各窗口之间复用一次解析得到的同原件物理关系索引。
// 参数 ctx、doc、masked 为原件任务上下文、原件和脱敏行。
// 返回值 可在分段规划中查找物理关系的上下文。
func withWindowTableLinks(ctx context.Context, doc Document, masked []string) context.Context {
	return context.WithValue(ctx, windowTableLinksKey{}, documentWindowTableLinks(doc, masked))
}
