ALTER TABLE filing_prechecks
    ADD COLUMN initial_review jsonb CHECK (jsonb_typeof(initial_review) = 'object');
