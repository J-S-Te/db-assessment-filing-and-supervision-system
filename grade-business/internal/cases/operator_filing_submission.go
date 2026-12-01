package cases

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingpolicy"
)

const filingDocumentTypeMessage = "备案文档仅支持内容有效的 PDF、DOC 或 DOCX。"

var errFilingDocumentType = fmt.Errorf("%w: %s", ErrFileType, filingDocumentTypeMessage)

// submitOperatorFilingDocument 用途 提交单份备案原件和基本信息，成功后直接进入待初审。
// 参数 w、r 为响应及带运营单位范围的 multipart 上传请求。
// 返回值 无，写入提交回执或输入、文件、归属及办理错误。
func (h endpoint) submitOperatorFilingDocument(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDocumentSize+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			respondError(w, ErrFileSize)
			return
		}
		respondError(w, ErrInvalid)
		return
	}
	defer r.MultipartForm.RemoveAll()
	values, files := r.MultipartForm.Value, r.MultipartForm.File
	if len(values) != 3 || len(values["systemName"]) != 1 || len(values["level"]) != 1 ||
		len(values["requestId"]) != 1 || !validID(values["requestId"][0]) ||
		len(files) != 1 || len(files["file"]) != 1 {
		respondError(w, ErrInvalid)
		return
	}
	input := operatorFilingInput{SystemName: values["systemName"][0], Level: values["level"][0]}
	fields, err := input.asFields(operatorFilingScope(r.Context()))
	if err != nil {
		respondError(w, err)
		return
	}
	// UUID 字母大小写等价，同一标识必须使用同一把事务锁。
	fields.requestedID = strings.ToLower(values["requestId"][0])
	part := files["file"][0]
	item, err := h.stageAndSubmitFiling(r.Context(), fields, part)
	respond(w, http.StatusCreated, item, err)
}

// stageAndSubmitFiling 用途 校验备案文档并清理重试或失败产生的无引用原件。
// 参数 ctx、fields、part 为办理上下文、备案字段及上传文件。
// 返回值 送审回执或文件、事务错误。
func (h endpoint) stageAndSubmitFiling(ctx context.Context, fields saveFields, part *multipart.FileHeader) (mutation, error) {
	source, err := part.Open()
	if err != nil {
		return mutation{}, err
	}
	defer source.Close()
	file, err := h.stageCaseMaterial(attachmentRow{Attachment: Attachment{
		Kind: filingpolicy.DirectDocumentKind, FileName: part.Filename,
	}}, source, true)
	if err != nil {
		return mutation{}, err
	}
	item, reused, err := h.service.submitFilingDocument(ctx, fields, file)
	if err != nil || reused {
		if cleanup := h.service.discardUnreferenced(ctx, file.fileKey); cleanup != nil {
			slog.Warn("未登记备案文档待清理", "error_type", fmt.Sprintf("%T", cleanup))
		}
	}
	return item, err
}

// submitFilingDocument 用途 在同一事务内登记备案、文档及送审留痕。
// 参数 ctx、fields、file 为运营者范围、已校验的备案字段和已暂存的文件。
// 返回值 送审回执、是否复用，以及事务或业务错误。
func (s *Service) submitFilingDocument(ctx context.Context, fields saveFields, file attachmentRow) (mutation, bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return mutation{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,271123882))`,
		fields.requestedID); err != nil {
		return mutation{}, false, err
	}
	previous, err := priorFilingDocument(ctx, tx, fields, file)
	if !errors.Is(err, pgx.ErrNoRows) {
		return previous, err == nil, err
	}
	draft, err := createCaseInTx(ctx, tx, filing, fields, "")
	if err != nil {
		return mutation{}, false, err
	}
	if _, _, err := persistMaterial(ctx, tx, draft.ID, file, false); err != nil {
		return mutation{}, false, err
	}
	item, err := s.changeStatusInTx(ctx, tx, filing, draft.ID,
		reviewInput{versionInput: versionInput{ExpectedVersion: draft.Version + 1}, Decision: submit})
	if err != nil {
		return mutation{}, false, err
	}
	return item, false, tx.Commit(ctx)
}

// priorFilingDocument 用途 只允许同单位、同表单、同原件复用已办理的请求标识。
// 参数 ctx、tx、fields、file 为运营者会话、办理事务、本次字段和文件摘要。
// 返回值 既有回执、无同号记录或标识冲突及查询错误。
func priorFilingDocument(ctx context.Context, tx pgx.Tx, fields saveFields, file attachmentRow) (mutation, error) {
	var item mutation
	var matches bool
	err := tx.QueryRow(ctx, `
		SELECT c.id::text,c.status,c.version,COALESCE(c.kind='filing' AND c.operator_origin
		  AND c.organization_name=$2 AND`+operatorFilingBinding("$7")+`
		  AND c.system_name=$3 AND c.level=$4 AND a.file_name=$5 AND a.upload_digest=$6, false)
		FROM business_cases c LEFT JOIN case_attachments a ON a.case_id=c.id
		  AND `+currentFilingDocumentSQL+`
		WHERE c.id=$1`,
		fields.requestedID, fields.organizationName, fields.systemName, fields.level, file.FileName,
		file.digest, operatorUnitID(ctx)).Scan(&item.ID, &item.Status, &item.Version, &matches)
	if err == nil && !matches {
		return mutation{}, ErrConflict
	}
	return item, err
}
