package filingaudit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

const maxVisionImageBytes = 2 << 20

// VisionRegion 将批准外送的区域限定到具体原件摘要、规则和裁切范围。
type VisionRegion struct {
	SHA256           string       `json:"sha256"`
	RuleID           string       `json:"rule_id"`
	Question         string       `json:"question"`
	PDFPage          int          `json:"pdf_page,omitempty"`
	WordImage        string       `json:"word_image,omitempty"`
	WordImageSHA256  string       `json:"word_image_sha256,omitempty"`
	DOCParagraph     int          `json:"doc_paragraph,omitempty"`
	ImageWidth       int          `json:"image_width"`
	ImageHeight      int          `json:"image_height"`
	Crop             VisionRect   `json:"crop"`
	Redactions       []VisionRect `json:"redactions,omitempty"`
	OCROriginalImage bool         `json:"ocr_original_image,omitempty"`
}

// VisionRect 表示像素矩形。脱敏矩形以裁切后图像左上角为原点。
type VisionRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// VisionImageReader 从匹配摘要的原件读取受控的 PDF 物理页、DOCX 或旧版 DOC 内嵌图片。
type VisionImageReader func(context.Context, VisionRegion) (Image, bool)

// ApprovedVisualImages 用途 验证原件摘要和图像用途，生成部署方批准的视觉或 OCR 输入。
// 参数 ctx、source、size 为读取上下文和真实原件，read 按批准配置读取图像。
// 返回值 可用于指定用途的图像。原图只保存在内部 OCR 输入中。
func (d *DeepSeek) ApprovedVisualImages(ctx context.Context, source io.ReaderAt, size int64,
	read VisionImageReader,
) []Image {
	var images []Image
	d.VisitApprovedVisualImages(ctx, source, size, read, func(_ VisionRegion, approved Image, ok bool) {
		if ok {
			images = append(images, approved)
		}
	})
	return images
}

// VisitApprovedVisualImages 用途 逐一读取绑定原件摘要的批准图片和配置中的图像用途。
// 参数 ctx、source、size 为读取上下文和原件，read 读取批准位置，visit 接收区域及其成功状态。
// 返回值 无，分别输出裁切视觉输入和明确获准的原图 OCR 输入。
func (d *DeepSeek) VisitApprovedVisualImages(ctx context.Context, source io.ReaderAt, size int64,
	read VisionImageReader, visit func(VisionRegion, Image, bool),
) {
	if d == nil || len(d.config.VisionRegions) == 0 || size <= 0 || size > 80<<20 || ctx.Err() != nil {
		return
	}
	hash := sha256.New()
	if count, err := io.Copy(hash, io.NewSectionReader(source, 0, size)); err != nil || count != size {
		return
	}
	fingerprint := hex.EncodeToString(hash.Sum(nil))
	for _, region := range d.config.VisionRegions {
		if region.SHA256 != fingerprint || ctx.Err() != nil ||
			region.DOCParagraph == 0 && region.OCROriginalImage &&
				region.Crop == (VisionRect{}) && d.recognizeImageText == nil {
			continue
		}
		full, readOK := read(ctx, region)
		if !readOK {
			visit(region, Image{}, false)
			continue
		}
		approved, ok := d.prepareApprovedVisionImage(full, region)
		visit(region, approved, ok)
	}
}

// validateVisionRegions 用途为拒绝未绑定原件、读取位置不明确或像素范围无效的批准配置。
// 参数 regions 为部署参数中明确配置的局部图列表。
// 返回值 审批配置错误，所有区域可用时为空。
func validateVisionRegions(regions []VisionRegion) error {
	if len(regions) > 32 {
		return errors.New("视觉核验最多配置 32 个已批准区域")
	}
	counts := make(map[string]int)
	for _, region := range regions {
		digest, err := hex.DecodeString(region.SHA256)
		counts[region.SHA256]++
		if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != region.SHA256 ||
			counts[region.SHA256] > 3 || !HasRule(region.RuleID) ||
			strings.TrimSpace(region.Question) == "" || utf8.RuneCountInString(region.Question) > 240 ||
			!validVisionLocation(region) || !validVisionImageDigest(region) || !validVisionRegionInput(region) {
			return errors.New("视觉区域须指定有效的原件摘要、规则、位置，以及裁切或拓扑原图 OCR 用途")
		}
	}
	return nil
}

// validVisionImageDigest 用途 验证转换后重新批准的图片原始字节摘要。
// 参数 region 为一项视觉审批。
// 返回值 未配置摘要或符合 Word 图片有效 SHA-256 格式时为真。
func validVisionImageDigest(region VisionRegion) bool {
	if region.WordImageSHA256 == "" {
		return true
	}
	image, err := hex.DecodeString(region.WordImageSHA256)
	return region.WordImage != "" && err == nil && len(image) == sha256.Size &&
		hex.EncodeToString(image) == region.WordImageSHA256
}

// validVisionLocation 用途为限定每个批准区域只使用一个可复核的原件定位。
// 参数 region 为部署方批准的局部图片区域。
// 返回值 有唯一可识别的本地原件位置时为真。
func validVisionLocation(region VisionRegion) bool {
	if region.DOCParagraph != 0 {
		return region.RuleID == "assets" && region.PDFPage == 0 && region.WordImage == "" &&
			region.DOCParagraph > 0 && region.DOCParagraph <= 10000
	}
	if region.WordImage == "" {
		return region.PDFPage > 0 && region.PDFPage <= 10000
	}
	if region.PDFPage != 0 || path.Base(region.WordImage) != region.WordImage ||
		len(region.WordImage) > 128 || strings.ContainsAny(region.WordImage, "\\\x00\r\n") {
		return false
	}
	switch strings.ToLower(path.Ext(region.WordImage)) {
	case ".jpg", ".jpeg", ".png":
		return true
	}
	return false
}

// validVisionRegionInput 用途 按配置的使用范围分别检查裁切图和拓扑原图 OCR。
// 参数 region 为绑定原件的图像审批配置。
// 返回值 已配置有效视觉裁切或独立拓扑原图 OCR 用途时为真。
func validVisionRegionInput(region VisionRegion) bool {
	if !region.OCROriginalImage {
		return validVisionCrop(region)
	}
	if region.RuleID != "assets" {
		return false
	}
	if region.Crop != (VisionRect{}) {
		return validVisionCrop(region)
	}
	return len(region.Redactions) == 0 &&
		(region.ImageWidth == 0 && region.ImageHeight == 0 ||
			validVisionImageSize(region.ImageWidth, region.ImageHeight))
}

// validVisionImageSize 用途 限定已批准图像的最大解码尺寸。
// 参数 width、height 为从配置或文件头取得的像素尺寸。
// 返回值 宽高均在可处理范围内时为真。
func validVisionImageSize(width, height int) bool {
	return width >= 1 && height >= 1 && width <= 5000 && height <= 5000
}

// prepareApprovedVisionImage 用途 为同一张获批图片分别准备视觉和文字识别所需的数据。
// 参数 original、region 为从实际位置读取的原图和已绑定的用途配置。
// 返回值 裁切视觉输入或独立的原图 OCR 输入及其可用状态。
func (d *DeepSeek) prepareApprovedVisionImage(original Image, region VisionRegion) (Image, bool) {
	var approved Image
	if region.Crop != (VisionRect{}) {
		var ok bool
		approved, ok = cropApprovedRegion(original, region)
		if !ok {
			return Image{}, false
		}
	}
	if !region.OCROriginalImage || d.recognizeImageText == nil || !validOriginalOCRImage(original, region) {
		return approved, approved.Approved
	}
	if !approved.Approved {
		approved = Image{Approved: true, Topology: true, RuleID: region.RuleID,
			Question: maskPersonalData(region.Question), Location: original.Location}
	}
	approved.originalOCRImage = original.Data
	approved.OCRImageDigest = usageDigest(original.Data)
	return approved, true
}

// validOriginalOCRImage 用途 校验已定位到网络拓扑的整图边界，保留图片原有编码。
// 参数 original、region 为原件图片与其整图 OCR 审批。
// 返回值 匹配用图、格式和资源上限时为真。
func validOriginalOCRImage(original Image, region VisionRegion) bool {
	if region.RuleID != "assets" || !original.Topology || original.Location == "" ||
		len(original.Data) == 0 || len(original.Data) > maxVisionImageBytes {
		return false
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(original.Data))
	if err != nil || !validVisionImageSize(config.Width, config.Height) ||
		(format != "png" && format != "jpeg") {
		return false
	}
	return region.ImageWidth == 0 && region.ImageHeight == 0 ||
		region.ImageWidth == config.Width && region.ImageHeight == config.Height
}

// validVisionCrop 用途为检查渲染尺寸、裁切区域及黑色遮盖区域。
// 参数 region 为部署方批准的原图尺寸和矩形列表。
// 返回值 所有矩形都落在对应图像边界且满足大小限制时为真。
func validVisionCrop(region VisionRegion) bool {
	if !validVisionImageSize(region.ImageWidth, region.ImageHeight) ||
		region.Crop.Width > 2048 || region.Crop.Height > 2048 || len(region.Redactions) > 32 ||
		!region.Crop.inside(region.ImageWidth, region.ImageHeight) {
		return false
	}
	for _, rect := range region.Redactions {
		if !rect.inside(region.Crop.Width, region.Crop.Height) {
			return false
		}
	}
	return true
}

// inside 用途为判断像素矩形是否完全包含于指定图像中。
// 参数 width、height 为被检查图像的实际宽度及高度。
// 返回值 矩形非空且落在图像内时为真。
func (rect VisionRect) inside(width, height int) bool {
	return rect.X >= 0 && rect.Y >= 0 && rect.Width > 0 && rect.Height > 0 &&
		rect.X <= width-rect.Width && rect.Y <= height-rect.Height
}

// cropApprovedRegion 用途为提取批准区域并在编码前以实色覆盖敏感像素。
// 参数 original 为原始渲染，region 为与原件摘要绑定的批准坐标及遮盖区。
// 返回值 仅含选定像素的 PNG，以及能否安全裁切。
func cropApprovedRegion(original Image, region VisionRegion) (Image, bool) {
	if len(original.Data) == 0 || len(original.Data) > maxVisionImageBytes || !validVisionCrop(region) {
		return Image{}, false
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(original.Data))
	if err != nil || config.Width != region.ImageWidth || config.Height != region.ImageHeight {
		return Image{}, false
	}
	decoded, _, err := image.Decode(bytes.NewReader(original.Data))
	if err != nil {
		return Image{}, false
	}
	crop := region.Crop
	result := image.NewRGBA(image.Rect(0, 0, crop.Width, crop.Height))
	draw.Draw(result, result.Bounds(), decoded, decoded.Bounds().Min.Add(image.Pt(crop.X, crop.Y)), draw.Src)
	for _, rect := range region.Redactions {
		bounds := image.Rect(rect.X, rect.Y, rect.X+rect.Width, rect.Y+rect.Height)
		draw.Draw(result, bounds, image.NewUniform(color.Black), image.Point{}, draw.Src)
	}
	var data bytes.Buffer
	if png.Encode(&data, result) != nil || data.Len() > maxVisionImageBytes {
		return Image{}, false
	}
	var anchor PDFEvidenceAnchor
	if region.PDFPage > 0 {
		width, height := float64(region.ImageWidth), float64(region.ImageHeight)
		anchor.Page = region.PDFPage
		anchor.Normalized = PDFNormalizedEvidenceAnchor{Page: region.PDFPage, BBox: [4]float64{
			float64(crop.Y) / height, float64(crop.X) / width,
			float64(crop.Y+crop.Height) / height, float64(crop.X+crop.Width) / width,
		}}
	}
	return Image{Approved: true, Topology: original.Topology, RuleID: region.RuleID, Question: maskPersonalData(region.Question),
		CertificateTechnology: original.CertificateTechnology, PDFAnchor: anchor,
		Location: fmt.Sprintf("%s · %s 图像区域 (%d,%d %d×%d)", original.Location, region.RuleID,
			crop.X, crop.Y, crop.Width, crop.Height), MIME: "image/png", Data: data.Bytes()}, true
}
