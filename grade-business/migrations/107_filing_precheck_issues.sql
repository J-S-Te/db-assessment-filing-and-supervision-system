ALTER TABLE filing_prechecks
    ADD COLUMN audit_issues jsonb CHECK (jsonb_typeof(audit_issues) = 'array');

ALTER TABLE filing_precheck_history
    ADD COLUMN audit_issues jsonb CHECK (jsonb_typeof(audit_issues) = 'array');

CREATE TABLE filing_precheck_issue_reviews (
    filing_id uuid NOT NULL REFERENCES business_cases(id) ON DELETE CASCADE,
    job_id uuid NOT NULL,
    issue_id text NOT NULL CHECK (issue_id ~ '^[a-f0-9]{64}$'),
    material_revision bigint NOT NULL CHECK (material_revision >= 0),
    version bigint NOT NULL CHECK (version > 0),
    decision text NOT NULL CHECK (decision IN ('confirmed', 'dismissed', 'checked')),
    remark text NOT NULL CHECK (char_length(remark) <= 2000),
    issue jsonb CHECK (jsonb_typeof(issue) = 'object'),
    reviewer_id uuid NOT NULL REFERENCES access_accounts(id),
    reviewer_name text NOT NULL,
    reviewed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (filing_id, job_id, issue_id, version)
);
