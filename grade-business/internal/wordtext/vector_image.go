package wordtext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"grade-business/internal/localwork"
)

const maxVectorImageBytes = 8 << 20

// ConvertVectorImageToPNG 用途 将 DOCX 内的 EMF/WMF 媒体通过 LibreOffice 转为标准 PNG。
// 参数 ctx、data、name 为任务、原始媒体字节及带扩展名的媒体名。
// 返回值 有界 PNG 字节或转换错误；缺少 soffice 时返回可识别的降级错误。
func ConvertVectorImageToPNG(ctx context.Context, data []byte, name string) ([]byte, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".emf" && ext != ".wmf" {
		return nil, ErrInvalid
	}
	if len(data) == 0 || len(data) > maxVectorImageBytes {
		return nil, ErrInvalid
	}
	binary, err := exec.LookPath("soffice")
	if err != nil {
		return nil, ErrDOCConverterUnavailable
	}
	dir, err := os.MkdirTemp("", "filing-vector-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "image"+ext)
	if err := os.WriteFile(input, data, 0600); err != nil {
		return nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	outputDir := filepath.Join(dir, "out")
	if err := os.Mkdir(outputDir, 0700); err != nil {
		return nil, err
	}
	command := localwork.CommandContext(bounded, binary, "--headless", "--norestore", "--convert-to", "png", "--outdir", outputDir, input)
	command.Dir = dir
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir}
	if err := command.Run(); err != nil {
		if bounded.Err() != nil {
			return nil, bounded.Err()
		}
		return nil, fmt.Errorf("LibreOffice 转换矢量图: %w", err)
	}
	files, err := filepath.Glob(filepath.Join(outputDir, "*.png"))
	if err != nil || len(files) != 1 {
		return nil, errors.New("LibreOffice 未生成唯一 PNG")
	}
	file, err := os.Open(files[0])
	if err != nil {
		return nil, err
	}
	defer file.Close()
	pngData, err := io.ReadAll(io.LimitReader(file, 2<<20+1))
	if err != nil || len(pngData) == 0 || len(pngData) > 2<<20 {
		return nil, errors.New("转换后的 PNG 超出限制")
	}
	config, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil || config.Width < 20 || config.Height < 20 || config.Width > 5000 || config.Height > 5000 {
		return nil, errors.New("转换后的 PNG 尺寸无效")
	}
	return pngData, nil
}

// IsVectorImageData 用途 通过扩展名及文件头识别 EMF/WMF，避免把普通图片误当矢量图。
func IsVectorImageData(name string, data []byte) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".emf" && ext != ".wmf" || len(data) < 4 {
		return false
	}
	return ext == ".emf" && bytes.Equal(data[:4], []byte{1, 0, 0, 0}) ||
		ext == ".wmf" && (bytes.Equal(data[:4], []byte{1, 0, 9, 0}) ||
			bytes.Equal(data[:4], []byte{0xD7, 0xCD, 0xC6, 0x9A}))
}
