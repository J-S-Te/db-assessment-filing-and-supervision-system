CREATE TABLE implementation_cooldown_settings (
    version bigint PRIMARY KEY CHECK (version > 0),
    days integer NOT NULL CHECK (days BETWEEN 1 AND 365),
    changed_by uuid REFERENCES access_accounts(id),
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

INSERT INTO implementation_cooldown_settings(version, days) VALUES (1, 15);

ALTER TABLE implementation_reports ADD COLUMN review_cooldown_until timestamptz;

CREATE INDEX implementation_reports_review_cooldown
    ON implementation_reports (filing_id, assessment_org, review_cooldown_until DESC)
    WHERE review_cooldown_until IS NOT NULL;
