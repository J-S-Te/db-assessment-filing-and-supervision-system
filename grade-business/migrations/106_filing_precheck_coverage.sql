ALTER TABLE filing_prechecks
    ADD COLUMN audit_coverage jsonb CHECK (jsonb_typeof(audit_coverage) = 'object');

ALTER TABLE filing_precheck_history
    ADD COLUMN audit_coverage jsonb CHECK (jsonb_typeof(audit_coverage) = 'object');
