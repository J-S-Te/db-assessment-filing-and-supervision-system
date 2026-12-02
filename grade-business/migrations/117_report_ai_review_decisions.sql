-- 人工判定为独立历史，不写回机器审核结果。
CREATE TABLE report_ai_review_decisions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES report_ai_review_runs(id),
    item_id text NOT NULL CHECK (char_length(item_id) BETWEEN 9 AND 512),
    decision text NOT NULL CHECK (decision IN ('CONFIRMED', 'DISMISSED')),
    comment text NOT NULL CHECK (char_length(comment) <= 1000),
    decided_by uuid NOT NULL REFERENCES access_accounts(id),
    decided_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX report_ai_review_decisions_latest ON report_ai_review_decisions(run_id,item_id,id DESC);
