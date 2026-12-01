package implementations

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

const automaticPrecheckOperator = "系统材料预检"

const latestCooldownSettingsSQL = `SELECT days,version FROM implementation_cooldown_settings
	ORDER BY version DESC LIMIT 1`

type cooldownSettings struct {
	Days    int   `json:"days"`
	Version int64 `json:"version"`
}

// cooldownSettingsHTTP 读取或提交监管端的实施报备冷却配置。
// 参数 w、r 为响应和请求，写入需要冷却天数及已查看的配置版本。
// 返回值 无，返回最新配置或权限、输入、版本、存储错误。
func (s *Service) cooldownSettingsHTTP(w http.ResponseWriter, r *http.Request) {
	actor, ok := access.Current(r.Context())
	if !ok || actor.Role != access.SystemAdmin {
		writeError(w, errPermission)
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, errInvalid)
		return
	}
	var result cooldownSettings
	var err error
	if r.Method == http.MethodGet {
		err = s.pool.QueryRow(r.Context(), latestCooldownSettingsSQL).Scan(&result.Days, &result.Version)
	} else {
		var input struct {
			Days            int   `json:"days"`
			ExpectedVersion int64 `json:"expectedVersion"`
		}
		if httpx.Decode(w, r, &input) != nil || input.Days < 1 || input.Days > 365 || input.ExpectedVersion < 1 {
			writeError(w, errInvalid)
			return
		}
		err = s.updateCooldownSettings(r.Context(), actor.ID, input.Days, input.ExpectedVersion, &result)
	}
	respond(w, http.StatusOK, result, err)
}

// updateCooldownSettings 追加一版冷却配置，保留修改人与历史版本。
// 参数 ctx 控制写入，actor 为系统管理员标识，days 为天数，expected 为当前页面版本，result 接收新配置。
// 返回值 版本冲突或数据库错误，更新成功时为空。
func (s *Service) updateCooldownSettings(ctx context.Context, actor string, days int, expected int64,
	result *cooldownSettings,
) error {
	err := s.pool.QueryRow(ctx, `INSERT INTO implementation_cooldown_settings(version,days,changed_by)
		SELECT current.version+1,$1,$2 FROM (`+latestCooldownSettingsSQL+`) current
		WHERE current.version=$3 ON CONFLICT (version) DO NOTHING RETURNING days,version`,
		days, actor, expected).Scan(&result.Days, &result.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return errStale
	}
	return err
}

// applyInstitutionReviewCooldown 从第二次人工退回起保存这次决定使用的实际截止时间。
// 参数 ctx、tx 为持有报备锁的事务，reportID 为本次退回报备，now 为实际办理时刻。
// 返回值 冷却设置或报备更新失败时的错误。
func applyInstitutionReviewCooldown(ctx context.Context, tx pgx.Tx, reportID string, now time.Time) error {
	// 当前退回尚未写入流转记录，因此存在一条人工退回即可确认本次至少是第二次。
	_, err := tx.Exec(ctx, `UPDATE implementation_reports i SET review_cooldown_until=
		(($2::timestamptz AT TIME ZONE 'Asia/Shanghai') + make_interval(days=>settings.days))
		AT TIME ZONE 'Asia/Shanghai'
		FROM (`+latestCooldownSettingsSQL+`) settings
		WHERE i.id=$1 AND EXISTS (
			SELECT 1 FROM implementation_events e WHERE e.report_id=i.id
			AND e.action='return_for_correction' AND e.to_status='returned'
			AND e.from_status IN ('pending_initial','pending_final','pending_supervision')
			AND (e.operator_id IS NOT NULL OR e.operator <> $3))`,
		reportID, now, automaticPrecheckOperator)
	return err
}

// readSubmissionCooldown 核对新提交是否还受本机构审批冷却或其他入口的既有规则限制。
// 参数 ctx、reader 控制查询，filingID、institution 指定备案和机构范围，now 为当前时刻。
// 返回值 当前生效的截止时间或查询错误，允许提交时截止时间为空。
func readSubmissionCooldown(ctx context.Context, reader rowReader, filingID, institution string,
	now time.Time,
) (*time.Time, error) {
	if institution == "" {
		return readResubmitAvailableAt(ctx, reader, filingID, now)
	}
	var available time.Time
	err := reader.QueryRow(ctx, `SELECT review_cooldown_until FROM implementation_reports
		WHERE filing_id=$1 AND assessment_org=$2 AND review_cooldown_until > $3
		ORDER BY review_cooldown_until DESC LIMIT 1`, filingID, institution, now).Scan(&available)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &available, nil
}
