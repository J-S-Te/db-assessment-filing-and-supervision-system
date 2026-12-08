package cases

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingpolicy"
)

const currentFilingDocumentSQL = "a.kind='" + filingpolicy.DirectDocumentKind +
	"' AND a.superseded_at IS NULL AND a.merge_history_scope IS NULL"

// FilingMaterials 返回在同一数据库快照中读取的备案实际材料和材料版本。
// 参数 ctx 为请求上下文，id 为备案记录标识。
// 返回值 备案材料快照，或记录不存在及数据库错误。
func (s *Service) FilingMaterials(ctx context.Context, id string) (MaterialSnapshot, error) {
	return s.materials(ctx, filing, id)
}

// materials 返回指定记录的附件版本和成员。
// 参数 ctx 为请求上下文，kind 为业务类型，id 为记录标识。
// 返回值 一致的附件快照，或归属及数据库错误。
func (s *Service) materials(ctx context.Context, kind, id string) (MaterialSnapshot, error) {
	return s.materialsInScope(ctx, kind, id, "")
}

// materialsInScope 用途为查询当前归属记录的有效附件及材料版本。
// 参数 ctx 携带可选运营单位，kind 和 id 指定记录，institution 为可选机构范围。
// 返回值 一致的附件快照或数据库错误。
func (s *Service) materialsInScope(ctx context.Context, kind, id, institution string) (MaterialSnapshot, error) {
	if !validID(id) {
		return MaterialSnapshot{}, ErrNotFound
	}
	rows, err := s.db.Query(ctx, `
		SELECT c.material_revision,a.id::text,a.kind,a.file_name,a.size_bytes,a.uploaded_at,a.upload_digest,
		  c.operator_origin AND a.id IS NOT NULL AND `+currentFilingDocumentSQL+`
		FROM business_cases c LEFT JOIN business_cases f ON f.id=c.filing_id
		LEFT JOIN case_attachments a ON c.id=a.case_id AND a.superseded_at IS NULL
		  AND ($4='' OR a.merge_history_scope=$4 OR (a.merge_history_scope IS NULL
		    AND c.organization_name=$4 AND`+operatorFilingBinding("$6")+`))
		WHERE c.kind=$1 AND c.id=$2 AND c.discarded_at IS NULL
		  AND ($3='' OR c.assessment_org=$3)
		  AND ($4='' OR (c.kind='filing' AND (a.id IS NOT NULL OR
		    (c.organization_name=$4 AND`+operatorFilingBinding("$6")+`))))`+caseReadScope("$5")+`
		ORDER BY a.uploaded_at,a.id`, kind, id, institution, operatorFilingScope(ctx), access.Districts(ctx), operatorUnitID(ctx))
	if err != nil {
		return MaterialSnapshot{}, err
	}
	defer rows.Close()
	return readMaterials(rows, kind)
}

// readMaterials 用途为将可空的连接结果转成实际附件及当前必传类别快照。
// 参数 rows 为数据库返回的记录和附件列，kind 为此次办理的业务类型。
// 返回值 数据库读取得到的快照，或没有该记录及数据库错误。
func readMaterials(rows pgx.Rows, kind string) (MaterialSnapshot, error) {
	out := MaterialSnapshot{Attachments: []Attachment{}}
	found, directDocument := false, false
	for rows.Next() {
		var id, materialKind, name, digest *string
		var size *int64
		var uploaded *time.Time
		var currentDocument bool
		if err := rows.Scan(&out.Revision, &id, &materialKind, &name, &size, &uploaded, &digest, &currentDocument); err != nil {
			return MaterialSnapshot{}, err
		}
		found = true
		directDocument = directDocument || currentDocument
		if id != nil {
			item := Attachment{ID: *id, Kind: *materialKind, FileName: *name, Size: *size, UploadedAt: *uploaded, Digest: digestValue(digest)}
			item.CoversKinds = packageCoverage(item.Kind)
			out.Attachments = append(out.Attachments, item)
		}
	}
	if err := rows.Err(); err != nil {
		return MaterialSnapshot{}, err
	}
	if !found {
		return MaterialSnapshot{}, ErrNotFound
	}
	if directDocument {
		out.RequiredMaterials = []string{filingpolicy.DirectDocumentKind}
	} else if kind == filing {
		out.RequiredMaterials = filingpolicy.InitialKinds()
	}
	return out, nil
}

// digestValue 用途 把可空的上传摘要转成空字符串，避免上层区分 nil 与空值。
// 参数 digest 为附件行的 upload_digest 列。
// 返回值 摘要文本；列为空时返回空字符串。
func digestValue(digest *string) string {
	if digest == nil {
		return ""
	}
	return *digest
}

// insertAttachment 用途为登记已校验的材料并原子替换同类申报端备案附件。
// 参数 ctx 为请求上下文，kind 和 id 标识父记录，institution 为可选机构范围，uploaded 为上传文件。
// 返回值 已登记附件、是否复用同一材料，或父记录状态、归属及写入错误。
func (s *Service) insertAttachment(ctx context.Context, kind, id, institution string,
	uploaded attachmentRow,
) (Attachment, bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Attachment{}, false, err
	}
	defer tx.Rollback(ctx)
	current, err := lockRecord(ctx, tx, kind, id)
	if err != nil {
		return Attachment{}, false, err
	}
	if err := validateMaterialUpload(ctx, tx, current, kind, id, institution, uploaded); err != nil {
		return Attachment{}, false, err
	}
	replace := kind == filing && scopedMaterialUpload(ctx, kind, institution != "")
	row, reused, err := persistMaterial(ctx, tx, id, uploaded, replace)
	if err != nil {
		return Attachment{}, false, err
	}
	if replace {
		if err := supersedeFilingMaterials(ctx, tx, id, row, reused); err != nil {
			return Attachment{}, false, err
		}
	}
	row.CoversKinds = packageCoverage(row.Kind)
	if err := closeValidatedMaterial(ctx, tx, id, row); err != nil {
		return Attachment{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Attachment{}, false, err
	}
	if kind == filing && !reused {
		s.notifyFilingWarmRequest()
	}
	return row, reused, nil
}

// validateMaterialUpload 用途为核对持锁后的归属、材料类别、在审限制和重发标识。
// 参数 ctx、tx 为写入事务，current 是锁定记录，kind、id、institution 与 upload 指定待办上传。
// 返回值 可处理时为空，或材料归属、状态和参数错误。
func validateMaterialUpload(ctx context.Context, tx pgx.Tx, current stateRow, kind, id,
	institution string, upload attachmentRow,
) error {
	if err := current.checkInstitutionEdit(institution); err != nil {
		return err
	}
	if !caseEditable(ctx, kind, current.status, current.operatorOrigin) {
		return ErrConflict
	}
	if !allowedUploadKind(kind, upload.Kind, current.submissionProfile, scopedMaterialUpload(ctx, kind, institution != "")) {
		return ErrInvalid
	}
	if kind == filing {
		if err := validateFilingDocumentReplacement(ctx, tx, id, upload.Kind); err != nil {
			return err
		}
	}
	if kind == report && current.requiresInitialFilingScope(institution) {
		if err := lockReportFiling(ctx, tx, current.filingID, current.assessmentOrg); err != nil {
			return err
		}
	}
	return ensureRetryIssue(ctx, tx, id, institution, upload)
}

// validateFilingDocumentReplacement 用途为核对补传材料是否符合原有备案提交方式。
// 参数 ctx 为办理范围，tx 为已锁定备案的事务，id 为备案标识，kind 为拟上传的类别。
// 返回值 符合提交方式时为空，否则返回类别或数据库错误。
func validateFilingDocumentReplacement(ctx context.Context, tx pgx.Tx, id, kind string) error {
	directUpload := kind == filingpolicy.DirectDocumentKind
	if operatorFilingScope(ctx) == "" {
		if directUpload {
			return ErrInvalid
		}
		return nil
	}
	var direct bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM case_attachments a
		WHERE a.case_id=$1 AND `+currentFilingDocumentSQL+`)`, id).Scan(&direct)
	if err == nil && direct != directUpload {
		return ErrInvalid
	}
	return err
}

// persistMaterial 用途为复用同类最新有效文件，或登记新附件并推进版本。
// 参数 ctx、tx 为已锁定业务记录的事务，id、uploaded 指定文件与父记录，replace 表示备案同类覆盖上传。
// 返回值 实际附件、是否复用现有附件，或写入错误。
func persistMaterial(ctx context.Context, tx pgx.Tx, id string, uploaded attachmentRow, replace bool) (Attachment, bool, error) {
	row := uploaded.Attachment
	if uploaded.digest != "" {
		existing, err := lastMatchingMaterial(ctx, tx, id, uploaded, replace)
		if err == nil {
			return existing, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Attachment{}, false, err
		}
	}
	err := tx.QueryRow(ctx, `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes,upload_digest)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,'')) RETURNING id::text,uploaded_at`,
		id, row.Kind, row.FileName, uploaded.fileKey, row.Size, uploaded.digest).
		Scan(&row.ID, &row.UploadedAt)
	if err != nil {
		return Attachment{}, false, err
	}
	return row, false, advanceMaterialRevision(ctx, tx, id)
}

// supersedeFilingMaterials 用途为停用当前归属内的同类旧件并保留历史引用。
// 参数 ctx、tx 为事务，id 为备案标识，row 为保留的材料，reused 表示登记阶段复用了现有文件。
// 返回值 替换或同步材料版本失败时返回数据库错误。
func supersedeFilingMaterials(ctx context.Context, tx pgx.Tx, id string, row Attachment, reused bool) error {
	result, err := tx.Exec(ctx, `UPDATE case_attachments SET superseded_at=clock_timestamp()
		WHERE case_id=$1 AND kind=$2 AND id<>$3 AND superseded_at IS NULL AND merge_history_scope IS NULL`,
		id, row.Kind, row.ID)
	if err != nil {
		return err
	}
	if reused && result.RowsAffected() > 0 {
		return advanceMaterialRevision(ctx, tx, id)
	}
	return nil
}

// advanceMaterialRevision 用途为同步推进业务编辑版本与材料快照版本。
// 参数 ctx、tx 为写入上下文及事务，id 为已锁定的业务记录。
// 返回值 版本更新的数据库错误，成功时为空。
func advanceMaterialRevision(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `UPDATE business_cases
		SET version=version+1,material_revision=material_revision+1 WHERE id=$1`, id)
	return err
}

// lastMatchingMaterial 用途为匹配该类别最新有效的同名同内容文件，避免重复写入。
// 参数 ctx、tx、id 为记录查询范围，uploaded 为待校验的文件，replace 表示只复用备案当前归属文件。
// 返回值 匹配材料；没有或已被其他材料替换时为 pgx.ErrNoRows。
func lastMatchingMaterial(ctx context.Context, tx pgx.Tx, id string, uploaded attachmentRow,
	replace bool,
) (Attachment, error) {
	var row Attachment
	err := tx.QueryRow(ctx, `SELECT id::text,kind,file_name,size_bytes,uploaded_at FROM (
		SELECT id,kind,file_name,size_bytes,uploaded_at,upload_digest
		FROM case_attachments WHERE case_id=$1 AND kind=$2 AND superseded_at IS NULL
		  AND (NOT $5::bool OR merge_history_scope IS NULL)
		ORDER BY uploaded_at DESC,id DESC LIMIT 1
	) latest WHERE upload_digest=$3 AND file_name=$4`,
		id, uploaded.Kind, uploaded.digest, uploaded.FileName, replace).
		Scan(&row.ID, &row.Kind, &row.FileName, &row.Size, &row.UploadedAt)
	return row, err
}

// packageCoverage 用途为给已登记的合格备案包提供覆盖的附件类别。
// 参数 kind 为服务端已校验或已登记的附件类别。
// 返回值 备案包覆盖的基础类别，单件附件为空。
func packageCoverage(kind string) []string {
	if kind == filingpolicy.PackageKind {
		return filingpolicy.InitialKinds()
	}
	return nil
}

// closeValidatedMaterial 用途为按已登记附件的实际覆盖范围关闭材料异常。
// 参数 ctx、tx 为材料事务，id 为父记录，row 为已验证的附件。
// 返回值 异常和关闭通知均写入时为 nil，否则返回事务错误。
func closeValidatedMaterial(ctx context.Context, tx pgx.Tx, id string, row Attachment) error {
	categories := append([]string{row.Kind}, row.CoversKinds...)
	return closeMaterialIssues(ctx, tx, id, categories, &row.ID)
}

// readAttachment 用途为查找归属于指定业务记录的单个有效附件。
// 参数 ctx 携带可选运营单位，kind、id 和 materialID 指定父记录及附件，institution 为可选机构范围。
// 返回值 附件元数据及内部存储键，或未找到和数据库错误。
func (s *Service) readAttachment(ctx context.Context, kind, id, materialID, institution string) (attachmentRow, error) {
	if !validID(id) || !validID(materialID) {
		return attachmentRow{}, ErrNotFound
	}
	var a attachmentRow
	err := s.db.QueryRow(ctx, `
		SELECT a.id::text,a.kind,a.file_name,a.size_bytes,a.uploaded_at,a.file_key
		FROM case_attachments a JOIN business_cases c ON a.case_id=c.id
		LEFT JOIN business_cases f ON f.id=c.filing_id
		WHERE c.kind=$1 AND c.id=$2 AND a.id=$3 AND c.discarded_at IS NULL AND a.superseded_at IS NULL
		  AND ($4='' OR c.assessment_org=$4)
		  AND ($5='' OR (c.kind='filing' AND (a.merge_history_scope=$5 OR
		    (a.merge_history_scope IS NULL AND c.organization_name=$5 AND`+operatorFilingBinding("$7")+`))))`+caseReadScope("$6"),
		kind, id, materialID, institution, operatorFilingScope(ctx), access.Districts(ctx), operatorUnitID(ctx)).
		Scan(&a.ID, &a.Kind, &a.FileName, &a.Size, &a.UploadedAt, &a.fileKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return attachmentRow{}, ErrNotFound
	}
	return a, err
}

// ReportMaterials 用途：复用原辖区和归属判定读取测评报告材料快照。
// 参数：ctx 为已验证的平台身份；id 为测评报告标识。
// 返回值：同一快照的材料和版本，越权或不存在均返回 ErrNotFound。
func (s *Service) ReportMaterials(ctx context.Context, id string) (MaterialSnapshot, error) {
	return s.materials(ctx, report, id)
}
