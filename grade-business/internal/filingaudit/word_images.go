package filingaudit

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"path"
	"strings"

	"grade-business/internal/wordtext"
)

// decodeWordImage 校验原始内嵌图片的媒体类型、解压大小和尺寸。
// 参数 file 为同一 Word 归档中的候选图片。
// 返回值 有界图片和读取是否成功。
func decodeWordImage(file *zip.File) (Image, bool) {
	const limit = 2 << 20
	if file.UncompressedSize64 == 0 || file.UncompressedSize64 > limit {
		return Image{}, false
	}
	reader, err := file.Open()
	if err != nil {
		return Image{}, false
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil || len(raw) > limit {
		return Image{}, false
	}
	if wordtext.IsVectorImageData(file.Name, raw) {
		pngData, err := wordtext.ConvertVectorImageToPNG(context.Background(), raw,
			strings.ToLower(path.Ext(file.Name)))
		if err != nil {
			return Image{}, false
		}
		config, err := png.DecodeConfig(bytes.NewReader(pngData))
		if err != nil || config.Width < 20 || config.Height < 20 ||
			config.Width > 5000 || config.Height > 5000 {
			return Image{}, false
		}
		return Image{Location: "内嵌图像 " + path.Base(file.Name), MIME: "image/png", Data: pngData}, true
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width < 20 || config.Height < 20 ||
		config.Width > 5000 || config.Height > 5000 || (format != "jpeg" && format != "png") {
		return Image{}, false
	}
	return Image{Location: "内嵌图像 " + path.Base(file.Name), MIME: "image/" + format, Data: raw}, true
}

// FilingWordImage 用途为读取已批准名称指向的单张 DOCX 内嵌图片。
// 参数 source、size 为受控原件，name 为批准配置中的媒体文件名。
// 返回值 匹配的有界图像，及能否定位并读取的状态。
func FilingWordImage(source io.ReaderAt, size int64, name string) (Image, bool) {
	if name == "" || path.Base(name) != name {
		return Image{}, false
	}
	archive, err := zip.NewReader(source, size)
	if err != nil {
		return Image{}, false
	}
	var candidate *zip.File
	for _, file := range archive.File {
		if file.Name == "word/media/"+name {
			if candidate != nil {
				return Image{}, false
			}
			candidate = file
		}
	}
	if candidate == nil {
		return Image{}, false
	}
	return decodeWordImage(candidate)
}
