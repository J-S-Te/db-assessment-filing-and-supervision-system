package reportextract

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strings"

	"grade-business/internal/filingaudit"
)

type filingPDFBoxPage struct {
	Width  float64            `xml:"width,attr"`
	Height float64            `xml:"height,attr"`
	Lines  []filingPDFBoxLine `xml:"flow>block>line"`
}

type filingPDFBoxLine struct {
	XMin  float64  `xml:"xMin,attr"`
	YMin  float64  `xml:"yMin,attr"`
	XMax  float64  `xml:"xMax,attr"`
	YMax  float64  `xml:"yMax,attr"`
	Words []string `xml:"word"`
}

// AttachFilingPDFBoxes 用途 为在同一 PDF 页上唯一吻合的实际文本行补充原件坐标。
// 参数 ctx、source、lines 为预提取上下文、已打开的 PDF 和现有逐页文本。
// 返回值 文本数据仍可用于审核时为空，工具或输入问题返回错误。
func AttachFilingPDFBoxes(ctx context.Context, source io.ReadSeeker, lines []filingaudit.Line) error {
	raw, err := runPDFTool(ctx, "pdftotext", source, 24<<20, errPDFUnavailable, "-bbox-layout", "-enc", "UTF-8", "-", "-")
	if err != nil {
		return fmt.Errorf("提取备案 PDF 文字坐标: %w", err)
	}
	var layout struct {
		Pages []filingPDFBoxPage `xml:"body>doc>page"`
	}
	if err := xml.Unmarshal(raw, &layout); err != nil {
		return fmt.Errorf("读取备案 PDF 文字坐标: %w", err)
	}
	if len(layout.Pages) == 0 || len(layout.Pages) > maxPDFPages {
		return errDocument
	}
	stampUniquePDFBoxes(lines, layout.Pages)
	return nil
}

// stampUniquePDFBoxes 用途 按同页同字词将具备唯一物理出处的原文与 BBox 配对。
// 参数 lines、pages 为原解析行及同一次读取获得的 PDF 版式。
// 返回值 无，重复文字或非法坐标不填充。
func stampUniquePDFBoxes(lines []filingaudit.Line, pages []filingPDFBoxPage) {
	type key struct{ location, words string }
	index := make(map[key]filingaudit.PDFEvidenceAnchor)
	for i, page := range pages {
		location := fmt.Sprintf("第 %d 页", i+1)
		for _, line := range page.Lines {
			k := key{location, strings.Join(strings.Fields(strings.Join(line.Words, " ")), "")}
			if _, found := index[k]; found || !validFilingPDFBox(page, line) {
				index[k] = filingaudit.PDFEvidenceAnchor{}
				continue
			}
			index[k] = filingaudit.PDFEvidenceAnchor{Page: i + 1,
				BBox: [4]float64{line.XMin, page.Height - line.YMax, line.XMax, page.Height - line.YMin},
				Normalized: filingaudit.PDFNormalizedEvidenceAnchor{Page: i + 1, BBox: [4]float64{
					line.YMin / page.Height, line.XMin / page.Width, line.YMax / page.Height, line.XMax / page.Width,
				}}}
		}
	}
	for i := range lines {
		line := &lines[i]
		line.PDFAnchor = index[key{line.Location, strings.Join(strings.Fields(line.Text), "")}]
	}
}

// validFilingPDFBox 用途 验证原件坐标均有限，且矩形在页面边界内有实际面积。
// 参数 page、line 为 PDF 工具给出的页面及文字行版式。
// 返回值 原始坐标可以安全转换到 PDF 用户坐标系时为真。
func validFilingPDFBox(page filingPDFBoxPage, line filingPDFBoxLine) bool {
	for _, n := range []float64{page.Width, page.Height, line.XMin, line.XMax, line.YMin, line.YMax} {
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
	}
	return line.XMin >= 0 && line.YMin >= 0 && line.XMax > line.XMin && line.YMax > line.YMin &&
		line.XMax <= page.Width && line.YMax <= page.Height
}
