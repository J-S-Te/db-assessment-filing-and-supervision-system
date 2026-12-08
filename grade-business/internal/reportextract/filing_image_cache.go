package reportextract

import (
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"time"

	"grade-business/internal/localwork"
)

type filingImageOCRKey struct {
	digest                 [sha256.Size]byte
	mode, binary, tessdata string
}

type filingImageOCRResult struct {
	data    []byte
	regions int
}

var filingImageOCR = localwork.NewCache[filingImageOCRKey, filingImageOCRResult](8<<20, 128, 10*time.Minute)

// cachedFilingImageOCR 用途 以实际图片字节和识别模式合并本机 OCR，复用已处理结果。
// 参数 ctx、source、mode、run 为任务上下文、原图、用途标识和原执行逻辑。
// 返回值 只读的识别结果；工具或任务失败可重新执行。
func cachedFilingImageOCR(ctx context.Context, source []byte, mode string,
	run func() (filingImageOCRResult, error),
) (filingImageOCRResult, error) {
	if len(source) == 0 || len(source) > 2<<20 {
		return filingImageOCRResult{}, errDocument
	}
	binary, err := exec.LookPath("tesseract")
	if err != nil {
		return filingImageOCRResult{}, errOCRUnavailable
	}
	key := filingImageOCRKey{digest: sha256.Sum256(source), mode: mode, binary: binary,
		tessdata: os.Getenv("TESSDATA_PREFIX")}
	return filingImageOCR.Compute(ctx, key, func() (filingImageOCRResult, int, error) {
		result, err := run()
		return result, len(result.data) + 192, err
	})
}
