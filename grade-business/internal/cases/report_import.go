package cases

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/access"
	"grade-business/internal/directoryref"
)

var (
	errReportImportName  = errors.New("report import name is invalid")
	errReportPlanChanged = errors.New("latest implementation plan is not selectable")
)

type reportFileIdentity struct {
	organization, system string
}

type reportImportSelection struct {
	requestID, targetID, assessmentPersonID string
}

type reportImportMatch struct {
	State            string     `json:"state,omitempty"`
	ImplementationID string     `json:"implementationId,omitempty"`
	FilingID         string     `json:"filingId,omitempty"`
	AssessmentOrg    string     `json:"assessmentOrg,omitempty"`
	FilingNumber     string     `json:"filingNumber,omitempty"`
	PlanStatus       string     `json:"planStatus,omitempty"`
	PlannedStart     string     `json:"plannedStart,omitempty"`
	PlannedEnd       string     `json:"plannedEnd,omitempty"`
	CreatedAt        *time.Time `json:"createdAt,omitempty"`
}

// reportFileNames 用途为校验报告文件并拆分精确匹配所需名称。
// 参数 name 为用户选取的文件名，单位和系统必须由一个半角加号分隔。
// 返回值 备案匹配名称，以及文件名符合约定时的真值。
func reportFileNames(name string) (reportFileIdentity, bool) {
	ext, err := attachmentExtension(name)
	if err != nil || (ext != ".pdf" && ext != ".docx") {
		return reportFileIdentity{}, false
	}
	org, system, ok := strings.Cut(strings.TrimSuffix(name, filepath.Ext(name)), "+")
	org, system = strings.TrimSpace(org), strings.TrimSpace(system)
	return reportFileIdentity{organization: org, system: system}, ok && org != "" && system != "" && !strings.Contains(system, "+")
}

const reportPlanColumns = `i.id::text,i.filing_id::text,i.filing_number,i.status,
	to_char(i.planned_start,'YYYY-MM-DD'),to_char(i.planned_end,'YYYY-MM-DD'),i.created_at`
const reportPlanFrom = ` FROM implementation_reports i JOIN business_cases f ON f.id=i.filing_id
	WHERE i.assessment_org=$1 AND i.archived_at IS NULL
	  AND f.kind='filing' AND f.status='approved' AND f.discarded_at IS NULL
	  AND f.cancelled_at IS NULL AND f.assessment_org=$1`
const reportPlanLatest = ` ORDER BY i.created_at DESC,i.id DESC LIMIT 1`

const latestReportPlanSQL = `SELECT ` + reportPlanColumns + reportPlanFrom +
	` AND i.organization_name=$2 AND i.system_name=$3` + reportPlanLatest

const reportImportNameRows = `
	FROM (SELECT DISTINCT organization,system FROM unnest($2::text[],$3::text[])
	      AS input(organization,system)) name`

const batchReportPlansSQL = `SELECT name.organization,name.system,plan.*` + reportImportNameRows +
	` CROSS JOIN LATERAL (SELECT ` + reportPlanColumns + reportPlanFrom +
	` AND i.organization_name=name.organization AND i.system_name=name.system` + reportPlanLatest + `) plan`

type reportPlanReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// latestReportPlan 用途为查找本机构同名的最新有效实施记录，再判断其审批状态。
// 参数 ctx、reader 为读取上下文与数据库，institution、name 限定范围，lock 表示锁定所选计划。
// 返回值 精确匹配结果与审批状态，或数据库错误。
func latestReportPlan(ctx context.Context, reader reportPlanReader, institution string,
	name reportFileIdentity, lock bool,
) (reportImportMatch, error) {
	query := latestReportPlanSQL
	if lock {
		query += " FOR SHARE OF i"
	}
	match, err := scanReportPlan(reader.QueryRow(ctx, query, institution, name.organization, name.system))
	if errors.Is(err, pgx.ErrNoRows) {
		return reportImportMatch{State: "unmatched"}, nil
	}
	return match, err
}

// scanReportPlan 用途为读取实施计划字段并判断最新计划是否通过。
// 参数 row 为数据库当前行，prefix 为批量查询时在计划字段前返回的匹配名称。
// 返回值 计划、其可选状态及读取错误。
func scanReportPlan(row pgx.Row, prefix ...any) (reportImportMatch, error) {
	var match reportImportMatch
	err := row.Scan(append(prefix, &match.ImplementationID, &match.FilingID, &match.FilingNumber,
		&match.PlanStatus, &match.PlannedStart, &match.PlannedEnd, &match.CreatedAt)...)
	if err != nil {
		return reportImportMatch{}, err
	}
	match.State = "not_approved"
	if match.PlanStatus == approved {
		match.State = "matched"
	}
	return match, nil
}

// batchReportPlans 用途为一次查询获取同一机构各组精确名称的最新有效计划。
// 参数 ctx 用于取消查询，institution 为会话机构，names 为通过格式校验的文件名。
// 返回值 按单位与系统名称索引的计划和数据库错误，找不到的名称不返回记录。
func (s *Service) batchReportPlans(ctx context.Context, institution string,
	names []reportFileIdentity,
) (map[reportFileIdentity]reportImportMatch, error) {
	matches := make(map[reportFileIdentity]reportImportMatch, len(names))
	if len(names) == 0 {
		return matches, nil
	}
	organizations, systems := reportImportNameArrays(names)
	rows, err := s.db.Query(ctx, batchReportPlansSQL, institution, organizations, systems)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name reportFileIdentity
		match, err := scanReportPlan(rows, &name.organization, &name.system)
		if err != nil {
			return nil, err
		}
		matches[name] = match
	}
	return matches, rows.Err()
}

// reportImportNameArrays 用途为把配对的原件名称转成批量查询的参数。
// 参数 names 为原件名称拆出的单位名与系统名。
// 返回值 同序且等长的单位名和系统名数组。
func reportImportNameArrays(names []reportFileIdentity) ([]string, []string) {
	organizations := make([]string, 0, len(names))
	systems := make([]string, 0, len(names))
	for _, name := range names {
		organizations = append(organizations, name.organization)
		systems = append(systems, name.system)
	}
	return organizations, systems
}

// lockedReportPlan 用途为在写入事务中确认所选计划仍是最新通过记录。
// 参数 ctx、tx 控制事务，institution、identity、selected 为本机构文件名及确认的计划。
// 返回值 已锁定的计划，或计划、主备案状态变更与数据库错误。
func lockedReportPlan(ctx context.Context, tx pgx.Tx, institution string,
	identity reportFileIdentity, selected string,
) (reportImportMatch, error) {
	match, err := latestReportPlan(ctx, tx, institution, identity, true)
	if err != nil {
		return reportImportMatch{}, err
	}
	if match.ImplementationID != selected || match.State != "matched" {
		return reportImportMatch{}, errReportPlanChanged
	}
	if err := lockReportFiling(ctx, tx, match.FilingID, institution); err != nil {
		return reportImportMatch{}, err
	}
	// 新实施报备创建时锁住主备案。持有主备案锁后重新读取，可识别刚提交的新计划。
	current, err := latestReportPlan(ctx, tx, institution, identity, false)
	if err == nil && (current.ImplementationID != selected || current.State != "matched") {
		err = errReportPlanChanged
	}
	return current, err
}

// importReport 用途为原子登记匹配后的报告正文，并按入口送审或保存草稿。
// 参数 ctx 控制操作，institution 为空时使用监管备案匹配，selection 为确认关联及可选人员，file 为校验后文件。
// sendForReview 决定正文登记后是否立即提交初审。
// 返回值 实际办理回执、是否复用已有记录和业务或存储错误。
func (s *Service) importReport(ctx context.Context, institution string,
	selection reportImportSelection, identity reportFileIdentity, file attachmentRow, sendForReview bool,
) (mutation, bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return mutation{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,271123882))`, selection.requestID); err != nil {
		return mutation{}, false, err
	}
	prior, err := priorReportImport(ctx, tx, institution, selection, file)
	if !errors.Is(err, pgx.ErrNoRows) {
		if err == nil && sendForReview && prior.Status == draft {
			return mutation{}, false, ErrConflict
		}
		return prior, err == nil, err
	}
	match, err := lockReportImportMatch(ctx, tx, institution, identity, selection.targetID)
	if err != nil {
		return mutation{}, false, err
	}
	if err := insertImportedReport(ctx, tx, institution, selection, match, identity); err != nil {
		return mutation{}, false, err
	}
	if _, _, err := persistMaterial(ctx, tx, selection.requestID, file, false); err != nil {
		return mutation{}, false, err
	}
	result, err := scanMutation(tx.QueryRow(ctx, `SELECT id::text,status,version FROM business_cases WHERE id=$1`, selection.requestID))
	if err != nil {
		return mutation{}, false, err
	}
	if sendForReview {
		result, err = s.changeStatusInTx(ctx, tx, report, selection.requestID, reviewInput{
			versionInput: versionInput{ExpectedVersion: result.Version}, Decision: submit, institution: institution,
		})
		if err != nil {
			return mutation{}, false, err
		}
	}
	return result, false, tx.Commit(ctx)
}

// lockReportImportMatch 用途为按办理入口锁定并复核本次匹配。
// 参数 ctx、tx 为办理范围和事务，institution、identity、selected 描述入口、文件名和所选关联。
// 返回值 持锁的关联或不再符合当前匹配规则的错误。
func lockReportImportMatch(ctx context.Context, tx pgx.Tx, institution string,
	identity reportFileIdentity, selected string,
) (reportImportMatch, error) {
	if institution == "" {
		return lockReportImportFiling(ctx, tx, identity, selected)
	}
	return lockedReportPlan(ctx, tx, institution, identity, selected)
}

// priorReportImport 用途为同一请求返回已有报告，防止重试产生重复记录。
// 参数 ctx、tx 为持有请求锁的事务，institution、selection、file 描述首次上传内容。
// 返回值 业务回执、未找到时的 pgx.ErrNoRows，或标识冲突与数据库错误。
func priorReportImport(ctx context.Context, tx pgx.Tx, institution string, selection reportImportSelection,
	file attachmentRow,
) (mutation, error) {
	var result mutation
	var agrees bool
	err := tx.QueryRow(ctx, `SELECT c.id::text,c.status,c.version,
		c.kind='report' AND c.discarded_at IS NULL
		AND (($2='' AND c.submission_profile=$6 AND c.filing_id=$3 AND `+
		access.FilingDistrictScope("c.filing_id", "$7", false)+`)
			OR ($2<>'' AND c.assessment_org=$2 AND COALESCE(c.report_implementation_id=$3,false)
				AND ($8='' OR COALESCE(c.directory_person_id::text=$8,false))))
		AND EXISTS (
		  SELECT 1 FROM case_attachments a WHERE a.case_id=c.id AND a.kind='report_file'
		    AND a.file_name=$4 AND a.upload_digest=$5)
		FROM business_cases c WHERE c.id=$1`, selection.requestID, institution, selection.targetID, file.FileName, file.digest,
		regulatorReportImportProfile, access.Districts(ctx), selection.assessmentPersonID).
		Scan(&result.ID, &result.Status, &result.Version, &agrees)
	if err == nil && !agrees {
		return mutation{}, ErrConflict
	}
	return result, err
}

// insertImportedReport 用途为在填写编号、人员和结论前登记已匹配的报告原件记录。
// 参数 ctx、tx 控制写入，institution 为空表示监管上传，selection、match、identity 描述选择及已锁定关联。
// 返回值 草稿写入或名录校验错误，监管草稿在填写登记信息时校验名录资格。
func insertImportedReport(ctx context.Context, tx pgx.Tx, institution string,
	selection reportImportSelection, match reportImportMatch, identity reportFileIdentity,
) error {
	profile := institutionSubmissionProfile
	var implementationID *string
	if institution == "" {
		institution, profile = match.AssessmentOrg, regulatorReportImportProfile
	} else {
		implementationID = &match.ImplementationID
	}
	var organization string
	if err := tx.QueryRow(ctx, `SELECT organization_name FROM business_cases WHERE id=$1`, match.FilingID).Scan(&organization); err != nil {
		return err
	}
	var snapshot *directoryref.Snapshot
	if profile == institutionSubmissionProfile {
		var err error
		snapshot, err = directoryref.Resolve(ctx, tx, organization, institution, selection.assessmentPersonID, false)
		if err != nil {
			return err
		}
	}
	unit, org, person := snapshot.References()
	_, err := tx.Exec(ctx, `INSERT INTO business_cases(id,kind,number,system_name,organization_name,
		assessment_org,filing_id,submission_profile,report_implementation_id,directory_unit_id,
		directory_institution_id,directory_person_id,directory_snapshot)
		VALUES($1,'report','',$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, selection.requestID, identity.system,
		organization, institution, match.FilingID, profile, implementationID, unit, org, person, snapshot)
	return constraintError(err)
}
