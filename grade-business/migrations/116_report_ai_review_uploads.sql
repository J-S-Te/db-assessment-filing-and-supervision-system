-- 审核原件独立登记，仅归属于上传账号。
CREATE TABLE report_ai_review_uploads (
    id uuid PRIMARY KEY,
    owner_id uuid NOT NULL REFERENCES access_accounts(id),
    request_id uuid NOT NULL,
    file_name text NOT NULL,
    source_sha256 text NOT NULL CHECK (source_sha256 ~ '^[a-f0-9]{64}$'),
    source_bytes bigint NOT NULL CHECK (source_bytes BETWEEN 1 AND 209715200),
    uploaded_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_id, request_id)
);

ALTER TABLE report_ai_review_runs
    ALTER COLUMN report_id DROP NOT NULL,
    ADD COLUMN upload_id uuid REFERENCES report_ai_review_uploads(id),
    ADD CONSTRAINT report_ai_review_single_source CHECK (num_nonnulls(report_id, upload_id) = 1);

CREATE UNIQUE INDEX report_ai_review_upload_request ON report_ai_review_runs(upload_id,requested_by,idempotency_key)
    WHERE upload_id IS NOT NULL;
CREATE UNIQUE INDEX report_ai_review_one_active_upload ON report_ai_review_runs(upload_id)
    WHERE upload_id IS NOT NULL AND status IN ('QUEUED','PARSING','REVIEWING','VALIDATING');
CREATE INDEX report_ai_review_source_recent ON report_ai_review_runs((COALESCE(report_id,upload_id)),created_at DESC,id DESC);
