package cases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"grade-business/internal/wordtext"
)

const filingWordCacheVersion = ".filing-word-cache-v1"
const filingWordLayoutFile = "bookmarked-cells.docx"

type filingWordCacheContextKey struct{}

// EnableFilingWordCache 用途 在当前附件卷初始化私有旧版 Word 派生产物目录。
// 参数 无，接收者持有附件卷位置。
// 返回值 目录不可用时的错误。
func (s *Service) EnableFilingWordCache() error {
	root := filepath.Join(s.attachmentDir, filingWordCacheVersion)
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	s.filingWordCache = root
	return nil
}

// filingWordContext 用途 将缓存绑定到已经按附件权限选定的读取上下文。
// 参数 ctx 为审核或预览任务。
// 返回值 绑定本服务私有缓存的上下文；未启用时复用原上下文。
func (s *Service) filingWordContext(ctx context.Context) context.Context {
	if s.filingWordCache == "" {
		return ctx
	}
	return context.WithValue(ctx, filingWordCacheContextKey{}, s.filingWordCache)
}

// openFilingWord 用途 在同一原件的预览和审核之间复用规范化版式及定位书签。
// 参数 ctx、name、source、size、anchored 为已授权任务、原件名、原始内容、大小及书签需求。
// 返回值 DOCX 内容及长度、清理回调、可用书签前缀或读取错误。
func openFilingWord(ctx context.Context, name string, source io.ReaderAt, size int64,
	anchored bool,
) (io.ReaderAt, int64, func(), string, error) {
	root, _ := ctx.Value(filingWordCacheContextKey{}).(string)
	if root == "" || !strings.EqualFold(filepath.Ext(name), ".doc") {
		input, length, cleanup, err := wordtext.OpenWordDOCX(ctx, name, source, size)
		return input, length, cleanup, "", err
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	key, err := filingWordDigest(source, size)
	if err != nil {
		return nil, 0, nil, "", err
	}
	unlock, err := lockFilingWordArtifact(bounded, filepath.Join(root, key+".lock"))
	if err != nil {
		return nil, 0, nil, "", err
	}
	defer unlock()
	dir := filepath.Join(root, key)
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := saveFilingWordArtifact(bounded, root, dir, name, source, size); err != nil {
			return nil, 0, nil, "", err
		}
	} else if err != nil {
		return nil, 0, nil, "", err
	}
	if anchored {
		if err := ensureFilingWordLayout(dir); err != nil {
			return nil, 0, nil, "", err
		}
	}
	file, length, prefix, err := readFilingWordArtifact(dir, anchored)
	if err != nil {
		return nil, 0, nil, "", err
	}
	// 清理可能正在核对旧引用；本次已打开副本时刷新保留期，避免刚复用便被回收。
	now := time.Now()
	if info != nil && info.ModTime().Before(now.Add(-filingWordRetention)) {
		_ = os.Chtimes(dir, now, now)
	}
	return wordtext.ConvertedDOCXView(file, source, size), length, func() { _ = file.Close() }, prefix, nil
}

// filingWordDigest 用途 对实际读取的 DOC 原件计算跨预览、审核和缓存清理共用的摘要。
// 参数 source、size 为受控原件的随机读取接口及声明长度。
// 返回值 小写十六进制摘要，或原件大小和读取错误。
func filingWordDigest(source io.ReaderAt, size int64) (string, error) {
	if size <= 0 || size > maxDocumentSize {
		return "", wordtext.ErrInvalid
	}
	hash := sha256.New()
	read, err := io.Copy(hash, io.NewSectionReader(source, 0, size))
	if err != nil {
		return "", err
	}
	if read != size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// lockFilingWordArtifact 用途 将同一摘要的转换在进程及容器重启之间串行化。
// 参数 ctx、path 为有截止时间的转换任务及受控摘要锁路径。
// 返回值 释放锁的回调或等待、存储错误。
func lockFilingWordArtifact(ctx context.Context, path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	tick := time.NewTicker(75 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return func() { _ = file.Close() }, nil
		case !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN):
			_ = file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	_ = file.Close()
	return nil, ctx.Err()
}

// saveFilingWordArtifact 用途 先生成规范化正文与书签副本，再一次性发布当前摘要的派生产物。
// 参数 ctx、root、dir、name、source、size 为任务、私有缓存根、目标目录、原件名、内容和大小。
// 返回值 转换、定位书签或原子保存失败时的错误。
func saveFilingWordArtifact(ctx context.Context, root, dir, name string, source io.ReaderAt, size int64) error {
	normalized, length, cleanup, err := wordtext.OpenWordDOCX(ctx, name, source, size)
	if err != nil {
		return err
	}
	defer cleanup()
	anchored, prefix, err := wordtext.AnchoredDOCX(normalized, length)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(root, filingWordStagingPrefix+filepath.Base(dir)+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	plain, err := io.ReadAll(io.NewSectionReader(normalized, 0, length))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "normalized.docx"), plain, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, filingWordLayoutFile), anchored, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "prefix"), []byte(prefix), 0600); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(stage, dir)
}

// readFilingWordArtifact 用途 打开同一原件摘要已整体发布的一个 DOCX 派生文件。
// 参数 dir 为已发布缓存目录，anchored 表示读取预先插入书签的版式。
// 返回值 文件、字节数、书签前缀或缓存读取错误；调用方负责关闭文件。
func readFilingWordArtifact(dir string, anchored bool) (*os.File, int64, string, error) {
	name, prefix := "normalized.docx", ""
	if anchored {
		raw, err := os.ReadFile(filepath.Join(dir, "prefix"))
		if err != nil {
			return nil, 0, "", err
		}
		name, prefix = filingWordLayoutFile, string(raw)
	}
	file, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, 0, "", err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, 0, "", err
	}
	return file, info.Size(), prefix, nil
}

// ensureFilingWordLayout 用途 用现存的 DOCX 缓存为历史 DOC 原件补齐原始单元格书签。
// 参数 dir 为已有摘要锁保护的转档目录。
// 返回值 书签版式就绪时为空，无法读取或发布时返回错误。
func ensureFilingWordLayout(dir string) error {
	layout := filepath.Join(dir, filingWordLayoutFile)
	if _, err := os.Stat(layout); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	normalized, size, _, err := readFilingWordArtifact(dir, false)
	if err != nil {
		return err
	}
	defer normalized.Close()

	bookmarked, _, err := wordtext.AnchoredDOCX(normalized, size)
	if err != nil {
		return err
	}
	staged, err := os.CreateTemp(dir, ".word-layout-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	_, writeErr := staged.Write(bookmarked)
	if err := errors.Join(writeErr, staged.Close()); err != nil {
		return err
	}
	// 段落和单元格书签共用原正文摘要，历史 prefix 可以直接复用。
	return os.Rename(staged.Name(), layout)
}
