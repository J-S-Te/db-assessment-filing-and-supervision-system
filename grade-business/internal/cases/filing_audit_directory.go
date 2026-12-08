package cases

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/access"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

const (
	directoryHistoryLimit = 12
	directoryHistoryBytes = 24 << 20
	directoryHistoryTime  = 3 * time.Second
)

type filingDirectoryScope struct {
	code       string
	record     filingaudit.DirectoryAuditRecord
	history    []string
	incomplete bool
}

// FilingAuditDirectoryChecks 用途 在本地核查本案单位档案及同单位有效批准历史。
// 参数 ctx 为已授权审核任务，id 为当前案件，docs 为本批备案原件。
// 返回值 保留原件出处的本机回执，查询失败时返回错误。
func (s *Service) FilingAuditDirectoryChecks(ctx context.Context, id string,
	docs []filingaudit.Document,
) ([]filingaudit.AuditSubcheck, error) {
	codes := filingaudit.FilingDirectoryCreditCodes(docs)
	scope, err := s.filingAuditDirectoryScope(ctx, id, codes)
	if err != nil {
		return nil, err
	}
	if scope.code == "" {
		return filingaudit.PlanDirectoryAuditChecks(docs, nil), nil
	}
	registry := map[string]filingaudit.DirectoryAuditRecord{scope.code: scope.record}
	if len(scope.history) != 0 {
		numbers, complete := s.readFilingDirectoryHistory(ctx, scope)
		current, err := s.filingAuditDirectoryScope(ctx, id, codes)
		if err == nil {
			registry = nil
			if current.code != "" {
				if current.code == scope.code && slices.Equal(current.history, scope.history) {
					current.record.ApprovedObjects = numbers
					current.record.HistoryComplete = complete && !current.incomplete
				}
				registry = map[string]filingaudit.DirectoryAuditRecord{current.code: current.record}
			}
		}
	}
	return filingaudit.PlanDirectoryAuditChecks(docs, registry), nil
}

const directoryValidHistory = `f.kind='filing' AND f.status='approved' AND f.discarded_at IS NULL
	AND f.cancelled_at IS NULL AND NOT f.filing_number_provisional AND btrim(f.number)<>''`

// filingAuditDirectoryScope 用途 同时以本案单位权限和表一信用代码限制名录与已批准历史的读取范围。
// 参数 ctx、id、codes 为任务授权上下文、当前案件及原件实填代码。
// 返回值 命中的当前单位和同单位有效案件版本，以及是否存在未绑定的可能历史。
func (s *Service) filingAuditDirectoryScope(ctx context.Context, id string,
	codes []string,
) (filingDirectoryScope, error) {
	var scope filingDirectoryScope
	if !validID(id) || len(codes) == 0 {
		return scope, nil
	}
	err := s.db.QueryRow(ctx, `WITH audit_unit AS (
		SELECT c.id AS filing_id,u.id,u.name,u.scope_name,u.code,u.district,u.affiliation,u.superior_department
		FROM business_cases c JOIN directory_parties u ON u.id=c.directory_unit_id
		WHERE c.id=$1 AND c.kind='filing' AND c.discarded_at IS NULL AND c.cancelled_at IS NULL
		  AND u.kind='unit' AND u.status='active' AND u.merged_into_id IS NULL AND u.code=ANY($2::text[])
		  AND ($3::text[] IS NULL OR btrim(u.district)=ANY($3::text[]))
		  AND ($4='' OR u.id=NULLIF($4,'')::uuid)
	)
	SELECT u.code,u.name,u.district,COALESCE(u.affiliation,''),COALESCE(u.superior_department,''),
		ARRAY(SELECT f.id::text||':'||f.material_revision::text FROM business_cases f
			WHERE f.id<>u.filing_id AND f.directory_unit_id=u.id AND `+directoryValidHistory+`
			ORDER BY f.id LIMIT $5),
		EXISTS(SELECT 1 FROM business_cases f WHERE f.id<>u.filing_id AND f.directory_unit_id IS NULL
			AND `+directoryValidHistory+`
			AND (f.organization_name IN (u.scope_name,u.name) OR f.directory_snapshot#>>'{unit,code}'=u.code))
	FROM audit_unit u`, id, codes, access.Districts(ctx), operatorUnitID(ctx), directoryHistoryLimit+1).
		Scan(&scope.code, &scope.record.Name, &scope.record.District,
			&scope.record.Affiliation, &scope.record.SuperiorDepartment, &scope.history, &scope.incomplete)
	if errors.Is(err, pgx.ErrNoRows) {
		return filingDirectoryScope{}, nil
	}
	return scope, err
}

// readFilingDirectoryHistory 用途 在有界本机读取中逐件核实多对象历史，不把审批件数当成对象数。
// 参数 ctx 和 scope 为任务上下文及已授权的历史快照。
// 返回值 已确认且去重的对象编号，及全部已通过历史是否核齐。
func (s *Service) readFilingDirectoryHistory(ctx context.Context, scope filingDirectoryScope) ([]string, bool) {
	ctx, cancel := context.WithTimeout(ctx, directoryHistoryTime)
	defer cancel()
	complete := len(scope.history) <= directoryHistoryLimit
	var budget int64 = directoryHistoryBytes
	var objects []string
	for _, versionedID := range scope.history[:min(len(scope.history), directoryHistoryLimit)] {
		if ctx.Err() != nil || budget <= 0 {
			complete = false
			break
		}
		attachments, eligible := s.filingDirectoryHistoryMaterials(ctx, versionedID, &budget)
		if !eligible {
			complete = false
			continue
		}
		id, _, _ := strings.Cut(versionedID, ":")
		docs, _, err := s.FilingAuditContent(ctx, id, attachments, readDirectoryHistoryWord, nil)
		if err != nil {
			complete = false
			continue
		}
		numbers, verified := filingaudit.DirectoryHistoricalObjects(docs, scope.code)
		objects = append(objects, numbers...)
		complete = complete && verified
	}
	slices.Sort(objects)
	return slices.Compact(objects), complete && len(objects) != 0
}

// filingDirectoryHistoryMaterials 用途 只选择同历史版本可确认的正式备案表来源。
// 参数 ctx、versionedID、budget 为任务上下文、带材料版本的已批准案件及剩余读取字节。
// 返回值 备案表、直传件或材料包快照，缺原件、版本漂移或超限时不可核。
func (s *Service) filingDirectoryHistoryMaterials(ctx context.Context, versionedID string,
	budget *int64,
) ([]filingpolicy.Material, bool) {
	id, revision, _ := strings.Cut(versionedID, ":")
	snapshot, err := s.FilingMaterials(ctx, id)
	if err != nil || strconv.FormatInt(snapshot.Revision, 10) != revision {
		return nil, false
	}
	var attachments []filingpolicy.Material
	for _, item := range snapshot.Attachments {
		switch item.Kind {
		case "filing_form", filingpolicy.PackageKind, filingpolicy.DirectDocumentKind:
			if item.Size <= 0 || item.Size > *budget {
				return nil, false
			}
			*budget -= item.Size
			attachments = append(attachments, filingpolicy.Material{
				ID: item.ID, Kind: item.Kind, FileName: item.FileName, Digest: item.Digest,
			})
		}
	}
	return attachments, len(attachments) != 0
}

// readDirectoryHistoryWord 用途 只用本机解析已批准备案原件中的实际表格。
// 参数 ctx、doc、name、source、size 为任务、材料归属、文件名、已限定的存储流和大小。
// 返回值 保有表格结构的原件，或读不出可信对象编号时的解析错误。
func readDirectoryHistoryWord(ctx context.Context, doc filingaudit.Document, name string,
	source io.ReaderAt, size int64,
) (filingaudit.Document, error) {
	lines, err := filingaudit.Parse(ctx, name, source, size, nil)
	doc.Lines = lines
	return doc, err
}
