package wordtext

import "testing"

func TestExpandTableGridHorizontalAndVerticalMerge(t *testing.T) {
	rows := [][]TableCell{
		{{Text: "单位名称", ColumnSpan: 2, DirectFill: "FF112233", Paragraph: 1},
			{Text: "甲单位", Paragraph: 1}},
		{{Text: "信用代码", VerticalMerge: "restart", Paragraph: 2}, {Text: "9133", Paragraph: 2}, {Text: "备注", Paragraph: 2}},
		{{Text: "", VerticalMerge: "continue", Paragraph: 3}, {Text: "续行", Paragraph: 3}, {Text: "", Paragraph: 3}},
	}
	grid := expandTableGrid(rows)
	if len(grid) != 3 || len(grid[0]) != 3 {
		t.Fatalf("网格尺寸错误：%+v", grid)
	}
	if grid[0][0].Text != "单位名称" || grid[0][0].ColumnSpan != 2 || !grid[0][1].Continuation {
		t.Fatalf("横向合并展开错误：%+v", grid[0])
	}
	if !grid[2][0].Continuation || grid[2][0].OriginRow != 2 || grid[1][0].RowSpan != 2 || grid[0][0].Shading != "FF112233" {
		t.Fatalf("纵向合并或底纹丢失：%+v", grid)
	}
}
