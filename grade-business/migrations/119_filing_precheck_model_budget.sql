ALTER TABLE filing_prechecks
    ADD COLUMN ai_budget_calls bigint NOT NULL DEFAULT 0 CHECK (ai_budget_calls >= 0),
    ADD COLUMN ai_budget_tokens bigint NOT NULL DEFAULT 0 CHECK (ai_budget_tokens >= 0);
