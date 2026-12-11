// Package aireview 连接正式 Parser 与 Reviewer，保存按报告隔离的审核任务。
package aireview

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/cases"
)

var (
	ErrNotFound    = errors.New("report review resource not found")
	ErrConflict    = errors.New("report review input changed or task active")
	ErrUnavailable = errors.New("report review runner unavailable")
	ErrInput       = errors.New("invalid report review input")
	ErrCapacity    = errors.New("report review queue full")
)

const (
	modeDeterministic = "DETERMINISTIC"
	modeSemantic      = "SEMANTIC"
	modeFull          = "AI"
)

// usesReviewModel 判断任务是否需要通过审核模型的配置与封锁检查。
func usesReviewModel(mode string) bool { return mode == modeSemantic || mode == modeFull }

// Engine 将冻结原件通过正式 CLI 转为已验证的审核结果。
type Engine interface {
	Profile() string
	Capabilities() Capabilities
	Execute(context.Context, Input, func(string) error) (Output, error)
}

type Capabilities struct {
	Profile          string   `json:"profile,omitempty"`
	Enabled          bool     `json:"enabled"`
	Modes            []string `json:"modes"`
	MaxPages         int      `json:"maxPages"`
	ParserCalls      int      `json:"parserCalls"`
	ReviewCalls      int      `json:"reviewCalls"`
	MaxTokens        int      `json:"maxTokens"`
	ProcessingNotice string   `json:"processingNotice"`
	DecisionsEnabled bool     `json:"decisionsEnabled"`
}

type Input struct {
	Job             Job
	Directory       string
	ParentDirectory string
	ParentSHA256    string
}

type Output struct {
	Result            json.RawMessage
	PublicationSHA256 string
	archiveSHA256     string
}

type StartInput struct {
	AttachmentID     string `json:"attachmentId"`
	ExpectedProfile  string `json:"expectedProfile"`
	ExpectedRevision int64  `json:"expectedRevision"`
	Pages            string `json:"pages"`
	Mode             string `json:"mode"`
	IdempotencyKey   string `json:"idempotencyKey"`
	ParentID         string `json:"parentRunId,omitempty"`
	Authorized       bool   `json:"authorizeExternalProcessing"`
}

type Job struct {
	ID               string     `json:"id"`
	ReportID         string     `json:"reportId"`
	RequestedBy      string     `json:"requestedBy"`
	AttachmentID     string     `json:"attachmentId"`
	FileName         string     `json:"fileName"`
	SourceSHA256     string     `json:"sourceSha256"`
	SourceBytes      int64      `json:"sourceBytes"`
	MaterialRevision int64      `json:"materialRevision"`
	Pages            string     `json:"pages"`
	Mode             string     `json:"mode"`
	Profile          string     `json:"profile"`
	ParentID         string     `json:"parentRunId,omitempty"`
	Status           string     `json:"status"`
	CancelRequested  bool       `json:"cancelRequested"`
	Stale            bool       `json:"stale"`
	FailureCode      string     `json:"failureCode,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	StartedAt        *time.Time `json:"startedAt,omitempty"`
	FinishedAt       *time.Time `json:"finishedAt,omitempty"`
	hasResult        bool
}

// Service 持有原平台材料、审核队列与受控 CLI；不保存浏览器凭据。
type Service struct {
	db       *pgxpool.Pool
	records  *cases.Service
	accounts *access.Service
	engine   Engine
	root     string
}

// New 用途：创建复用原报告材料和账号权限的任务服务。
// 参数：db 为业务库；records 为原材料服务；engine 为可信 CLI；root 为私有任务目录。
// 返回值：服务或目录错误；engine 为空时仅允许查询已有结果。
func New(db *pgxpool.Pool, records *cases.Service, engine Engine, root string) (*Service, error) {
	if root == "" {
		if engine != nil {
			return nil, ErrInput
		}
		return &Service{db: db, records: records, accounts: access.New(db)}, nil
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("审核任务目录必须为仅当前用户可访问的真实目录")
	}
	uploads := filepath.Join(root, "uploads")
	if err = os.MkdirAll(uploads, 0700); err != nil {
		return nil, err
	}
	info, err = os.Lstat(uploads)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("审核原件目录必须为仅当前用户可访问的真实目录")
	}
	return &Service{db: db, records: records, accounts: access.New(db), engine: engine, root: root}, nil
}

// VerifySchema 用途：检查独立审核服务所需的已应用迁移。
// 参数：ctx 控制查询期限，db 为共享业务库。
// 返回值：审核迁移不齐全或数据库无法访问时返回错误。
func VerifySchema(ctx context.Context, db *pgxpool.Pool) error {
	required := []string{
		"109_report_ai_review.sql", "112_report_ai_review_semantic_mode.sql",
		"116_report_ai_review_uploads.sql", "117_report_ai_review_decisions.sql",
	}
	var ready int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM schema_migrations WHERE name=ANY($1)`, required).Scan(&ready); err != nil {
		return errors.New("审核服务无法核对数据库迁移")
	}
	if ready != len(required) {
		return errors.New("审核服务所需的数据库迁移未完成")
	}
	return nil
}

func validID(id string) bool {
	var out pgtype.UUID
	return len(id) == 36 && out.Scan(id) == nil && out.Valid && strings.EqualFold(id, out.String())
}

func newID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("生成审核任务标识: %w", err)
	}
	raw[6] = (raw[6] & 15) | 64
	raw[8] = (raw[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:]), nil
}

// ParsePages 用途：校验显式物理页范围，拒绝重复、逆序及超预算选页。
// 参数：raw 为页号及闭区间；maximum 为本次允许的最大页数。
// 返回值：递增页号列表和规范字符串，输入错误时返回 ErrInput。
func ParsePages(raw string, maximum int) ([]int, string, error) {
	if raw == "" || len(raw) > 4096 || maximum < 1 {
		return nil, "", ErrInput
	}
	seen := map[int]bool{}
	for _, part := range strings.Split(raw, ",") {
		pair := strings.Split(strings.TrimSpace(part), "-")
		if len(pair) > 2 {
			return nil, "", ErrInput
		}
		first, err := strconv.Atoi(pair[0])
		if err != nil || first < 1 || first > 100000 {
			return nil, "", ErrInput
		}
		last := first
		if len(pair) == 2 {
			last, err = strconv.Atoi(pair[1])
			if err != nil || last < first || last > 100000 {
				return nil, "", ErrInput
			}
		}
		if last-first+1 > maximum || len(seen)+last-first+1 > maximum {
			return nil, "", ErrInput
		}
		for n := first; n <= last; n++ {
			if seen[n] {
				return nil, "", ErrInput
			}
			seen[n] = true
		}
	}
	pages := make([]int, 0, len(seen))
	for n := range seen {
		pages = append(pages, n)
	}
	sort.Ints(pages)
	ranges := []string{}
	for i := 0; i < len(pages); {
		j := i
		for j+1 < len(pages) && pages[j+1] == pages[j]+1 {
			j++
		}
		text := strconv.Itoa(pages[i])
		if j > i {
			text += "-" + strconv.Itoa(pages[j])
		}
		ranges = append(ranges, text)
		i = j + 1
	}
	return pages, strings.Join(ranges, ","), nil
}

func (s *Service) directory(id string) string { return filepath.Join(s.root, id) }

// Start 用途：鉴权并冻结本次材料，原子登记幂等且独立的任务。
// 参数：ctx 携带原平台身份；reportID 为备案报告或独立上传标识；in 为页范围、材料版本和出站授权。
// 返回值：新任务或同一请求的已有任务；版本冲突、容量及归属错误分别返回。
// 事务：锁定报告及队列准入；提交状态不明时保留私有原件，不删除可能已登记的输入。
func (s *Service) Start(ctx context.Context, reportID string, in StartInput) (Job, error) {
	sourceRevision, uploaded, err := s.reviewSource(ctx, reportID)
	if err != nil {
		return Job{}, sourceError(err)
	}
	actor, ok := access.Current(ctx)
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		return Job{}, ErrNotFound
	}
	if !validID(in.AttachmentID) || !validID(in.IdempotencyKey) || (in.ParentID != "" && !validID(in.ParentID)) || !in.Authorized {
		return Job{}, ErrInput
	}
	maximum := 1000
	if s.engine != nil {
		maximum = s.engine.Capabilities().MaxPages
	}
	if in.Pages != "all" {
		_, in.Pages, err = ParsePages(in.Pages, maximum)
		if err != nil {
			return Job{}, err
		}
	}
	if in.Mode != modeDeterministic && !usesReviewModel(in.Mode) {
		return Job{}, ErrInput
	}
	encoded, _ := json.Marshal(in)
	requestHash := hashBytes(encoded)
	existing, body, err := s.byKey(ctx, reportID, actor.ID, in.IdempotencyKey, sourceRevision)
	if err == nil {
		if body != requestHash {
			return Job{}, ErrConflict
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Job{}, err
	}
	if s.engine == nil || !hasMode(s.engine.Capabilities().Modes, in.Mode) {
		return Job{}, ErrUnavailable
	}
	if usesReviewModel(in.Mode) {
		blocked, err := s.profileBlocked(ctx, s.engine.Profile())
		if err != nil {
			return Job{}, err
		}
		if blocked {
			return Job{}, ErrUnavailable
		}
	}
	if in.ExpectedProfile != s.engine.Profile() || sourceRevision != in.ExpectedRevision {
		return Job{}, ErrConflict
	}
	var original *os.File
	var attachment cases.Attachment
	if uploaded == nil {
		original, attachment, err = s.records.OpenReportSource(ctx, reportID, in.AttachmentID)
	} else {
		if in.AttachmentID != uploaded.ID {
			return Job{}, ErrNotFound
		}
		attachment = uploaded.Attachment
		original, err = os.Open(s.uploadFile(uploaded.ID))
	}
	if err != nil {
		return Job{}, sourceError(err)
	}
	defer original.Close()
	if !strings.EqualFold(filepath.Ext(attachment.FileName), ".pdf") {
		return Job{}, ErrInput
	}
	id, err := newID()
	if err != nil {
		return Job{}, err
	}
	job := Job{ID: id, ReportID: reportID, RequestedBy: actor.ID, AttachmentID: attachment.ID, FileName: attachment.FileName, MaterialRevision: sourceRevision, Pages: in.Pages, Mode: in.Mode, Profile: s.engine.Profile(), ParentID: in.ParentID}
	dir := s.directory(job.ID)
	if err = os.Mkdir(dir, 0700); err != nil {
		return Job{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	target, err := os.OpenFile(filepath.Join(dir, "original.pdf"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Job{}, err
	}
	h := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(target, h), io.LimitReader(original, (512<<20)+1))
	syncErr := target.Sync()
	closeErr := target.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || size != attachment.Size || size < 1 || size > 512<<20 {
		return Job{}, ErrConflict
	}
	if in.Pages == "all" {
		pageCount, err := reportPageCount(ctx, filepath.Join(dir, "original.pdf"))
		if err != nil || pageCount < 1 || pageCount > maximum {
			return Job{}, ErrInput
		}
		_, in.Pages, err = ParsePages("1-"+strconv.Itoa(pageCount), maximum)
		if err != nil {
			return Job{}, err
		}
	}
	job.SourceSHA256, job.SourceBytes = hex.EncodeToString(h.Sum(nil)), size
	if uploaded != nil && job.SourceSHA256 != uploaded.digest {
		return Job{}, ErrConflict
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	// 平台发布复用这把锁，保证队列清空后到容器切换前不接入新任务。
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(271123889)"); err != nil {
		return Job{}, err
	}
	// 全局准入锁后再次检查幂等键，覆盖两个请求同时通过首次查询的情况。
	var priorHash string
	err = tx.QueryRow(ctx, "SELECT request_sha256 FROM report_ai_review_runs WHERE COALESCE(report_id,upload_id)=$1 AND requested_by=$2 AND idempotency_key=$3", reportID, actor.ID, in.IdempotencyKey).Scan(&priorHash)
	if err == nil {
		if priorHash != requestHash {
			return Job{}, ErrConflict
		}
		if err = tx.Rollback(ctx); err != nil {
			return Job{}, err
		}
		prior, _, err := s.byKey(ctx, reportID, actor.ID, in.IdempotencyKey, sourceRevision)
		return prior, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Job{}, err
	}
	var revision int64
	if uploaded == nil {
		err = tx.QueryRow(ctx, "SELECT material_revision FROM business_cases WHERE id=$1 AND kind='report' AND discarded_at IS NULL FOR SHARE", reportID).Scan(&revision)
	} else {
		err = tx.QueryRow(ctx, "SELECT 0::bigint FROM report_ai_review_uploads WHERE id=$1 AND owner_id=$2 FOR SHARE", reportID, actor.ID).Scan(&revision)
	}
	if err != nil {
		return Job{}, sourceError(err)
	}
	if revision != sourceRevision {
		return Job{}, ErrConflict
	}
	var count int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM report_ai_review_runs WHERE status IN ('QUEUED','PARSING','REVIEWING','VALIDATING')").Scan(&count); err != nil {
		return Job{}, err
	}
	if count >= 128 {
		return Job{}, ErrCapacity
	}
	if in.ParentID != "" {
		var matches bool
		err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM report_ai_review_runs WHERE id=$1 AND COALESCE(report_id,upload_id)=$2 AND source_sha256=$3 AND status IN ('COMPLETED','COMPLETED_WITH_GAPS') AND result IS NOT NULL)", in.ParentID, reportID, job.SourceSHA256).Scan(&matches)
		if err != nil {
			return Job{}, err
		}
		if !matches {
			return Job{}, ErrConflict
		}
	}
	const insert = `INSERT INTO report_ai_review_runs(id,report_id,upload_id,requested_by,idempotency_key,
		request_sha256,attachment_id,file_name,source_sha256,source_bytes,material_revision,pages,mode,profile,parent_id) `
	query := insert + `
      SELECT $1,$2,NULL,$3,$4,$5,a.id,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,'')::uuid
      FROM case_attachments a WHERE a.id=$6 AND a.case_id=$2 AND a.kind='report_file'
        AND (a.upload_digest IS NULL OR a.upload_digest=$8) RETURNING ` + jobFields
	if uploaded != nil {
		query = insert + `
			SELECT $1,NULL,$2,$3,$4,$5,u.id,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,'')::uuid
			FROM report_ai_review_uploads u WHERE u.id=$6 AND u.id=$2 AND u.owner_id=$3
				AND u.source_sha256=$8 AND u.source_bytes=$9 RETURNING ` + jobFields
	}
	job, err = scanJob(tx.QueryRow(ctx, query, job.ID, reportID, actor.ID, in.IdempotencyKey, requestHash, attachment.ID, attachment.FileName, job.SourceSHA256, size, revision, in.Pages, in.Mode, job.Profile, in.ParentID), revision)
	if err != nil {
		var constraint *pgconn.PgError
		if errors.As(err, &constraint) && constraint.Code == "23505" {
			return Job{}, ErrConflict
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return Job{}, ErrConflict
		}
		return Job{}, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO report_ai_review_events(run_id,stage) VALUES($1,'QUEUED')", job.ID); err != nil {
		return Job{}, err
	}
	keep = true
	if err = tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	return job, nil
}

func sourceError(err error) error {
	if errors.Is(err, cases.ErrNotFound) || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}
func hashBytes(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func hasMode(modes []string, mode string) bool {
	for _, v := range modes {
		if v == mode {
			return true
		}
	}
	return false
}
