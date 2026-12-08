package cases

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"grade-business/internal/jobqueue"
)

const filingWordRetention = 30 * 24 * time.Hour
const filingWordStagingPrefix = ".pending-"

// RunFilingWordCacheCleanup 用途 每日回收 30 天前未被现有或近期归档材料引用的转档副本。
// 参数 ctx 为管理服务的后台生命周期。
// 返回值 无，数据库或原件不可读取时保留无法确认的副本并记录错误类型。
func (s *Service) RunFilingWordCacheCleanup(ctx context.Context) {
	if s.filingWordCache == "" {
		return
	}
	jobqueue.Run(ctx, 1, 24*time.Hour, func(ctx context.Context) error {
		work, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return s.pruneFilingWordCache(work, time.Now().Add(-filingWordRetention))
	}, func(err error) {
		slog.WarnContext(ctx, "备案旧 Word 缓存清理未完成", "error_type", fmt.Sprintf("%T", err))
	})
}

// pruneFilingWordCache 用途 查出已超过保留期且在现行原件中查不到引用的转档副本。
// 参数 ctx 为清理预算，cutoff 为最晚保留时刻。
// 返回值 查阅引用或删除副本失败时返回错误。
func (s *Service) pruneFilingWordCache(ctx context.Context, cutoff time.Time) error {
	entries, err := os.ReadDir(s.filingWordCache)
	if err != nil {
		return err
	}
	candidates := make(map[string]bool)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		key, staging := filingWordCacheKey(name)
		if !entry.IsDir() || key == "" {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		if staging {
			if err := pruneFilingWordCacheEntry(ctx, s.filingWordCache, name, key, cutoff); err != nil {
				return err
			}
		} else {
			candidates[key] = true
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	if err := s.retainReferencedFilingWords(ctx, cutoff, candidates); err != nil {
		return err
	}
	for key := range candidates {
		if err := pruneFilingWordCacheEntry(ctx, s.filingWordCache, key, key, cutoff); err != nil {
			return err
		}
	}
	return nil
}

// filingWordCacheKey 用途 验证目录为完整摘要副本或可归属到某个摘要锁的暂存副本。
// 参数 name 为缓存根目录中的单一条目名。
// 返回值 规范摘要和是否暂存，旧版无摘要暂存目录不参与自动删除。
func filingWordCacheKey(name string) (key string, staging bool) {
	key = name
	if part, ok := strings.CutPrefix(name, filingWordStagingPrefix); ok {
		key, _, staging = strings.Cut(part, "-")
		if !staging {
			return "", false
		}
	}
	if len(key) != 64 || strings.ToLower(key) != key {
		return "", false
	}
	if _, err := hex.DecodeString(key); err != nil {
		return "", false
	}
	return key, staging
}

// retainReferencedFilingWords 用途 从候选集中排除有效 DOC 以及仍保留的备案包成员。
// 参数 ctx、cutoff、candidates 为清理预算、归档保留截止点和待验证摘要集合。
// 返回值 数据库或相关原件读取失败时返回错误，调用方不清理该批正式目录。
func (s *Service) retainReferencedFilingWords(ctx context.Context, cutoff time.Time, candidates map[string]bool) error {
	keys := make([]string, 0, len(candidates))
	for key := range candidates {
		keys = append(keys, key)
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT a.file_key,a.file_name,a.size_bytes,COALESCE(a.upload_digest,'')
		FROM case_attachments a JOIN business_cases c ON c.id=a.case_id
		WHERE c.kind='filing' AND (c.discarded_at IS NULL OR c.discarded_at>=$1)
		  AND (a.superseded_at IS NULL OR a.superseded_at>=$1)
		  AND ((a.kind='filing_package' AND lower(a.file_name) LIKE '%.zip') OR
		       (lower(a.file_name) LIKE '%.doc' AND
		        (NULLIF(a.upload_digest,'') IS NULL OR a.upload_digest=ANY($2::text[]))))`, cutoff, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for len(candidates) > 0 && rows.Next() {
		var key, name, digest string
		var size int64
		if err := rows.Scan(&key, &name, &size, &digest); err != nil {
			return err
		}
		if strings.EqualFold(filepath.Ext(name), ".doc") && digest != "" {
			delete(candidates, digest)
			continue
		}
		if err := s.retainFilingWordMembers(ctx, key, name, size, candidates); err != nil {
			return err
		}
	}
	return rows.Err()
}

// retainFilingWordMembers 用途 以真实内容摘要保留无历史摘要的 DOC 和每个可转换的 ZIP 成员。
// 参数 ctx、key、name、size、candidates 为清理预算、私有原件标识、文件名、大小和待验证摘要集合。
// 返回值 原件、ZIP 结构或校验和读取失败时返回错误。
func (s *Service) retainFilingWordMembers(ctx context.Context, key, name string, size int64, candidates map[string]bool) error {
	file, err := openAttachment(s.attachmentDir, key)
	if err != nil {
		return err
	}
	defer file.Close()
	if strings.EqualFold(filepath.Ext(name), ".doc") {
		digest, err := filingWordDigest(file, size)
		delete(candidates, digest)
		return err
	}
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return err
	}
	members, err := filingPackageMembers(archive, maxPackageSize)
	if err != nil {
		return err
	}
	for _, member := range members {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(candidates) == 0 {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(member.Name), ".doc") || filingPackageMetadata(member.Name) ||
			member.UncompressedSize64 > maxDocumentSize {
			continue
		}
		digest, err := streamedFilingWordDigest(member)
		if err != nil {
			return err
		}
		delete(candidates, digest)
	}
	return nil
}

// streamedFilingWordDigest 用途 直接对已检查大小的 ZIP 成员流式计算摘要，避免解压到内存或磁盘。
// 参数 member 为经过备案包路径和文件大小校验的 DOC 成员。
// 返回值 十六进制原件摘要或 ZIP 解压和校验错误。
func streamedFilingWordDigest(member *zip.File) (string, error) {
	hash := sha256.New()
	if err := readFilingPackageMember(member, hash); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// pruneFilingWordCacheEntry 用途 在摘要锁内复查缓存年龄并删除对应目录。
// 参数 ctx、root、name、key、cutoff 为预算、受控目录、条目名、摘要和保留截止点。
// 返回值 内容被占用、消失或已刷新时为空，文件系统错误则返回。
func pruneFilingWordCacheEntry(ctx context.Context, root, name, key string, cutoff time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 锁文件的 inode 不随缓存目录回收，避免等待者和新打开者锁定不同文件。
	file, err := os.OpenFile(filepath.Join(root, key+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return nil
	}
	if err != nil {
		return err
	}
	path := filepath.Join(root, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || !info.ModTime().Before(cutoff) {
		return nil
	}
	return os.RemoveAll(path)
}
