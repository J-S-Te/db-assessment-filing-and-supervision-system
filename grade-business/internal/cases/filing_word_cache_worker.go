package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/filingpolicy"
	"grade-business/internal/jobqueue"
)

// RunFilingWordConversions 用途 后台扫描并转换已经可靠保存的旧 Word 附件。
// 参数 ctx 为当前服务的后台生命周期。
// 返回值 无。转换失败可重试，停机后租约到期重新领取。
func (s *Service) RunFilingWordConversions(ctx context.Context) {
	if s.filingWordCache == "" {
		return
	}
	jobqueue.Run(ctx, 1, time.Second, s.processFilingWordConversion, func(err error) {
		slog.WarnContext(ctx, "备案旧 Word 缓存更新失败", "error_type", fmt.Sprintf("%T", err))
	})
}

type filingWordConversion struct {
	attachmentRow
	attempt int
}

// processFilingWordConversion 用途 原子领取一个仍生效的附件，在租期内生成缓存并保存转换结果。
// 参数 ctx 为服务后台任务上下文。
// 返回值 没有待办或成功时为空，领取、转换或状态保存失败时返回错误。
func (s *Service) processFilingWordConversion(ctx context.Context) error {
	job, err := s.claimFilingWordConversion(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(s.filingWordContext(ctx), 65*time.Second)
	defer cancel()
	err = s.prepareFilingWordAttachment(work, job.attachmentRow)
	finish, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer done()
	_, stateErr := s.db.Exec(finish, `UPDATE case_attachments
		SET filing_word_cached_at=CASE WHEN $3::bool THEN clock_timestamp() END,
		    filing_word_convert_after=CASE WHEN NOT $3 THEN clock_timestamp()+interval '30 seconds' END,
		    filing_word_convert_attempt=CASE WHEN $4::bool THEN filing_word_convert_attempt-1 ELSE filing_word_convert_attempt END
		WHERE id=$1 AND filing_word_convert_attempt=$2 AND filing_word_convert_after>clock_timestamp()
		  AND superseded_at IS NULL`, job.ID, job.attempt, err == nil, ctx.Err() != nil && err != nil)
	return errors.Join(err, stateErr)
}

// claimFilingWordConversion 用途 从未转换的有效备案原件领取独占的有限期任务。
// 参数 ctx 为执行数据库查询的后台上下文。
// 返回值 附件的可验证存储标识和领取尝试序号，无待办时返回 pgx.ErrNoRows。
func (s *Service) claimFilingWordConversion(ctx context.Context) (filingWordConversion, error) {
	var job filingWordConversion
	err := s.db.QueryRow(ctx, `WITH target AS (
		SELECT a.id FROM case_attachments a JOIN business_cases c ON c.id=a.case_id
		WHERE c.kind='filing' AND c.discarded_at IS NULL
		  AND a.superseded_at IS NULL AND a.filing_word_cached_at IS NULL
		  AND a.filing_word_convert_attempt < 3
		  AND (a.filing_word_convert_after IS NULL OR a.filing_word_convert_after<=clock_timestamp())
		  AND ((a.kind IN ('filing_form','classification_report','filing_document','supporting')
		        AND lower(a.file_name) LIKE '%.doc')
		    OR (a.kind='filing_package' AND lower(a.file_name) LIKE '%.zip'))
		ORDER BY a.uploaded_at,a.id FOR UPDATE OF a SKIP LOCKED LIMIT 1
	) UPDATE case_attachments a SET
		filing_word_convert_attempt=filing_word_convert_attempt+1,
		filing_word_convert_after=clock_timestamp()+interval '90 seconds'
	FROM target WHERE a.id=target.id
	RETURNING a.id::text,a.kind,a.file_name,a.size_bytes,a.file_key,a.filing_word_convert_attempt`).
		Scan(&job.ID, &job.Kind, &job.FileName, &job.Size, &job.fileKey, &job.attempt)
	return job, err
}

// prepareFilingWordAttachment 用途 从受控附件存储构建独立 DOC 或备案包内 DOC 的缓存。
// 参数 ctx 和 item 为有截止时间的转换任务及已持久化附件。
// 返回值 所有符合范围的产物已可用时为空，否则返回安全读取或转换错误。
func (s *Service) prepareFilingWordAttachment(ctx context.Context, item attachmentRow) error {
	file, err := openAttachment(s.attachmentDir, item.fileKey)
	if err != nil {
		return err
	}
	defer file.Close()
	if item.Kind != filingpolicy.PackageKind {
		return warmFilingWordArtifact(ctx, item.FileName, file, item.Size)
	}
	archive, err := zip.NewReader(file, item.Size)
	if err != nil {
		return err
	}
	members, err := filingPackageMembers(archive, maxPackageSize)
	if err != nil {
		return err
	}
	for _, member := range members {
		if filepathExtension := path.Ext(member.Name); !strings.EqualFold(filepathExtension, ".doc") ||
			filingPackageMetadata(member.Name) || member.UncompressedSize64 > maxDocumentSize {
			continue
		}
		var source bytes.Buffer
		if err := readFilingPackageMember(member, &source); err != nil {
			return err
		}
		if err := warmFilingWordArtifact(ctx, member.Name, bytes.NewReader(source.Bytes()), int64(source.Len())); err != nil {
			return err
		}
	}
	return nil
}

// warmFilingWordArtifact 用途 通过与预览和预审相同的入口生成 DOCX 缓存并关闭句柄。
// 参数 ctx、name、source、size 为任务及受控原件输入。
// 返回值 缓存已就绪时为空，否则返回转换错误。
func warmFilingWordArtifact(ctx context.Context, name string, source io.ReaderAt, size int64) error {
	_, _, closeSource, _, err := openFilingWord(ctx, name, source, size, false)
	if closeSource != nil {
		closeSource()
	}
	return err
}
