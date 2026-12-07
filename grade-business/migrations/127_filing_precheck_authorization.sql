ALTER TABLE filing_prechecks
    ADD COLUMN IF NOT EXISTS authorized_by text,
    ADD COLUMN IF NOT EXISTS authorized_at timestamptz;

ALTER TABLE filing_precheck_history
    ADD COLUMN IF NOT EXISTS authorized_by text,
    ADD COLUMN IF NOT EXISTS authorized_at timestamptz;
