-- 批次的终态和自动续审分别记账，保留历史批次中未知的时间。
ALTER TABLE filing_prechecks
    ADD COLUMN finished_at timestamptz,
    ADD COLUMN resume_wait_started_at timestamptz,
    ADD COLUMN resume_wait_duration_ms bigint CHECK (resume_wait_duration_ms >= 0);

ALTER TABLE filing_prechecks ALTER COLUMN resume_wait_duration_ms SET DEFAULT 0;

ALTER TABLE filing_precheck_history
    ADD COLUMN finished_at timestamptz,
    ADD COLUMN resume_wait_duration_ms bigint CHECK (resume_wait_duration_ms >= 0);
