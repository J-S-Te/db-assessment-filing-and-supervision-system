package cases

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/access"
)

var (
	errReportFilingChanged          = errors.New("selected filing is no longer the unique active match")
	errReportImportFilingLocked     = errors.New("imported report filing is fixed")
	errReportImportMetadataRequired = errors.New("imported report registration is incomplete")
)

const reportFilingColumns = `f.id::text,f.number,f.assessment_org`

const reportFilingSource = ` FROM business_cases f WHERE f.kind='filing'
	AND f.status='approved' AND f.discarded_at IS NULL AND f.cancelled_at IS NULL`

type reportFilingBinding struct {
	ID, Number, AssessmentOrg string
}

// batchReportFilings 用途为按原件名称批量匹配当前范围内通过且有效的备案。
// 参数 ctx 为已验证办理范围，names 为从合规文件名拆出的单位名和系统名。
// 返回值 每组精确名称的唯一备案、同名冲突或查询错误。
func (s *Service) batchReportFilings(ctx context.Context, names []reportFileIdentity) (map[reportFileIdentity]reportImportMatch, error) {
	results := make(map[reportFileIdentity]reportImportMatch, len(names))
	if len(names) == 0 {
		return results, nil
	}
	organizations, systems := reportImportNameArrays(names)
	query := `SELECT name.organization,name.system,filing.*` + reportImportNameRows +
		` CROSS JOIN LATERAL (SELECT ` + reportFilingColumns + reportFilingSource +
		` AND f.organization_name COLLATE "C"=name.organization AND f.system_name COLLATE "C"=name.system
		AND ` + access.FilingDistrictScope("f.id", "$1", false) + ` LIMIT 2) filing`
	rows, err := s.db.Query(ctx, query, access.Districts(ctx), organizations, systems)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name reportFileIdentity
		match := reportImportMatch{State: "matched"}
		if err := rows.Scan(&name.organization, &name.system, &match.FilingID, &match.FilingNumber, &match.AssessmentOrg); err != nil {
			return nil, err
		}
		if _, exists := results[name]; exists {
			results[name] = reportImportMatch{State: "ambiguous"}
			continue
		}
		results[name] = match
	}
	return results, rows.Err()
}

// lockReportImportFiling 用途为在写入事务内重新校验文件名与唯一有效备案的关联。
// 参数 ctx、tx 为办理范围与事务，identity 为本次真实文件名，selected 为预览所选备案标识。
// 返回值 当前已锁定的备案绑定，或匹配变化和数据库错误。
func lockReportImportFiling(ctx context.Context, tx pgx.Tx, identity reportFileIdentity, selected string) (reportImportMatch, error) {
	rows, err := tx.Query(ctx, `SELECT `+reportFilingColumns+reportFilingSource+
		` AND f.organization_name COLLATE "C"=$2 AND f.system_name COLLATE "C"=$3 AND `+
		access.FilingDistrictScope("f.id", "$1", true)+` LIMIT 2 FOR SHARE OF f`,
		access.Districts(ctx), identity.organization, identity.system)
	if err != nil {
		return reportImportMatch{}, err
	}
	match, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[reportFilingBinding])
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTooManyRows) || (err == nil && match.ID != selected) {
		return reportImportMatch{}, errReportFilingChanged
	}
	return reportImportMatch{FilingID: match.ID, FilingNumber: match.Number, AssessmentOrg: match.AssessmentOrg}, err
}

// lockApprovedReportFiling 用途为在编辑或送审已导入报告时锁定仍有效的备案。
// 参数 ctx、tx 为办理范围和事务，id 为上传原件时已核对的备案标识。
// 返回值 备案已失效或数据库错误。
func lockApprovedReportFiling(ctx context.Context, tx pgx.Tx, id string) error {
	var found string
	err := tx.QueryRow(ctx, `SELECT f.id::text`+reportFilingSource+
		` AND f.id=$2 AND `+access.FilingDistrictScope("f.id", "$1", true)+` FOR SHARE OF f`,
		access.Districts(ctx), id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrFilingInactive
	}
	return err
}
