-- 允许撤回后的自主备案重新送初审，在原审核轨迹中登记真实的前置状态。
ALTER TABLE case_review_events
    DROP CONSTRAINT case_review_events_from_status_check,
    ADD CONSTRAINT case_review_events_from_status_check
        CHECK (from_status IN ('draft','pending_initial','pending_final','approved','returned')
            OR (from_status='withdrawn' AND action='submit' AND to_status='pending_initial'));
