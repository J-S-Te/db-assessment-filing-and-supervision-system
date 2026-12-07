package filingaudit

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
)

const reviewParseCacheLimit = 24 << 20
const reviewParseProtocol = "filing-original-parse-v2"

type reviewParseEntry struct {
	key   string
	lines []Line
	bytes int
}

type reviewParseCache struct {
	mu    sync.Mutex
	lru   list.List
	items map[string]*list.Element
	bytes int
}

// ParseReviewMaterial 用途 在重新读取同一备案同一版本时复用可定位的稳定解析产物。
// 参数 ctx、filing、name、source、size、pdf 为任务、已授权备案、原件、文件内容、大小和 PDF 解析器。
// 返回值 独立的原文结构副本，读取或解析错误原样返回。
func (d *DeepSeek) ParseReviewMaterial(ctx context.Context, filing, name string,
	source io.ReaderAt, size int64, pdf PDFText,
) ([]Line, error) {
	if d == nil || d.parseCache == nil || filing == "" || size <= 0 || size > reviewParseCacheLimit {
		return Parse(ctx, name, source, size, pdf)
	}
	digest := sha256.New()
	read, err := io.Copy(digest, io.NewSectionReader(source, 0, size))
	if err != nil || read != size {
		return Parse(ctx, name, source, size, pdf)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, _ := fingerprint(reviewParseProtocol, filing, strings.ToLower(path.Ext(name)), hex.EncodeToString(digest.Sum(nil)))
	if cached := d.parseCache.load(key); cached != nil {
		return cached, nil
	}
	lines, err := Parse(ctx, name, source, size, pdf)
	if err == nil && ctx.Err() == nil && len(lines) != 0 {
		d.parseCache.save(key, lines, int(size))
	}
	return lines, err
}

// load 用途 读取同一原件解析产物并返回可独立修改的副本。
// 参数 key 为备案和原件内容的摘要。
// 返回值 从解析器保留的结构，未命中时为空。
func (cache *reviewParseCache) load(key string) []Line {
	cache.mu.Lock()
	element := cache.items[key]
	if element == nil {
		cache.mu.Unlock()
		return nil
	}
	cache.lru.MoveToFront(element)
	entry := element.Value.(reviewParseEntry)
	cache.mu.Unlock()
	return cloneReviewParseLines(entry.lines)
}

// save 用途 按内存容量登记解析产物，保留近期读取的原文结构。
// 参数 key、lines、inputBytes 为解析身份、原文和原始文件大小。
// 返回值 无，过大的材料继续直接解析。
func (cache *reviewParseCache) save(key string, lines []Line, inputBytes int) {
	size := inputBytes + len(lines)*192
	for _, line := range lines {
		size += len(line.Text) + len(line.Location)
		if line.FormRow != nil {
			size += len(line.FormRow.Cells) * 80
			for _, cell := range line.FormRow.Cells {
				size += len(cell.Text)
			}
		}
		if size > reviewParseCacheLimit {
			return
		}
	}
	entry := reviewParseEntry{key: key, lines: cloneReviewParseLines(lines), bytes: size}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.items == nil {
		cache.items = make(map[string]*list.Element)
	}
	if previous := cache.items[key]; previous != nil {
		cache.lru.MoveToFront(previous)
		return
	}
	cache.items[key] = cache.lru.PushFront(entry)
	cache.bytes += size
	for cache.bytes > reviewParseCacheLimit {
		oldest := cache.lru.Back()
		dropped := cache.lru.Remove(oldest).(reviewParseEntry)
		cache.bytes -= dropped.bytes
		delete(cache.items, dropped.key)
	}
}

// cloneReviewParseLines 用途 深拷贝解析位置、表格和附图索引，供范围截取和取证独立使用。
// 参数 lines 为稳定解析产物。
// 返回值 与缓存及其他读取者互不共享可变字段的原文。
func cloneReviewParseLines(lines []Line) []Line {
	result := slices.Clone(lines)
	for i := range result {
		line := &result[i]
		line.WordImages = slices.Clone(line.WordImages)
		line.TopologyImages = slices.Clone(line.TopologyImages)
		line.CertificateImages = slices.Clone(line.CertificateImages)
		if line.Matrix != nil {
			cell := *line.Matrix
			line.Matrix = &cell
		}
		if line.FormRow != nil {
			row := *line.FormRow
			row.Cells = slices.Clone(row.Cells)
			line.FormRow = &row
		}
		if line.Structure != nil {
			location := *line.Structure
			location.Symbols = slices.Clone(location.Symbols)
			line.Structure = &location
		}
	}
	return result
}

// stableTopologyOCR 用途 在实际已批准原图位置下保存独立的文字识别产物。
// 参数 ctx、store、image、original 为任务及检查点、已批准字节和 OCR 适配器选择。
// 返回值 可复用的脱敏字面标签或当前调用失败。
func (d *DeepSeek) stableTopologyOCR(ctx context.Context, store ReviewCheckpoints, image Image,
	original bool,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	if !d.config.ReuseStableArtifacts || trace.ScopeKey == "" {
		return d.executeTopologyOCR(ctx, image.Data, store, original)
	}
	key, err := fingerprint("approved-topology-ocr-artifact-v1", trace.ScopeKey, image.Location,
		image.MIME, usageDigest(image.Data), d.imageTextVersion, original)
	if err != nil {
		return "", err
	}
	return d.ocrWork.run(ctx, "approved-topology-text", key, func() (string, error) {
		if store != nil {
			saved, hit, err := store.Load(ctx, key)
			if err != nil || hit && saved.ocrText != "" {
				return saved.ocrText, err
			}
		}
		labels, err := d.executeTopologyOCR(ctx, image.Data, store, original)
		if err == nil && labels != "" && store != nil {
			err = store.Save(ctx, key, BatchResult{ocrText: evidenceQuote(labels)})
		}
		if errors.Is(err, context.Canceled) {
			return "", err
		}
		return labels, err
	})
}
