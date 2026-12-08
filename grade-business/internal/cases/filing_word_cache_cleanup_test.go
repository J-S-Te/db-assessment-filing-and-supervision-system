package cases

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFilingWordCleanupRetainsCurrentReferences 用途 验证清理保留仍登记的 DOC、ZIP 成员及近期替换附件。
// 参数 t 为独立数据库、合成备案附件和私有缓存目录的测试上下文。
// 返回值 无。
func TestFilingWordCleanupRetainsCurrentReferences(t *testing.T) {
	s, _ := fixtureService(t)
	if err := s.EnableFilingWordCache(); err != nil {
		t.Fatal(err)
	}
	var filingID string
	err := s.db.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind, number, system_name, organization_name, assessment_org, level)
		VALUES ('filing','缓存收回测试','系统','单位','','2') RETURNING id::text`).Scan(&filingID)
	if err != nil {
		t.Fatal(err)
	}
	direct := []byte("单独上传的 DOC")
	member := []byte("备案包中的 DOC")
	replaced := []byte("刚被替换的 DOC")
	orphan := []byte("无现行附件引用的 DOCX 副本")
	newFile := []byte("仍在保留期内的 DOCX 副本")
	persistFilingWordCacheReference(t, s, filingID, "filing_form", "备案表.DOC", direct, true, false)
	archive := buildFilingPackage(t, filingPackageFixtureMember{"附件/定级报告.doc", string(member)})
	persistFilingWordCacheReference(t, s, filingID, "filing_package", "定级材料.zip", archive, true, false)
	persistFilingWordCacheReference(t, s, filingID, "classification_report", "旧定级报告.doc", replaced, false, true)

	now := time.Now()
	cutoff := now.Add(-30 * 24 * time.Hour)
	for _, source := range [][]byte{direct, member, replaced, orphan} {
		makeFilingWordCacheDirectory(t, s.filingWordCache,
			fmt.Sprintf("%x", sha256.Sum256(source)), cutoff.Add(-time.Hour))
	}
	makeFilingWordCacheDirectory(t, s.filingWordCache,
		fmt.Sprintf("%x", sha256.Sum256(newFile)), now)
	if err := s.pruneFilingWordCache(t.Context(), cutoff); err != nil {
		t.Fatal(err)
	}
	for _, source := range [][]byte{direct, member, replaced, newFile} {
		path := filepath.Join(s.filingWordCache, fmt.Sprintf("%x", sha256.Sum256(source)))
		if _, err := os.Stat(path); err != nil {
			t.Errorf("仍有引用或未到期的缓存被清理：%s，%v", source, err)
		}
	}
	path := filepath.Join(s.filingWordCache, fmt.Sprintf("%x", sha256.Sum256(orphan)))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("过期孤儿缓存仍存在：%v", err)
	}
}

// TestFilingWordCleanupSkipsActiveConversion 用途 确认清理持锁时跳过，锁释放后可清理留存键名的暂存项。
// 参数 t 为隔离缓存和同一 SHA-256 锁文件的测试上下文。
// 返回值 无。
func TestFilingWordCleanupSkipsActiveConversion(t *testing.T) {
	root := t.TempDir()
	key := strings.Repeat("a", 64)
	cutoff := time.Now()
	name := ".pending-" + key + "-123"
	path := makeFilingWordCacheDirectory(t, root, name, cutoff.Add(-time.Hour))
	lock := filepath.Join(root, key+".lock")
	unlock, err := lockFilingWordArtifact(t.Context(), lock)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer unlock()
		if err := pruneFilingWordCacheEntry(t.Context(), root, name, key, cutoff); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("转换中的暂存目录不能删除：%v", err)
		}
	}()
	if err := pruneFilingWordCacheEntry(t.Context(), root, name, key, cutoff); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("孤儿暂存目录仍存在：%v", err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("摘要锁必须保留同一 inode：%v", err)
	}
}

// TestFilingWordCleanupRetainsRecentlyOpenedCache 用途 验证当前使用可延长过期副本的保留期。
// 参数 t 为旧版 Word 转换器替身、缓存及可控过期边界的测试上下文。
// 返回值 无。
func TestFilingWordCleanupRetainsRecentlyOpenedCache(t *testing.T) {
	original, _ := filingWordCacheFixture(t)
	s := &Service{attachmentDir: t.TempDir()}
	if err := s.EnableFilingWordCache(); err != nil {
		t.Fatal(err)
	}
	ctx := s.filingWordContext(t.Context())
	key := fmt.Sprintf("%x", sha256.Sum256(original))
	cutoff := time.Now().Add(-filingWordRetention)
	open := func() {
		t.Helper()
		_, _, closeSource, _, err := openFilingWord(ctx, "备案表.doc", bytes.NewReader(original), int64(len(original)), false)
		if err != nil {
			t.Fatal(err)
		}
		closeSource()
	}
	open()
	path := filepath.Join(s.filingWordCache, key)
	stamp := cutoff.Add(-time.Hour)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	open()
	if err := pruneFilingWordCacheEntry(ctx, s.filingWordCache, key, key, cutoff); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("已重新使用的副本不应被正在核对旧引用的清理程序删除：%v", err)
	}
}

// persistFilingWordCacheReference 用途 保存符合存储约定的合成附件及可选历史摘要状态。
// 参数 t、s、filing、kind、name、raw 为测试环境及附件内容，digest 和 replaced 控制摘要和当前状态。
// 返回值 无。
func persistFilingWordCacheReference(t *testing.T, s *Service, filing, kind, name string, raw []byte,
	digest, replaced bool,
) {
	t.Helper()
	hash := fmt.Sprintf("%x", sha256.Sum256(raw))
	key := hash[:48]
	if err := os.WriteFile(filepath.Join(s.attachmentDir, key), raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := s.db.Exec(t.Context(), `INSERT INTO case_attachments
		(case_id,kind,file_name,file_key,size_bytes,upload_digest,superseded_at)
		VALUES ($1,$2,$3,$4,$5,CASE WHEN $6 THEN $7 END,CASE WHEN $8 THEN clock_timestamp() END)`,
		filing, kind, name, key, len(raw), digest, hash, replaced)
	if err != nil {
		t.Fatal(err)
	}
}

// makeFilingWordCacheDirectory 用途 模拟一个到达指定保留期的缓存副本目录。
// 参数 t、root、name、stamp 为测试上下文、缓存根、目录名和修改时间。
// 返回值 模拟目录的路径。
func makeFilingWordCacheDirectory(t *testing.T, root, name string, stamp time.Time) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return path
}
