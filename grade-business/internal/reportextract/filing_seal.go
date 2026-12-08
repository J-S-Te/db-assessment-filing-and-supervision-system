package reportextract

import (
	"bytes"
	"context"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"time"
)

// FilingRedSeal 用途 从已定位的落款页提取圆形红章候选及局部印文字样。
// 参数 ctx、source 为本机 OCR 上下文和有界页面图像。
// 返回值 OCR 印文、左上原点归一坐标 [ymin,xmin,ymax,xmax] 与是否取得候选。
func FilingRedSeal(ctx context.Context, source []byte) (string, [4]float64, bool) {
	var location [4]float64
	img, _, err := image.Decode(bytes.NewReader(source))
	if err != nil {
		return "", location, false
	}
	region := redStampRegion(img)
	if region.Empty() {
		return "", location, false
	}
	col, row := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	location = [4]float64{float64(region.Min.Y) / row, float64(region.Min.X) / col,
		float64(region.Max.Y) / row, float64(region.Max.X) / col}
	crop := image.NewGray(image.Rect(0, 0, region.Dx(), region.Dy()))
	for y := range region.Dy() {
		for x := range region.Dx() {
			value := color.Gray{Y: 255}
			if redStampPixel(img.At(x+region.Min.X, y+region.Min.Y)) {
				value.Y = 0
			}
			crop.SetGray(x, y, value)
		}
	}
	var raw bytes.Buffer
	if png.Encode(&raw, crop) != nil {
		return "", location, true
	}
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	text, _ := FilingImageText(deadline, raw.Bytes())
	return text, location, true
}

// redStampPixel 用途 识别红色印泥像素并排除灰阶或浅背景。
// 参数 pixel 为当前像素。
// 返回值 明显红色时为真。
func redStampPixel(pixel color.Color) bool {
	r, g, b, _ := pixel.RGBA()
	return r > 0x4300 && r*3 > max(g, b)*4 && r-min(r, max(g, b)) > 0x2300
}

// redStampRegion 用途 以 4 像素网格连通域定位有圆周覆盖的红色圆形或近圆椭圆形区域。
// 参数 img 为有界签署页图像。
// 返回值 最大的有效印章候选框；无候选时为空。
func redStampRegion(img image.Image) image.Rectangle {
	const grid = 4
	width, height := img.Bounds().Dx()/grid, img.Bounds().Dy()/grid
	if width < 12 || height < 12 || width*height > 300_000 {
		return image.Rectangle{}
	}
	mask := make([]bool, width*height)
	for y := range height * grid {
		for x := range width * grid {
			if redStampPixel(img.At(x, y)) {
				mask[(y/grid)*width+x/grid] = true
			}
		}
	}
	var largest image.Rectangle
	for cell := range mask {
		if !mask[cell] {
			continue
		}
		cells, bounds := stampComponent(mask, width, height, cell)
		if !roundStampCells(cells, bounds) {
			continue
		}
		if bounds.Dx()*bounds.Dy()*grid*grid > largest.Dx()*largest.Dy() {
			largest = image.Rect(bounds.Min.X*grid, bounds.Min.Y*grid, bounds.Max.X*grid, bounds.Max.Y*grid)
		}
	}
	return largest
}

// stampComponent 用途 搜集同一局部红印连通域并计算逻辑边界。
// 参数 mask、width、height、start 为会被消费的像素网格、尺寸和起点。
// 返回值 红色网格位置和最小边界框。
func stampComponent(mask []bool, width, height, start int) ([]image.Point, image.Rectangle) {
	origin := image.Pt(start%width, start/width)
	points := []image.Point{origin}
	mask[start] = false
	bounds := image.Rectangle{Min: origin, Max: origin.Add(image.Pt(1, 1))}
	for i := 0; i < len(points); i++ {
		point := points[i]
		bounds = bounds.Union(image.Rectangle{Min: point, Max: point.Add(image.Pt(1, 1))})
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				neighbor := point.Add(image.Pt(dx, dy))
				if !neighbor.In(image.Rect(0, 0, width, height)) {
					continue
				}
				index := neighbor.Y*width + neighbor.X
				if mask[index] {
					mask[index] = false
					points = append(points, neighbor)
				}
			}
		}
	}
	return points, bounds
}

// roundStampCells 用途 排除线条、宽横幅及四角涂满的红色标识。
// 参数 cells、bounds 为同一个红色连通域及边界。
// 返回值 具有近圆比例和足够边缘角度覆盖时为真。
func roundStampCells(cells []image.Point, bounds image.Rectangle) bool {
	width, height := bounds.Dx(), bounds.Dy()
	if min(width, height) < 10 || max(width, height) > 140 || min(width, height)*3 < max(width, height)*2 {
		return false
	}
	var arc [8]bool
	outside := 0
	for _, point := range cells {
		x := 2*(float64(point.X-bounds.Min.X)+.5)/float64(width) - 1
		y := 2*(float64(point.Y-bounds.Min.Y)+.5)/float64(height) - 1
		radius := x*x + y*y
		if radius > 1.24 {
			outside++
		} else if radius > .55 {
			bin := int((math.Atan2(y, x) + math.Pi) * 4 / math.Pi)
			arc[bin%len(arc)] = true
		}
	}
	covered := 0
	for _, seen := range arc {
		if seen {
			covered++
		}
	}
	return covered >= 7 && outside*8 < len(cells)
}
