package cases

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingpolicy"
)

const filingDocumentTypeMessage = "备案文档仅支持内容有效的 PDF、DOC 或 DOCX。"

var errFilingDocumentType = fmt.Errorf("%w: %s", ErrFileType, filingDocumentTypeMessage)

type filingSubmissionPart struct {
	kind   string
	header *multipart.FileHeader
}

// submitOperatorFilingDocument 用途 接收运营者的新双件请求及旧单件请求。
// 参数 w、r 为响应及带运营单位范围的 multipart 上传请求。
// 返回值 无，写入提交回执或输入、文件、归属及办理错误。
func (h endpoint) submitOperatorFilingDocument(w http.ResponseWriter, r *http.Request) {
	h.submitFilingMaterialsHTTP(w, r, "")
}

// submitFilingMaterialsHTTP 用途 解码所属申报端的原件和基本信息，并在齐备后直接送审。
// 参数 w、r 为上传响应与请求，institution 为服务端核对的机构范围，运营者入口使用空值。
// 返回值 无，写入送审回执或业务错误。
func (h endpoint) submitFilingMaterialsHTTP(w http.ResponseWriter, r *http.Request, institution string) {
	r.Body = http.MaxBytesReader(w, r.Body, 2*maxDocumentSize+(64<<10))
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
	fields, err := filingSubmissionFields(r.MultipartForm.Value, institution, operatorFilingScope(r.Context()))
	if err != nil {
		respondError(w, err)
		return
	}
	parts, err := filingSubmissionParts(r.MultipartForm.File, institution == "")
	if err != nil {
		respondError(w, err)
		return
	}
	item, err := h.stageAndSubmitFiling(r.Context(), fields, institution, parts)
	respond(w, http.StatusCreated, item, err)
}

// filingSubmissionFields 用途 校验双端送审字段，并绑定可信运营单位或申报机构。
// 参数 values 为表单字段，institution、organization 为相应入口绑定的单位范围。
// 返回值 规范化的备案和重试字段，或输入错误。
func filingSubmissionFields(values map[string][]string, institution, organization string) (saveFields, error) {
	required := []string{"requestId", "systemName", "level"}
	if institution != "" {
		required = append(required, "organizationName")
	}
	if len(values) != len(required) {
		return saveFields{}, ErrInvalid
	}
	for _, key := range required {
		if len(values[key]) != 1 {
			return saveFields{}, ErrInvalid
		}
	}
	if !validID(values["requestId"][0]) {
		return saveFields{}, ErrInvalid
	}
	if institution != "" {
		organization = values["organizationName"][0]
	}
	fields, err := parseFilingFields(filingInput{
		SystemName: values["systemName"][0], OrganizationName: organization,
		AssessmentOrg: institution, Level: values["level"][0],
	}, false, institution != "")
	// UUID 字母大小写等价，同一标识必须使用同一把事务锁。
	fields.requestedID = strings.ToLower(values["requestId"][0])
	return fields, err
}

// filingSubmissionParts 用途 校验互斥的旧单件及新双件结构，并按固定类别排列原件。
// 参数 files 为 multipart 文件槽，allowLegacy 表示当前入口兼容旧单件协议。
// 返回值 一份旧综合文档或两份独立主件，结构不符时返回输入错误。
func filingSubmissionParts(files map[string][]*multipart.FileHeader, allowLegacy bool) ([]filingSubmissionPart, error) {
	if allowLegacy && len(files) == 1 && len(files["file"]) == 1 {
		return []filingSubmissionPart{{filingpolicy.DirectDocumentKind, files["file"][0]}}, nil
	}
	if len(files) != 2 || len(files["filingForm"]) != 1 || len(files["classificationReport"]) != 1 {
		return nil, ErrInvalid
	}
	return []filingSubmissionPart{
		{"filing_form", files["filingForm"][0]},
		{"classification_report", files["classificationReport"][0]},
	}, nil
}

// stageAndSubmitFiling 用途 校验备案文档并清理重试或失败产生的无引用原件。
// 参数 ctx、fields、institution、parts 为办理上下文、备案字段、申报机构及上传原件。
// 返回值 送审回执或文件、事务错误。
func (h endpoint) stageAndSubmitFiling(ctx context.Context, fields saveFields, institution string,
	parts []filingSubmissionPart,
) (mutation, error) {
	files := make([]attachmentRow, 0, len(parts))
	for _, part := range parts {
		file, err := h.stageFilingSubmissionPart(part)
		if err != nil {
			h.discardFilingSubmissionFiles(ctx, files)
			return mutation{}, err
		}
		files = append(files, file)
	}
	item, reused, err := h.service.submitFilingMaterials(ctx, fields, institution, files)
	if err != nil || reused {
		h.discardFilingSubmissionFiles(ctx, files)
	}
	return item, err
}

// stageFilingSubmissionPart 用途 以独立原件的规则校验和暂存已指定类别的上传文件。
// 参数 part 为本次提交中已确定业务类别的文件槽。
// 返回值 可原子登记的文件和摘要，或类型、大小及存储错误。
func (h endpoint) stageFilingSubmissionPart(part filingSubmissionPart) (attachmentRow, error) {
	if part.kind != filingpolicy.DirectDocumentKind {
		switch strings.ToLower(filepath.Ext(part.header.Filename)) {
		case ".pdf", ".doc", ".docx":
		default:
			return attachmentRow{}, errFilingDocumentType
		}
	}
	source, err := part.header.Open()
	if err != nil {
		return attachmentRow{}, err
	}
	defer source.Close()
	return h.stageCaseMaterial(attachmentRow{Attachment: Attachment{
		Kind: part.kind, FileName: part.header.Filename,
	}}, source, true)
}

// discardFilingSubmissionFiles 用途 在暂存或事务失败时清理确认未登记的原件。
// 参数 ctx 为本次请求上下文，files 为本次生成的暂存原件。
// 返回值 无，清理失败留痕且保留事务结果未确认的文件。
func (h endpoint) discardFilingSubmissionFiles(ctx context.Context, files []attachmentRow) {
	for _, file := range files {
		if cleanup := h.service.discardUnreferenced(ctx, file.fileKey); cleanup != nil {
			slog.Warn("未登记备案文档待清理", "error_type", fmt.Sprintf("%T", cleanup))
		}
	}
}

// submitFilingMaterials 用途 在同一事务内登记备案、全部原件及送审留痕。
// 参数 ctx、fields、institution、files 为已绑定的范围、备案数据、申报机构及已校验原件。
// 返回值 送审回执、是否复用，以及事务或业务错误。
func (s *Service) submitFilingMaterials(ctx context.Context, fields saveFields, institution string,
	files []attachmentRow,
) (mutation, bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return mutation{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,271123882))`,
		fields.requestedID); err != nil {
		return mutation{}, false, err
	}
	previous, err := priorFilingSubmission(ctx, tx, fields, institution, files)
	if !errors.Is(err, pgx.ErrNoRows) {
		return previous, err == nil, err
	}
	draft, err := createCaseInTx(ctx, tx, filing, fields, institution)
	if err != nil {
		return mutation{}, false, err
	}
	for _, file := range files {
		if _, _, err := persistMaterial(ctx, tx, draft.ID, file, false); err != nil {
			return mutation{}, false, err
		}
	}
	item, err := s.changeStatusInTx(ctx, tx, filing, draft.ID, reviewInput{
		versionInput: versionInput{ExpectedVersion: draft.Version + int64(len(files))},
		Decision:     submit, institution: institution,
	})
	if err != nil {
		return mutation{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return mutation{}, false, err
	}
	s.notifyFilingWarmRequest()
	return item, false, nil
}

// priorFilingSubmission 用途 校验既有送审留痕、申报范围、表单及本次重放的两件原件。
// 参数 ctx、tx、fields、institution、files 为可信主体、事务、本次输入、机构范围及暂存原件。
// 返回值 既有回执、无同号记录或标识冲突及查询错误。
func priorFilingSubmission(ctx context.Context, tx pgx.Tx, fields saveFields, institution string,
	files []attachmentRow,
) (mutation, error) {
	if len(files) == 1 {
		return priorFilingDocument(ctx, tx, fields, files[0])
	}
	originals := make(map[string][2]string, len(files))
	for _, file := range files {
		originals[file.Kind] = [2]string{file.FileName, file.digest}
	}
	var item mutation
	var matches bool
	err := tx.QueryRow(ctx, `
		SELECT c.id::text,c.status,c.version,COALESCE(c.kind='filing' AND c.discarded_at IS NULL
		  AND c.organization_name=$2 AND c.system_name=$3 AND c.level=$4
		  AND c.operator_origin=$5 AND CASE WHEN $5 THEN`+operatorFilingBinding("$7")+`
		    ELSE c.assessment_org=$6 END
		  AND EXISTS (SELECT 1 FROM case_review_events e WHERE e.case_id=c.id
		    AND e.action='submit' AND e.merge_history_scope IS NULL)
		  AND (SELECT count(*)=2
		      AND jsonb_object_agg(a.kind,jsonb_build_array(a.file_name,a.upload_digest))=$8::jsonb
		    FROM case_attachments a WHERE a.case_id=c.id AND a.superseded_at IS NULL
		      AND a.merge_history_scope IS NULL AND ($8::jsonb ? a.kind)), false)
		FROM business_cases c WHERE c.id=$1`, fields.requestedID, fields.organizationName, fields.systemName,
		fields.level, institution == "", institution, operatorUnitID(ctx), originals).
		Scan(&item.ID, &item.Status, &item.Version, &matches)
	if err == nil && !matches {
		return mutation{}, ErrConflict
	}
	return item, err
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
