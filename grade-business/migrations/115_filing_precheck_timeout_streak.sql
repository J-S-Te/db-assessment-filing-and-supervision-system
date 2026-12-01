ALTER TABLE filing_prechecks
    ADD COLUMN timeout_retry_streak smallint NOT NULL DEFAULT 0
        CHECK (timeout_retry_streak BETWEEN 0 AND 4);
