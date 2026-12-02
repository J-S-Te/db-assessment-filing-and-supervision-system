-- 报告审核任务独立保存，材料替换不会改写历史输入和结果。
CREATE TABLE report_ai_review_runs (
    id uuid PRIMARY KEY,
    report_id uuid NOT NULL REFERENCES business_cases(id),
    requested_by uuid NOT NULL REFERENCES access_accounts(id),
    idempotency_key uuid NOT NULL,
    request_sha256 text NOT NULL CHECK (request_sha256 ~ '^[a-f0-9]{64}$'),
    attachment_id uuid NOT NULL,
    file_name text NOT NULL,
    source_sha256 text NOT NULL CHECK (source_sha256 ~ '^[a-f0-9]{64}$'),
    source_bytes bigint NOT NULL CHECK (source_bytes > 0),
    material_revision bigint NOT NULL,
    pages text NOT NULL,
    mode text NOT NULL CHECK (mode IN ('DETERMINISTIC', 'AI')),
    profile text NOT NULL,
    parent_id uuid REFERENCES report_ai_review_runs(id),
    status text NOT NULL DEFAULT 'QUEUED' CHECK (status IN
        ('QUEUED','PARSING','REVIEWING','VALIDATING','COMPLETED','COMPLETED_WITH_GAPS','FAILED','CANCELLED','INTERRUPTED')),
    cancel_requested boolean NOT NULL DEFAULT false,
    claim_token uuid,
    lease_until timestamptz,
    publication_sha256 text,
    result_sha256 text,
    result jsonb,
    failure_code text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    CHECK (result IS NULL OR jsonb_typeof(result)='object'),
    UNIQUE (report_id, requested_by, idempotency_key)
);
CREATE UNIQUE INDEX report_ai_review_one_active ON report_ai_review_runs(report_id)
    WHERE status IN ('QUEUED','PARSING','REVIEWING','VALIDATING');
CREATE INDEX report_ai_review_recent ON report_ai_review_runs(report_id,created_at DESC,id DESC);
CREATE INDEX report_ai_review_profile ON report_ai_review_runs(profile) WHERE result @> '{"model_requests":[{"profile_blocked":true}]}'::jsonb;
CREATE TABLE report_ai_review_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES report_ai_review_runs(id),
    stage text NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now()
);
