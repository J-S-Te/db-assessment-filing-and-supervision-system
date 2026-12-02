ALTER TABLE report_ai_review_runs
    DROP CONSTRAINT report_ai_review_runs_mode_check,
    ADD CONSTRAINT report_ai_review_runs_mode_check
        CHECK (mode IN ('DETERMINISTIC', 'SEMANTIC', 'AI'));
