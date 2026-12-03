ALTER TABLE filing_prechecks
    ADD COLUMN ai_timeouts_without_progress smallint NOT NULL DEFAULT 0
        CHECK (ai_timeouts_without_progress >= 0);
