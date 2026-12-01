ALTER TABLE filing_prechecks DROP CONSTRAINT filing_prechecks_progress_stage_check;
ALTER TABLE filing_prechecks ADD CONSTRAINT filing_prechecks_progress_stage_check CHECK (progress_stage IN
    ('', 'materials', 'deepseek', 'deepseek_compare', 'deepseek_vision', 'deepseek_summary', 'local_rules', 'fallback'));

ALTER TABLE filing_precheck_ai_usage DROP CONSTRAINT filing_precheck_ai_usage_stage_check;
ALTER TABLE filing_precheck_ai_usage ADD CONSTRAINT filing_precheck_ai_usage_stage_check CHECK (stage IN
    ('deepseek', 'deepseek_compare', 'deepseek_vision', 'deepseek_summary'));
