package cases

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingaudit"
)

const materialComparisonPath = "/api/v1/filings/{id}/prechecks/{jobId}/material-comparison"

type materialComparison struct {
	PreviousRevision int64               `json:"previousRevision,omitempty"`
	Fixed            []filingaudit.Issue `json:"fixed"`
	Open             []filingaudit.Issue `json:"open"`
	Introduced       []filingaudit.Issue `json:"introduced"`
	Unavailable      string              `json:"unavailable,omitempty"`
}

// compareFilingMaterialsHTTP 用途 读取已鉴权案件的相邻已审核材料版本差异。
// 参数 w、r 为响应以及含备案和审核批次标识的请求。
// 返回值 无，输出对比或未找到前版的说明。
func (s *Service) compareFilingMaterialsHTTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := issueReviewer(w, r); !ok {
		return
	}
	id, job := r.PathValue("id"), r.PathValue("jobId")
	if !validID(job) {
		respondError(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	if _, err := materialReviewRevision(ctx, s.db, id, false); err != nil {
		respondError(w, err)
		return
	}
	result, err := s.filingMaterialComparison(ctx, id, job)
	respond(w, http.StatusOK, result, err)
}

// filingMaterialComparison 用途 在同一数据库快照读取当前已发布批次及上一份完成审核的材料版本。
// 参数 ctx、filing、job 为已鉴权上下文、备案及当前批次标识。
// 返回值 可比问题集合、可解释的缺失状态或数据库错误。
func (s *Service) filingMaterialComparison(ctx context.Context, filing, job string) (materialComparison, error) {
	var previous *int64
	var old, current []filingaudit.Issue
	var coverage *filingaudit.Coverage
	err := s.db.QueryRow(ctx, `WITH batches AS (
		SELECT id,revision,audit_issues,audit_coverage,finished_at,status,cancelled_at FROM filing_prechecks WHERE filing_id=$1
		UNION ALL
		SELECT id,revision,audit_issues,audit_coverage,finished_at,status,cancelled_at FROM filing_precheck_history WHERE filing_id=$1
	) SELECT old.revision, old.audit_issues, current.audit_issues, current.audit_coverage
	FROM batches current LEFT JOIN LATERAL (
		SELECT revision,audit_issues FROM batches WHERE revision<current.revision AND status='succeeded'
		AND cancelled_at IS NULL AND audit_issues IS NOT NULL ORDER BY revision DESC,finished_at DESC,id DESC LIMIT 1
	) old ON true WHERE current.id=$2 AND current.status='succeeded' AND current.cancelled_at IS NULL`, filing, job).
		Scan(&previous, &old, &current, &coverage)
	if errors.Is(err, pgx.ErrNoRows) {
		return materialComparison{}, ErrNotFound
	}
	if err != nil {
		return materialComparison{}, err
	}
	result := compareMaterialVersions(old, current, coverage)
	if previous == nil || current == nil {
		result = compareMaterialVersions(nil, nil, nil)
		result.Unavailable = "没有可对照的上一份已审核材料版本。"
		return result, nil
	}
	result.PreviousRevision = *previous
	return result, nil
}

// compareMaterialVersions 用途 比较两个已审核材料版本，对旧问题的消失要求新版本核验佐证。
// 参数 old、current、coverage 为旧版问题、新版问题和新版核验回执。
// 返回值 已修复、未解决及新增的问题，保持原来的发布顺序。
func compareMaterialVersions(old, current []filingaudit.Issue, coverage *filingaudit.Coverage) materialComparison {
	result := materialComparison{Fixed: []filingaudit.Issue{}, Open: []filingaudit.Issue{}, Introduced: []filingaudit.Issue{}}
	byKey := make(map[string][]int)
	for i, issue := range old {
		key := materialComparisonKey(issue)
		byKey[key] = append(byKey[key], i)
	}
	matched := make(map[int]bool)
	for _, issue := range current {
		if issue.Status != "confirmed" && issue.Status != "pending" {
			continue
		}
		matches := byKey[materialComparisonKey(issue)]
		if len(matches) == 1 && !matched[matches[0]] {
			matched[matches[0]] = true
			result.Open = append(result.Open, issue)
		} else {
			result.Introduced = append(result.Introduced, issue)
		}
	}
	for i, issue := range old {
		if matched[i] || issue.Status != "confirmed" && issue.Status != "pending" {
			continue
		}
		if materialComparisonSettled(issue, coverage) {
			result.Fixed = append(result.Fixed, issue)
		} else {
			result.Open = append(result.Open, issue)
		}
	}
	return result
}

// materialComparisonKey 用途 用跨版本仍可辨识的物理范围对齐同一审核职责。
// 参数 issue 为已发布的问题和原件依据。
// 返回值 忽略上传 ID 的比较身份，保留文件、对象及原件位置。
func materialComparisonKey(issue filingaudit.Issue) string {
	if issue.CheckKey != "" || issue.Field != "" {
		issue.Kind = "" // 待核在新版确认为缺陷仍是同一待整改检查点。
	}
	issue.Evidence = slices.Clone(issue.Evidence)
	for i := range issue.Evidence {
		ref := &issue.Evidence[i]
		ref.AttachmentID = ref.FileName
		ref.VisualRegionID = ""
		if ref.WordAnchor.Table != 0 && ref.WordAnchor.Row != 0 {
			ref.Location, ref.WordAnchor.Paragraph = "", 0
		}
	}
	return filingaudit.IssueStableKey(issue)
}

// materialComparisonSettled 用途 核实旧事项所在检查点已在当前版本得到唯一有效裁决。
// 参数 issue、coverage 为旧问题及新版本回执。
// 返回值 同一职责不存在其他未核或同名对象歧义时为真。
func materialComparisonSettled(issue filingaudit.Issue, coverage *filingaudit.Coverage) bool {
	if coverage == nil {
		return false
	}
	key := issue.CheckKey
	if key == "" {
		key = issue.Field
	}
	if key == "" {
		return false
	}
	count := 0
	for _, item := range coverage.Subchecks {
		if item.RuleID == issue.RuleID && item.Key == key {
			if item.Status != "checked" && item.Status != "not_applicable" {
				return false
			}
			count++
		}
	}
	return count == 1 && !slices.ContainsFunc(coverage.Gaps, func(gap filingaudit.CoverageGap) bool {
		return gap.SubcheckRuleID == issue.RuleID && (gap.SubcheckKey == "" || gap.SubcheckKey == key)
	})
}
