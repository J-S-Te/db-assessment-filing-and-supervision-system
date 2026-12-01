ALTER TABLE filing_prechecks
    ADD COLUMN stage_durations_ms jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE filing_precheck_history
    ADD COLUMN stage_durations_ms jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE filing_precheck_ai_usage
    ADD COLUMN duration_ms bigint CHECK (duration_ms >= 0),
    ADD COLUMN http_status integer CHECK (http_status BETWEEN 100 AND 599),
    ADD COLUMN finish_reason text NOT NULL DEFAULT '',
    ADD COLUMN validation_status text NOT NULL DEFAULT '',
    ADD COLUMN reasoning_effort text NOT NULL DEFAULT '';
