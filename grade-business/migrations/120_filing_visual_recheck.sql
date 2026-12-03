ALTER TABLE filing_prechecks ADD COLUMN IF NOT EXISTS visual_recheck jsonb;
ALTER TABLE filing_precheck_history ADD COLUMN IF NOT EXISTS visual_recheck jsonb;
