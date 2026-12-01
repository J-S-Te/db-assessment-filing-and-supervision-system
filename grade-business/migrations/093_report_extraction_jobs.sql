CREATE TABLE report_extraction_jobs (
    attachment_id UUID PRIMARY KEY REFERENCES case_attachments(id) ON DELETE CASCADE,
    report_id UUID NOT NULL REFERENCES business_cases(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    queued_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    attempt INTEGER NOT NULL DEFAULT 0 CHECK (attempt >= 0),
    claim_token UUID,
    lease_until TIMESTAMPTZ,
    failure JSONB CHECK (jsonb_typeof(failure) = 'object'),
    CHECK ((status = 'running') = (claim_token IS NOT NULL)),
    CHECK ((status = 'running') = (lease_until IS NOT NULL)),
    CHECK ((status = 'failed') = (failure IS NOT NULL))
);

CREATE INDEX report_extraction_jobs_pending_idx
    ON report_extraction_jobs (queued_at, attachment_id)
    WHERE status IN ('queued', 'running');
