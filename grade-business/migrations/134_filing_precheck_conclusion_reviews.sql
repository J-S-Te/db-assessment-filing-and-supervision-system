CREATE TABLE filing_precheck_conclusion_reviews (
    filing_id uuid NOT NULL REFERENCES business_cases(id) ON DELETE CASCADE,
    job_id uuid NOT NULL,
    conclusion_id text NOT NULL CHECK (char_length(conclusion_id) BETWEEN 1 AND 200),
    material_revision bigint NOT NULL CHECK (material_revision >= 0),
    version bigint NOT NULL CHECK (version > 0),
    decision text NOT NULL CHECK (decision IN ('confirmed', 'dismissed', 'checked')),
    remark text NOT NULL CHECK (char_length(remark) <= 2000),
    reviewer_id uuid NOT NULL REFERENCES access_accounts(id),
    reviewer_name text NOT NULL,
    reviewed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (filing_id, job_id, conclusion_id, version)
);
CREATE INDEX filing_precheck_conclusion_reviews_job
    ON filing_precheck_conclusion_reviews (filing_id, job_id, conclusion_id, version DESC);
