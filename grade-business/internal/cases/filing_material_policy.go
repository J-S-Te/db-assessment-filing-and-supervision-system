package cases

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/httpx"
)

type policyMaterialMissing struct{ label string }

// Error 返回办理人员可据以补传的规则名称。
// 参数 无。
// 返回值 对应缺件的简短业务提示。
func (err policyMaterialMissing) Error() string { return "请补传材料「" + err.label + "」。" }

// registerFilingMaterialPolicy 提供监管端维护当前备案材料规则的查询及保存接口。
// 参数 mux 为应用路由。
// 返回值 无。
func (s *Service) registerFilingMaterialPolicy(mux *http.ServeMux) {
	const path = "/api/v1/filing-material-policy"
	mux.HandleFunc("GET "+path, s.getFilingMaterialPolicy)
	mux.HandleFunc("PUT "+path, s.putFilingMaterialPolicy)
}

// getFilingMaterialPolicy 返回当前监管备案材料配置。
// 参数 w、r 为 HTTP 响应与请求。
// 返回值 无。
func (s *Service) getFilingMaterialPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := filingpolicy.Load(r.Context(), s.db, false)
	respond(w, http.StatusOK, policy, err)
}

// putFilingMaterialPolicy 按已读版本保存规则，避免覆盖他人的配置。
// 参数 w、r 为响应及携带规则、版本的请求。
// 返回值 无。
func (s *Service) putFilingMaterialPolicy(w http.ResponseWriter, r *http.Request) {
	var form struct {
		versionInput
		Rules *[]filingpolicy.Rule `json:"rules"`
	}
	if httpx.Decode(w, r, &form) != nil || form.Rules == nil {
		respondError(w, ErrInvalid)
		return
	}
	result, err := filingpolicy.Replace(r.Context(), s.db, form.ExpectedVersion, *form.Rules)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrConflict
	}
	respond(w, http.StatusOK, result, err)
}

// checkConfiguredMaterials 用途为在提交事务中校验变更、注销的附加材料规则。
// 参数 ctx、tx 为办理上下文和事务，stage、id 指定备案申请事项。
// 返回值 无缺件时为空，否则返回具体缺失规则或查询错误。
func checkConfiguredMaterials(ctx context.Context, tx pgx.Tx, stage, id string) error {
	policy, err := filingpolicy.Load(ctx, tx, true)
	if err != nil {
		return err
	}
	rules := policy.For(stage)
	if len(rules) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT id::text,kind,file_name FROM filing_application_attachments
		WHERE application_id=$1 ORDER BY uploaded_at,id`, id)
	if err != nil {
		return err
	}
	materials, err := pgx.CollectRows(rows, pgx.RowToStructByPos[filingpolicy.Material])
	if err != nil {
		return err
	}
	return checkMaterialRules(rules, materials)
}

// checkInitialMaterials 用途为按首报方式核对所需原件或基础及配置材料。
// 参数 ctx、tx 为办理事务，id、scope 为备案及当前申报范围，submitting 表示正在送审。
// 返回值 基础材料齐备情况，或待补正异常、附加材料缺失和数据库错误。
func checkInitialMaterials(ctx context.Context, tx pgx.Tx, id, scope string, submitting bool) (bool, error) {
	var materials []filingpolicy.Material
	var hasIssue bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM material_issues WHERE case_id=$1 AND closed_at IS NULL),
		COALESCE(jsonb_agg(jsonb_build_object('id',a.id,'kind',a.kind,'fileName',a.file_name)
			ORDER BY a.uploaded_at,a.id),'[]'::jsonb)
		FROM case_attachments a JOIN business_cases c ON c.id=a.case_id
		WHERE a.case_id=$1 AND a.superseded_at IS NULL
		  AND (a.kind<>$3 OR (c.operator_origin AND a.merge_history_scope IS NULL))
		  AND ($2='' OR COALESCE(a.merge_history_scope,c.organization_name)=$2)`,
		id, scope, filingpolicy.DirectDocumentKind).Scan(&hasIssue, &materials)
	if err != nil {
		return false, err
	}
	if hasIssue {
		return false, ErrOpenMaterialIssues
	}
	if _, present := filingpolicy.Match(filingpolicy.Rule{Kind: filingpolicy.DirectDocumentKind}, materials); present {
		return true, nil
	}
	if err := checkMaterialRules(filingpolicy.InitialRules(), materials); err != nil {
		return false, nil
	}
	if !submitting {
		return true, nil
	}
	policy, err := filingpolicy.Load(ctx, tx, true)
	if err != nil {
		return false, err
	}
	return true, checkMaterialRules(policy.For(filingpolicy.Initial), materials)
}

// checkMaterialRules 用途为按启用的规则匹配本次办理可用的材料。
// 参数 rules 为当前阶段的规则，materials 为本次办理可见的有效附件。
// 返回值 首个缺件错误，全部齐备时为空。
func checkMaterialRules(rules []filingpolicy.Rule, materials []filingpolicy.Material) error {
	for _, rule := range rules {
		if _, matched := filingpolicy.Match(rule, materials); !matched {
			return policyMaterialMissing{label: rule.Label}
		}
	}
	return nil
}
