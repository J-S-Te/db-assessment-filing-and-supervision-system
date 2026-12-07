ALTER TABLE filing_precheck_ai_usage
    ADD COLUMN call_content jsonb CHECK (jsonb_typeof(call_content) = 'object');
