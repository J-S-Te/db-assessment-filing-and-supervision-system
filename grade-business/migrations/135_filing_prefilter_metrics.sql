-- 字面相似度预筛和 DAG 剪枝的每次模型调用归因计量。
ALTER TABLE filing_precheck_ai_usage
    ADD COLUMN pruned_rules_count integer NOT NULL DEFAULT 0
        CHECK (pruned_rules_count >= 0),
    ADD COLUMN saved_tokens_est bigint NOT NULL DEFAULT 0
        CHECK (saved_tokens_est >= 0);
