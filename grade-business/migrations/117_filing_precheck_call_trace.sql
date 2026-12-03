ALTER TABLE filing_precheck_ai_usage
    ADD COLUMN call_trace jsonb NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(call_trace) = 'object');
