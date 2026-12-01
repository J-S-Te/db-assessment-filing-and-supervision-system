ALTER TABLE filing_prechecks
    ADD COLUMN industry_type text NOT NULL DEFAULT '';

ALTER TABLE filing_precheck_history
    ADD COLUMN industry_type text NOT NULL DEFAULT '';
