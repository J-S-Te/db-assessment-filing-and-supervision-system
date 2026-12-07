ALTER TABLE filing_precheck_history
    ADD COLUMN initial_review jsonb CHECK (jsonb_typeof(initial_review) = 'object');
