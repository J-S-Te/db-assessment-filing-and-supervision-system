package cases

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/access"
	"grade-business/internal/classification"
	"grade-business/internal/directoryref"
)

type saveFields struct {
	number, systemName, organizationName, assessmentOrg string
	requestedID                                         string
	level, risk                                         string
	filingID                                            *string
	assessmentPersonID                                  *string
	classification                                      *classification.Assessment
}

type stateRow struct {
	number             string
	risk               string
	status             string
	version            int64
	filingID           string
	assessmentOrg      string
	submissionProfile  string
	operatorOrigin     bool
	numberProvisional  bool
	assessmentPersonID *string
	implementationID   *string
}

// parseFilingFields 用途 校验各办理入口的备案字段。
// 参数 input 为备案表单，requireNumber 和 requireAssessmentOrg 指定该入口的必填字段。
// 返回值 待保存字段或输入校验错误。
func parseFilingFields(input filingInput, requireNumber, requireAssessmentOrg bool) (saveFields, error) {
	fields := saveFields{
		number: strings.TrimSpace(input.Number), systemName: strings.TrimSpace(input.SystemName),
		organizationName: strings.TrimSpace(input.OrganizationName),
		assessmentOrg:    strings.TrimSpace(input.AssessmentOrg), level: input.Level,
	}
	numberRequired := requireNumber || fields.number != ""
	assessmentRequired := requireAssessmentOrg || fields.assessmentOrg != ""
	if (numberRequired && !validText(fields.number, 80)) || !validText(fields.systemName, 200) ||
		!validText(fields.organizationName, 200) ||
		(assessmentRequired && !validText(fields.assessmentOrg, 200)) ||
		len(fields.level) != 1 || !strings.Contains("12345", fields.level) {
		return saveFields{}, ErrInvalid
	}
	if input.Classification != nil {
		assessment, err := classification.Evaluate(*input.Classification)
		if err != nil {
			return saveFields{}, err
		}
		fields.classification = &assessment
	}
	return fields, nil
}

// reportFields 去除测评表单的首尾空白并检查关联参数。
// 参数 input 为报告录入或编辑表单，requireDetails 表示是否必填编号及结论。
// 返回值 待持久化字段或表单错误。
func reportFields(input reportInput, requireDetails bool) (saveFields, error) {
	fields := saveFields{
		number: strings.TrimSpace(input.Number), filingID: &input.FilingID,
		assessmentOrg: strings.TrimSpace(input.AssessmentOrg), risk: input.Risk,
		assessmentPersonID: input.AssessmentPersonID,
	}
	if ((requireDetails || fields.number != "") && !validText(fields.number, 80)) ||
		((requireDetails || fields.risk != "") && !validRisk(fields.risk)) ||
		!validText(fields.assessmentOrg, 200) || !validID(input.FilingID) {
		return saveFields{}, ErrInvalid
	}
	if fields.assessmentPersonID != nil && *fields.assessmentPersonID != "" && !validID(*fields.assessmentPersonID) {
		return saveFields{}, directoryref.ErrPersonInvalid
	}
	return fields, nil
}

// validRisk 核对报告使用的风险等级是否为业务约定值。
// 参数 risk 为报告录入或筛选传入的等级。
// 返回值 已定义的低、中或高风险返回真。
func validRisk(risk string) bool {
	return risk == "low" || risk == "medium" || risk == "high"
}

// create 保存新草稿，新测评在事务内确认所选备案仍可关联。
// 参数 ctx 为请求上下文，kind 为记录类型，fields 为录入字段，institution 为可选所选机构。
// 返回值 新草稿标识、状态和版本，或关联及写入错误。
func (s *Service) create(ctx context.Context, kind string, fields saveFields, institution string) (mutation, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return mutation{}, err
	}
	defer tx.Rollback(ctx)
	result, err := createCaseInTx(ctx, tx, kind, fields, institution)
	if err != nil {
		return mutation{}, err
	}
	return result, tx.Commit(ctx)
}

// createCaseInTx 用途为保存草稿及名录快照，支持原件直传使用确定的标识。
// 参数 ctx、tx 为请求及写入事务，kind、fields、institution 为业务类型、输入和机构范围。
// 返回值 本事务保存的草稿或业务错误。
func createCaseInTx(ctx context.Context, tx pgx.Tx, kind string, fields saveFields, institution string) (mutation, error) {
	profile, snapshot, err := prepareCaseCreation(ctx, tx, kind, institution, &fields)
	if err != nil {
		return mutation{}, err
	}
	unitID, institutionID, personID := snapshot.References()
	row := tx.QueryRow(ctx, `
		INSERT INTO business_cases
		  (kind,number,system_name,organization_name,assessment_org,level,filing_id,risk,
		   submission_profile,operator_origin,directory_unit_id,directory_institution_id,
		   directory_person_id,directory_snapshot,classification_assessment,filing_number_provisional,id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,
		  COALESCE(NULLIF($17,'')::uuid,gen_random_uuid()))
		RETURNING id::text,status,version`, kind, fields.number, fields.systemName, fields.organizationName,
		fields.assessmentOrg, fields.level, fields.filingID, fields.risk, profile, operatorFilingScope(ctx) != "",
		unitID, institutionID, personID, snapshot, fields.classification, kind == filing && institution != "",
		fields.requestedID)
	return scanMutation(row)
}

// lockReportFiling 锁定报告所选备案，保证机构发起时使用所属的有效备案。
// 参数 ctx 为请求上下文，tx 为报告事务，id 为备案标识，institution 为可选机构范围。
// 返回值 备案不存在、失效或数据库错误，可关联时返回 nil。
func lockReportFiling(ctx context.Context, tx pgx.Tx, id, institution string) error {
	var status string
	var cancelled *time.Time
	err := tx.QueryRow(ctx, `SELECT status,cancelled_at FROM business_cases
		WHERE id=$1 AND kind='filing' AND discarded_at IS NULL
		  AND ($2='' OR assessment_org=$2) FOR SHARE`,
		id, institution).Scan(&status, &cancelled)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err == nil && (cancelled != nil || (institution != "" && status != approved)) {
		return ErrFilingInactive
	}
	return err
}

// update 用途为保存尚可编辑的记录并检测版本变化。
// 参数 ctx 携带可选运营单位，kind、id、expected 和 fields 指定记录与编辑输入，institution 为机构范围。
// 返回值 新版本或不存在、版本冲突、写入错误。
func (s *Service) update(ctx context.Context, kind, id string, expected int64,
	fields saveFields, institution string,
) (mutation, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return mutation{}, err
	}
	defer tx.Rollback(ctx)
	current, err := lockRecord(ctx, tx, kind, id)
	if err != nil {
		return mutation{}, err
	}
	if err := current.checkInstitutionEdit(institution); err != nil {
		return mutation{}, err
	}
	fixedAssessment := institution != "" || (operatorFilingScope(ctx) != "" && current.status == returned)
	if fixedAssessment && fields.assessmentOrg != current.assessmentOrg {
		return mutation{}, ErrConflict
	}
	if current.version != expected || !caseEditable(ctx, kind, current.status, current.operatorOrigin) {
		return mutation{}, ErrConflict
	}
	if kind == filing {
		if operatorFilingScope(ctx) != "" && !current.operatorOrigin && fields.assessmentOrg == "" {
			return mutation{}, ErrInvalid
		}
		fields.number, err = filingNumberAfterEdit(ctx, current, fields.number, institution)
		if err != nil {
			return mutation{}, err
		}
	} else if institution != "" {
		// 机构编辑表单不再填写这两项，保留记录中历史已登记的值。
		if fields.number == "" {
			fields.number = current.number
		}
		if fields.risk == "" {
			fields.risk = current.risk
		}
	}
	snapshot, err := prepareCaseUpdate(ctx, tx, kind, institution, current, &fields)
	if err != nil {
		return mutation{}, err
	}
	unitID, institutionID, personID := snapshot.References()
	// 机构只修改系统信息时保留此前核验的单位归属与快照。
	const keepDirectory = `kind='filing' AND organization_name COLLATE "C"=$4 AND $12::jsonb IS NULL`
	row := tx.QueryRow(ctx, `
		UPDATE business_cases SET number=$2,
		    system_name=CASE WHEN submission_profile=$14 THEN system_name ELSE $3 END,
		    organization_name=CASE WHEN submission_profile=$14 THEN organization_name ELSE $4 END, assessment_org=$5,
		    level=$6,filing_id=$7,risk=$8,version=version+1,
		    directory_unit_id=CASE WHEN `+keepDirectory+` THEN directory_unit_id ELSE $9 END,
		    directory_institution_id=CASE WHEN `+keepDirectory+` THEN directory_institution_id ELSE $10 END,
		    directory_person_id=CASE WHEN `+keepDirectory+` THEN directory_person_id ELSE $11 END,
		    directory_snapshot=CASE WHEN `+keepDirectory+` THEN directory_snapshot ELSE $12 END,
		    classification_assessment=COALESCE($13,classification_assessment)
		WHERE id=$1
		RETURNING id::text,status,version`, id, fields.number, fields.systemName, fields.organizationName,
		fields.assessmentOrg, fields.level, fields.filingID, fields.risk, unitID, institutionID,
		personID, snapshot, fields.classification, regulatorReportImportProfile)
	result, err := scanMutation(row)
	if err != nil {
		return mutation{}, err
	}
	if current.status == returned && fields.assessmentOrg != current.assessmentOrg {
		if err := redeliverCorrection(ctx, tx, kind, id); err != nil {
			return mutation{}, err
		}
	}
	return result, tx.Commit(ctx)
}

// filingNumberAfterEdit 用途 核对备案编号能否编辑，保留待分配状态及已占用的历史编号。
// 参数 ctx 为当前会话，current 为锁定记录，number 为表单编号，institution 为机构范围。
// 返回值 应保存的编号或输入错误。
func filingNumberAfterEdit(ctx context.Context, current stateRow, number, institution string) (string, error) {
	switch {
	case operatorFilingScope(ctx) != "" || (current.operatorOrigin && current.number == ""):
		return current.number, nil
	case current.numberProvisional:
		return number, nil
	case number == "" && current.number == "":
		return "", nil
	case institution != "" && (number == "" || number == current.number):
		return current.number, nil
	case institution != "" || number == "":
		return "", ErrInvalid
	default:
		return number, nil
	}
}

// validateReportAssociation 用途为核对报告备案及实施关联，并锁定需要验证的备案。
// 参数 ctx 与 tx 控制写入，current、fields 为已有记录状态与表单，institution 为可选机构范围。
// 返回值 关联备案无效或范围不符时返回业务错误。
func validateReportAssociation(ctx context.Context, tx pgx.Tx, current stateRow, fields saveFields, institution string) error {
	newAssociation := !strings.EqualFold(*fields.filingID, current.filingID)
	if current.submissionProfile == regulatorReportImportProfile {
		if newAssociation {
			return errReportImportFilingLocked
		}
		return lockApprovedReportFiling(ctx, tx, current.filingID)
	}
	if current.implementationID != nil && (newAssociation || fields.assessmentOrg != current.assessmentOrg) {
		return errReportPlanChanged
	}
	institutionReport := current.submissionProfile == institutionSubmissionProfile
	if !newAssociation && !current.requiresInitialFilingScope(institution) {
		return nil
	}
	if institutionReport {
		institution = fields.assessmentOrg
	}
	return lockReportFiling(ctx, tx, *fields.filingID, institution)
}

// requiresInitialFilingScope 判断首次机构报送是否需要核对当前备案归属。
// 参数 institution 为当前显式办理机构，空值表示监管端。
// 返回值 草稿属于机构路径或使用机构报送配置时为真。
func (row stateRow) requiresInitialFilingScope(institution string) bool {
	return row.status == draft && (institution != "" || row.submissionProfile == institutionSubmissionProfile)
}

// scanMutation 将数据库写入结果转成最小业务响应。
// 参数 row 为带有标识、状态和版本的返回行。
// 返回值 变更结果或可识别的数据库写入错误。
func scanMutation(row pgx.Row) (mutation, error) {
	var result mutation
	err := row.Scan(&result.ID, &result.Status, &result.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return mutation{}, ErrNotFound
	}
	return result, constraintError(err)
}

// lockRecord 为状态或附件变更锁定目标记录。
// 参数 ctx 携带可选运营单位，tx 为当前数据库事务，kind 与 id 指定记录。
// 返回值 当前版本、状态、关联备案、机构和材料配置，或记录不存在、数据库错误。
func lockRecord(ctx context.Context, tx pgx.Tx, kind, id string) (stateRow, error) {
	return lockInstitutionRecord(ctx, tx, kind, id, "")
}

// lockInstitutionRecord 用途为按机构和运营单位范围锁定记录及编号状态。
// 参数 ctx、tx 为请求及事务，kind、id、institution 为业务标识及可选机构。
// 返回值 当前版本、状态及归属，或记录不可见和数据库错误。
func lockInstitutionRecord(ctx context.Context, tx pgx.Tx, kind, id, institution string) (stateRow, error) {
	if !validID(id) {
		return stateRow{}, ErrNotFound
	}
	district := access.FilingDistrictScope("f.id", "$5", true)
	if kind == filing {
		district = filingUnitDistrictScope("c.directory_unit_id", "$5", true)
	}
	var row stateRow
	err := tx.QueryRow(ctx, `SELECT c.number,c.risk,c.status,c.version,COALESCE(c.filing_id::text,''),
		    c.assessment_org,c.submission_profile,c.operator_origin,c.directory_person_id::text,
		    c.filing_number_provisional,c.report_implementation_id::text`+
		recordJoin+`
		WHERE c.kind=$1 AND c.id=$2 AND c.discarded_at IS NULL
		  AND ($3='' OR (c.kind='filing' AND c.organization_name=$3 AND`+operatorFilingBinding("$6")+`))
		  AND ($4='' OR c.assessment_org=$4) AND `+district+
		` FOR UPDATE OF c`, kind, id, operatorFilingScope(ctx), institution, access.Districts(ctx), operatorUnitID(ctx)).
		Scan(&row.number, &row.risk, &row.status, &row.version, &row.filingID, &row.assessmentOrg, &row.submissionProfile,
			&row.operatorOrigin, &row.assessmentPersonID, &row.numberProvisional, &row.implementationID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return row, err
}

// filingUnitDistrictScope 直接从备案的可信单位外键核对辖区，避免备案行锁升级。
// 参数 unit、parameter 为固定 SQL 表达式和辖区参数，lock 指示调用方已锁或将锁备案且需锁定单位。
// 返回值 按现行单位辖区收窄记录的 SQL 条件。
func filingUnitDistrictScope(unit, parameter string, lock bool) string {
	locking := ""
	if lock {
		locking = " FOR SHARE OF scope_unit"
	}
	return `(` + parameter + `::text[] IS NULL OR EXISTS (
		SELECT 1 FROM directory_parties scope_unit
		WHERE scope_unit.id=` + unit + ` AND scope_unit.kind='unit'
		AND btrim(scope_unit.district)=ANY(` + parameter + `::text[])` + locking + `))`
}

// changeStatus 在同一事务中推进状态并写入对应审核留痕。
// 参数 ctx 携带可选运营单位，kind 与 id 指定记录，input 携带动作、意见和预期版本。
// 返回值 新状态与版本，或材料不足、状态冲突及写入错误。
func (s *Service) changeStatus(ctx context.Context, kind, id string, input reviewInput) (mutation, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return mutation{}, err
	}
	defer tx.Rollback(ctx)
	result, err := s.changeStatusInTx(ctx, tx, kind, id, input)
	if err != nil {
		return mutation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return mutation{}, err
	}
	if kind == filing && input.Decision == submit {
		s.notifyFilingWarmRequest()
	}
	return result, nil
}

// changeStatusInTx 用途 在同一事务中执行审核校验、状态流转和备案发号。
// 参数 ctx、tx 为请求和写入事务，kind、id、input 为记录类型、标识及操作。
// 返回值 本事务内已推进的状态及版本，或业务与数据库错误。
func (s *Service) changeStatusInTx(ctx context.Context, tx pgx.Tx, kind, id string, input reviewInput) (mutation, error) {
	current, err := lockInstitutionRecord(ctx, tx, kind, id, input.institution)
	if err != nil {
		return mutation{}, err
	}
	if input.institutionReviewer != "" && current.assessmentOrg != input.institutionReviewer {
		return mutation{}, ErrNotFound
	}
	if err := current.checkInstitutionEdit(input.institution); err != nil {
		return mutation{}, err
	}
	if current.version != input.ExpectedVersion {
		return mutation{}, ErrConflict
	}
	if err := input.checkReviewRole(ctx, current.status, current.operatorOrigin); err != nil {
		return mutation{}, err
	}
	if kind == filing {
		if err := guardWithdrawalReview(ctx, tx, withdrawalFilings, id); err != nil {
			return mutation{}, err
		}
	} else if err := requireSeparateReviewer(ctx, tx, id, current.status, false); err != nil {
		return mutation{}, err
	}
	ready, err := submissionReady(ctx, tx, kind, id, input, current)
	if err != nil {
		return mutation{}, err
	}
	if input.Decision == approve && !ready {
		return mutation{}, ErrMaterials
	}
	comment := strings.TrimSpace(input.Comment)
	transitionStatus := current.status
	if input.Decision == submit && operatorCanResubmitFiling(ctx, kind, current.status, current.operatorOrigin) {
		// 重报沿用首次提交的流转校验，落库时记录实际的撤回前态。
		transitionStatus = draft
	}
	next, err := transition(transitionStatus, input.Decision, comment, ready)
	if err != nil {
		return mutation{}, err
	}
	if kind == report && input.Decision == submit {
		if err := refreshReportDirectory(ctx, tx, id, current); err != nil {
			return mutation{}, err
		}
	}
	current.number, err = filingNumberAfterReview(ctx, tx, id, kind, current, next, input)
	if err != nil {
		return mutation{}, err
	}
	if input.FilingIndustry != "" {
		confirmed := "已人工核实行业类型为「" + input.FilingIndustry + "」。"
		comment = strings.TrimSpace(confirmed + " " + comment)
	}
	operator := input.reviewActor(ctx, s.operator, operatorFilingScope(ctx))
	return s.persistDecision(ctx, tx, kind, id, current, next, input.Decision, comment, operator)
}

// filingNumberAfterReview 用途 在终审时为无号备案自动发号或确认原有预填编号。
// 参数 ctx、tx、id 为办理事务及备案，kind、current、next 为类型、当前记录和目标状态，input 为审核输入。
// 返回值 应保存的编号或输入错误。
func filingNumberAfterReview(ctx context.Context, tx pgx.Tx, id, kind string, current stateRow, next string, input reviewInput) (string, error) {
	assigned := input.FilingNumber
	finalFilingApproval := kind == filing && next == approved
	if input.FilingIndustry != "" && (!finalFilingApproval || current.number != "") {
		return "", ErrInvalid
	}
	needsNumber := current.numberProvisional || current.number == ""
	if !finalFilingApproval || !needsNumber {
		if assigned != "" {
			return "", ErrInvalid
		}
		return current.number, nil
	}

	if current.number == "" {
		if assigned != "" {
			return "", errFilingNumberAutomatic
		}
		return generateFilingNumber(ctx, tx, id, input.FilingIndustry)
	}
	if assigned == "" {
		return current.number, nil
	}
	number := strings.TrimSpace(assigned)
	if !validText(number, 80) {
		return "", ErrInvalid
	}
	return number, nil
}

// submissionReady 用途为按锁定记录核对提交资料及报送资格。
// 参数 ctx 与 tx 控制审核事务，kind、id 指定记录，input 为业务操作与范围，current 为锁定的状态。
// 返回值 必传材料是否齐备，或关联业务及数据库错误。
func submissionReady(ctx context.Context, tx pgx.Tx, kind, id string, input reviewInput, current stateRow) (bool, error) {
	submitting := input.Decision == submit && caseEditable(ctx, kind, current.status, current.operatorOrigin)
	approvingFiling := input.Decision == approve && current.operatorOrigin &&
		(current.status == pendingInitial || current.status == pendingFinal)
	if !submitting && !approvingFiling {
		return true, nil
	}
	if kind == report {
		if current.submissionProfile == regulatorReportImportProfile {
			if current.number == "" || current.assessmentOrg == "" || !validRisk(current.risk) {
				return false, errReportImportMetadataRequired
			}
			if err := lockApprovedReportFiling(ctx, tx, current.filingID); err != nil {
				return false, err
			}
		}
		initial := current.requiresInitialFilingScope(input.institution)
		if initial || current.submissionProfile == institutionSubmissionProfile {
			institution := ""
			if initial {
				institution = current.assessmentOrg
			}
			if err := lockReportFiling(ctx, tx, current.filingID, institution); err != nil {
				return false, err
			}
		}
	}
	if kind == filing {
		scope := ""
		if submitting {
			scope = operatorFilingScope(ctx)
		}
		return checkInitialMaterials(ctx, tx, id, scope, submitting)
	}
	var ready, hasIssue bool
	required := requiredCaseMaterials(kind, current.submissionProfile, current.implementationID != nil)
	err := tx.QueryRow(ctx, `SELECT count(DISTINCT kind) FILTER (WHERE kind=ANY($2::text[]))=cardinality($2::text[]),
		EXISTS(SELECT 1 FROM material_issues WHERE case_id=$1 AND closed_at IS NULL)
		FROM case_attachments WHERE case_id=$1 AND superseded_at IS NULL`, id, required).Scan(&ready, &hasIssue)
	if err == nil && hasIssue {
		return false, ErrOpenMaterialIssues
	}
	return ready, err
}

// persistDecision 用途为在同一事务内保存状态、正式编号、审核留痕和相应意见。
// 参数 ctx、tx、kind、id、current 为事务及锁定记录，next、action、comment、operator 描述操作。
// 返回值 新状态与版本，或数据库执行错误。
func (s *Service) persistDecision(ctx context.Context, tx pgx.Tx,
	kind, id string, current stateRow, next, action, comment, operator string,
) (mutation, error) {
	result, err := scanMutation(tx.QueryRow(ctx, `
		UPDATE business_cases SET status=$2,version=version+1,number=$4,
		    filing_number_provisional=filing_number_provisional AND $2<>'approved',
		    submitted_at=CASE WHEN $3='submit' THEN clock_timestamp() ELSE submitted_at END
		WHERE id=$1 RETURNING id::text,status,version`, id, next, action, current.number))
	if err != nil {
		return mutation{}, err
	}
	actor, _ := access.Current(ctx)
	_, err = tx.Exec(ctx, `
		WITH event AS (
		    INSERT INTO case_review_events(case_id,action,from_status,to_status,operator,comment,version,
		                                   directory_snapshot,operator_id,operator_role)
		    SELECT id,$2,$3,$4,$5,$6,$7,directory_snapshot,NULLIF($8,'')::uuid,NULLIF($9,'') FROM business_cases WHERE id=$1
		    RETURNING id,case_id,to_status
		)
		INSERT INTO report_feedback(event_id,institution,report_number,system_name)
		SELECT e.id,c.assessment_org,c.number,f.system_name FROM event e
		JOIN business_cases c ON c.id=e.case_id
		JOIN business_cases f ON f.id=c.filing_id
		WHERE c.kind='report' AND e.to_status IN ('returned','approved')`,
		id, action, current.status, next, operator, comment, result.Version, actor.ID, actor.Role)
	if err == nil && kind == filing && (current.operatorOrigin || next == returned || next == approved) {
		err = publishFilingReview(ctx, tx, id, result.Version)
	}
	return result, err
}
