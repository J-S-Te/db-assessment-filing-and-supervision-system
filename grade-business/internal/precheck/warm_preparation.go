package precheck

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const claimWarmSnapshotSQL = `WITH candidate AS (
    SELECT id AS filing_id,material_revision AS revision,$5::jsonb AS materials FROM business_cases
    WHERE id=$3 AND material_revision=$4 AND discarded_at IS NULL
) ` + savePreparationClaimSQL + ` FROM candidate ` + acceptPreparationClaimSQL

// claimWarmPreparation 用途 优先消化已点击审核后的冷材料，其余空闲工人领取上传或提交留下的预热请求。
// 参数 ctx 为后台上下文，材料快照通过与预审一致的权威读取入口获取。
// 返回值 精确版本的独占租约，或无可处理请求及查询错误。
func (s *Service) claimWarmPreparation(ctx context.Context) (preparationClaim, error) {
	var claim preparationClaim
	var sourceErr error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var filing string
		var revision int64
		err := tx.QueryRow(ctx, `SELECT w.filing_id::text,w.revision
			FROM filing_audit_warm_requests w JOIN business_cases c ON c.id=w.filing_id
			LEFT JOIN filing_audit_preparations p ON p.filing_id=w.filing_id
			WHERE c.material_revision=w.revision AND c.discarded_at IS NULL AND w.available_at<=statement_timestamp()
			AND (p.lease_until IS NULL OR p.lease_until<=statement_timestamp())
			ORDER BY w.available_at,w.filing_id FOR UPDATE OF w SKIP LOCKED LIMIT 1`).Scan(&filing, &revision)
		if err != nil {
			return err
		}
		snapshot, err := s.source(ctx, filing)
		if err != nil && !errors.Is(err, ErrNotFound) {
			sourceErr = err
			_, err := tx.Exec(ctx, `UPDATE filing_audit_warm_requests SET available_at=clock_timestamp()+interval '30 seconds'
				WHERE filing_id=$1 AND revision=$2`, filing, revision)
			return err
		}
		if err == nil && snapshot.Revision == revision && len(snapshot.Materials) != 0 {
			err = tx.QueryRow(ctx, claimWarmSnapshotSQL, s.profile(), preparedContentProtocol, filing, revision, snapshot.Materials).
				Scan(&claim.filing, &claim.revision, &claim.token, &claim.materials)
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		return discardSettledWarmRequest(ctx, tx, filing, revision)
	})
	if err != nil {
		return claim, err
	}
	if sourceErr != nil {
		return claim, sourceErr
	}
	if claim.token == "" {
		return claim, pgx.ErrNoRows
	}
	return claim, nil
}

// discardSettledWarmRequest 用途 清理已领取、完成或换版的冗余预热请求。
// 参数 ctx、tx、filing、revision 为持有请求行锁的事务、备案和请求版本。
// 返回值 请求清理失败时的数据库错误。
func discardSettledWarmRequest(ctx context.Context, tx pgx.Tx, filing string, revision int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM filing_audit_warm_requests WHERE filing_id=$1 AND revision=$2`, filing, revision)
	return err
}
