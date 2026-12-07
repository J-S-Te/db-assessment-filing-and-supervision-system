CREATE TABLE filing_audit_preparations (
    filing_id uuid PRIMARY KEY REFERENCES business_cases(id) ON DELETE CASCADE,
    revision bigint NOT NULL,
    check_profile text NOT NULL,
    protocol text NOT NULL,
    materials jsonb NOT NULL,
    claim_token uuid NOT NULL,
    lease_until timestamptz,
    prepared_at timestamptz,
    sealed_content text NOT NULL DEFAULT '',
    CHECK ((prepared_at IS NULL AND lease_until IS NOT NULL AND sealed_content = '')
        OR (prepared_at IS NOT NULL AND lease_until IS NULL AND sealed_content <> ''))
);
