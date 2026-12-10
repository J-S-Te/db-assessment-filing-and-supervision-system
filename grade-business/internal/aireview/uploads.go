package aireview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/httpx"
)

const uploadsPath = "/api/v1/ai-review/uploads"

type reviewUpload struct {
	cases.Attachment
	digest string
}

type reviewUploadSummary struct {
	cases.Attachment
	LatestRunStatus string     `json:"latestRunStatus,omitempty"`
	LatestRunAt     *time.Time `json:"latestRunAt,omitempty"`
}

// listUploadsHTTP 用途：返回当前账号已上传的独立审核原件及最近审核状态。
// 参数：w、r 为受平台会话保护的响应和查询请求。
// 返回值：无；仅返回当前账号本人上传的记录。
func (s *Service) listUploadsHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	items, err := s.listUploads(r.Context())
	reply(w, 200, struct {
		Items []reviewUploadSummary `json:"items"`
	}{Items: items}, err)
}

func (s *Service) listUploads(ctx context.Context) ([]reviewUploadSummary, error) {
	actor, ok := access.Current(ctx)
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		return nil, ErrNotFound
	}
	if s.db == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.db.Query(ctx, `SELECT u.id::text, u.file_name, u.source_bytes, u.uploaded_at,
		COALESCE(r.status, ''), r.created_at
		FROM report_ai_review_uploads u
		LEFT JOIN LATERAL (
			SELECT status, created_at FROM report_ai_review_runs
			WHERE upload_id = u.id
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		) r ON true
		WHERE u.owner_id = $1
		ORDER BY u.uploaded_at DESC, u.id DESC
		LIMIT 50`, actor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []reviewUploadSummary{}
	for rows.Next() {
		item := reviewUploadSummary{Attachment: cases.Attachment{Kind: "report_file"}}
		if err = rows.Scan(&item.ID, &item.FileName, &item.Size, &item.UploadedAt, &item.LatestRunStatus, &item.LatestRunAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// uploadHTTP 用途：接收一份独立审核 PDF，并返回当前账号私有的材料标识。
// 参数：w、r 为受平台会话保护的响应和单文件上传请求。
// 返回值：无。原文件及幂等重试通过校验后才能登记。
func (s *Service) uploadHTTP(w http.ResponseWriter, r *http.Request) {
	actor, ok := access.Current(r.Context())
	if !ok || actor.Role != access.SystemAdmin {
		reply(w, 0, nil, ErrNotFound)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(values) != 1 || len(values["requestId"]) != 1 || !validID(values.Get("requestId")) {
		httpx.Error(w, 400, "invalid_upload_request", "上传请求已失效，请重新选择 PDF。")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, cases.MaxReportPDFSize+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		httpx.Error(w, 400, "invalid_upload", "请选择一份 PDF 报告。")
		return
	}
	upload, err := s.saveUpload(r.Context(), actor.ID, values.Get("requestId"), reader)
	var limit *http.MaxBytesError
	switch {
	case errors.Is(err, cases.ErrFileSize), errors.As(err, &limit):
		httpx.Error(w, 413, "invalid_upload_size", "请选择非空且不超过 200 MB 的 PDF。")
	case errors.Is(err, cases.ErrFileType), errors.Is(err, ErrInput):
		httpx.Error(w, 400, "invalid_upload", "请选择一份完整的 PDF 报告。")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, 409, "upload_conflict", "本次上传的文件已变化，请重新选择。")
	default:
		reply(w, 201, upload.Attachment, err)
	}
}

// saveUpload 用途：流式验证 PDF、冻结内容摘要并按账号登记可重试的上传。
// 参数：ctx 控制请求，owner 与 key 分别为已鉴权账号和上传标识，reader 返回本次上传文件。
// 返回值：冻结原件或同文件的已登记回执，格式、冲突或存储错误时拒绝登记。
// 副作用：明确失败时清理本次文件，提交结果不明时保留可能已登记的原件。
func (s *Service) saveUpload(ctx context.Context, owner, key string, reader *multipart.Reader) (reviewUpload, error) {
	if s.root == "" {
		return reviewUpload{}, ErrUnavailable
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		return reviewUpload{}, ErrInput
	}
	id, err := newID()
	if err != nil {
		return reviewUpload{}, err
	}
	upload := reviewUpload{Attachment: cases.Attachment{ID: id, Kind: "report_file", FileName: part.FileName()}}
	path := s.uploadFile(id)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return reviewUpload{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	hash := sha256.New()
	upload.Size, err = cases.WriteReportPDF(file, upload.FileName, io.TeeReader(part, hash))
	closeErr := file.Close()
	if err != nil {
		return reviewUpload{}, err
	}
	if closeErr != nil {
		return reviewUpload{}, closeErr
	}
	if _, err = reader.NextPart(); err != io.EOF {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return reviewUpload{}, err
		}
		return reviewUpload{}, ErrInput
	}
	upload.digest = hex.EncodeToString(hash.Sum(nil))
	keep = true
	err = s.db.QueryRow(ctx, `INSERT INTO report_ai_review_uploads
		(id,owner_id,request_id,file_name,source_sha256,source_bytes)
		VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(owner_id,request_id) DO NOTHING RETURNING uploaded_at`,
		id, owner, key, upload.FileName, upload.digest, upload.Size).Scan(&upload.UploadedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		keep = false
		var prior reviewUpload
		prior.Kind = upload.Kind
		err = s.db.QueryRow(ctx, `SELECT id::text,file_name,source_sha256,source_bytes,uploaded_at
			FROM report_ai_review_uploads WHERE owner_id=$1 AND request_id=$2`, owner, key).
			Scan(&prior.ID, &prior.FileName, &prior.digest, &prior.Size, &prior.UploadedAt)
		if err == nil && (prior.FileName != upload.FileName || prior.digest != upload.digest || prior.Size != upload.Size) {
			return reviewUpload{}, ErrConflict
		}
		return prior, err
	}
	var databaseError *pgconn.PgError
	if errors.As(err, &databaseError) {
		keep = false
	}
	return upload, err
}

func (s *Service) uploadFile(id string) string { return filepath.Join(s.root, "uploads", id+".pdf") }

// readUpload 用途：按当前审核账号读取其独立原件元数据。
// 参数：ctx 提供平台身份，id 为服务器登记的材料标识。
// 返回值：私有原件，未知标识或非本人访问返回 ErrNotFound。
func (s *Service) readUpload(ctx context.Context, id string) (reviewUpload, error) {
	actor, ok := access.Current(ctx)
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) || !validID(id) {
		return reviewUpload{}, ErrNotFound
	}
	upload := reviewUpload{Attachment: cases.Attachment{ID: id, Kind: "report_file"}}
	err := s.db.QueryRow(ctx, `SELECT file_name,source_bytes,source_sha256,uploaded_at
		FROM report_ai_review_uploads WHERE id=$1 AND owner_id=$2`, id, actor.ID).
		Scan(&upload.FileName, &upload.Size, &upload.digest, &upload.UploadedAt)
	return upload, sourceError(err)
}

// reviewSource 用途：解析可审阅的正式报告或独立上传原件。
// 参数：ctx 为当前账号上下文，id 为报告或上传标识。
// 返回值：材料版本和可选的独立原件，访问受对应业务权限约束。
func (s *Service) reviewSource(ctx context.Context, id string) (int64, *reviewUpload, error) {
	if !validID(id) {
		return 0, nil, ErrNotFound
	}
	snapshot, err := s.records.ReportMaterials(ctx, id)
	if !errors.Is(err, cases.ErrNotFound) {
		return snapshot.Revision, nil, err
	}
	upload, err := s.readUpload(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	return 0, &upload, nil
}

// uploadedPDFHTTP 用途：按当前账号和冻结材料身份提供原件预览及页码读取。
// 参数：w、r 为已鉴权的响应和预览请求。
// 返回值：无。支持 Range，HEAD 校验已保存的文件摘要。
func (s *Service) uploadedPDFHTTP(w http.ResponseWriter, r *http.Request) {
	upload, err := s.readUpload(r.Context(), r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if s.root == "" {
		reply(w, 0, nil, ErrUnavailable)
		return
	}
	file, err := os.Open(s.uploadFile(upload.ID))
	if err != nil {
		reply(w, 0, nil, sourceError(err))
		return
	}
	defer file.Close()
	if r.Method == http.MethodHead {
		hash := sha256.New()
		size, err := io.Copy(hash, io.LimitReader(file, upload.Size+1))
		if err != nil || size != upload.Size || hex.EncodeToString(hash.Sum(nil)) != upload.digest {
			reply(w, 0, nil, ErrConflict)
			return
		}
		w.Header().Set("X-Report-SHA256", upload.digest)
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, upload.FileName, upload.UploadedAt, file)
}
