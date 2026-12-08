package reportextract

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"time"

	"grade-business/internal/filingaudit"
)

// FilingImageText 使用本机 Tesseract 读取有界图像中的中英文稀疏标签。
// 参数 ctx 为任务上下文，image 为已校验格式和尺寸的报告图片。
// 返回值 图中文字或本地工具、执行超时或输出边界错误。
func FilingImageText(ctx context.Context, image []byte) (string, error) {
	result, err := cachedFilingImageOCR(ctx, image, "sparse-text", func() (filingImageOCRResult, error) {
		deadline, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if err := requireOCRLanguages(deadline); err != nil {
			return filingImageOCRResult{}, err
		}
		text, err := runPDFTool(deadline, "tesseract", bytes.NewReader(image), 16<<10, errOCRUnavailable,
			"stdin", "stdout", "-l", ocrLanguages, "--psm", "11", "--dpi", "150")
		return filingImageOCRResult{data: bytes.TrimSpace(text)}, err
	})
	return string(result.data), err
}

// FilingImageTextFailure 将本机图像转写错误转换成可展示的受控原因。
// 参数 err 为本机图像转写返回的错误。
// 返回值 依赖、期限或执行失败的中文说明，成功时为空。
func FilingImageTextFailure(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errOCRUnavailable):
		return "本机 OCR 缺少 Tesseract 或所需的中英文语言包"
	case errors.Is(err, errPDFTimeout), errors.Is(err, context.DeadlineExceeded):
		return "本机拓扑 OCR 超时"
	case errors.Is(err, context.Canceled):
		return "本机拓扑 OCR 已取消"
	default:
		return "本机拓扑 OCR 执行失败"
	}
}

// FilingPDFText 读取备案 PDF 的文字层与物理页，不对图形补写内容。
// 参数 ctx 控制提取期限，file 为有界受控材料，可重复读。
// 返回值 按物理页排序的文字，或格式和工具错误。
func FilingPDFText(ctx context.Context, file io.ReadSeeker) ([]string, error) {
	pages, err := readPDFText(ctx, file)
	if err != nil {
		return nil, err
	}
	text := make([]string, 0, len(pages))
	for _, page := range pages {
		text = append(text, page.text)
	}
	return text, nil
}

// FilingPDFImages 渲染首尾页和相邻的签章页，保留可复查的物理页码。
// 参数 ctx、file 为限定执行上下文和可重复读的有效 PDF 材料。
// 返回值 能在资源边界内生成的原件页面图像。
func FilingPDFImages(ctx context.Context, file io.ReadSeeker) []filingaudit.Image {
	metadata, err := runPDFTool(ctx, "pdfinfo", file, 64<<10, errPDFUnavailable, "-")
	if err != nil {
		return nil
	}
	last := pdfPageCount(string(metadata))
	if last < 1 || last > maxPDFPages {
		return nil
	}
	pages := []int{last}
	if last > 1 {
		pages = append(pages, 1)
	}
	if last > 2 {
		pages = append(pages, last-1)
	}
	images := make([]filingaudit.Image, 0, len(pages))
	for _, page := range pages {
		n := strconv.Itoa(page)
		data, err := runPDFTool(ctx, "pdftoppm", file, 2<<20, errPDFUnavailable,
			"-jpeg", "-f", n, "-l", n, "-singlefile", "-scale-to", "1600", "-")
		if err == nil && bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
			images = append(images, filingaudit.Image{Location: "第 " + n + " 页",
				MIME: "image/jpeg", Data: data})
		}
	}
	return images
}

// FilingPDFPageImage 用途为按物理页渲染原件中的一个已批准页面。
// 参数 ctx、file 为限定执行上下文和可重复读的 PDF，page 是从 1 开始的物理页码。
// 返回值 资源范围内的 JPEG 页面和渲染是否成功。
func FilingPDFPageImage(ctx context.Context, file io.ReadSeeker, page int) (filingaudit.Image, bool) {
	if page < 1 || page > maxPDFPages {
		return filingaudit.Image{}, false
	}
	number := strconv.Itoa(page)
	data, err := runPDFTool(ctx, "pdftoppm", file, 2<<20, errPDFUnavailable,
		"-jpeg", "-f", number, "-l", number, "-singlefile", "-scale-to", "1600", "-")
	if err != nil || !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return filingaudit.Image{}, false
	}
	return filingaudit.Image{Location: "第 " + number + " 页", MIME: "image/jpeg", Data: data}, true
}
