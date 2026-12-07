-- 归档批次同样保留模型调用与 token 用量，供取消和重跑病例进入统计。
ALTER TABLE filing_precheck_history
    ADD COLUMN IF NOT EXISTS ai_budget_calls bigint NOT NULL DEFAULT 0 CHECK (ai_budget_calls >= 0),
    ADD COLUMN IF NOT EXISTS ai_budget_tokens bigint NOT NULL DEFAULT 0 CHECK (ai_budget_tokens >= 0);
