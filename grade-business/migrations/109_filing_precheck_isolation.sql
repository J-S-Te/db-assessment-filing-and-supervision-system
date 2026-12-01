-- 继续保存兼容的失败终态，单独记录用户结束时间用于新区分及批次归档。
ALTER TABLE filing_prechecks ADD COLUMN cancelled_at timestamptz;
ALTER TABLE filing_precheck_history ADD COLUMN cancelled_at timestamptz;

CREATE INDEX filing_precheck_active_filing ON filing_prechecks (filing_id, lease_until)
    WHERE status IN ('queued', 'running');
