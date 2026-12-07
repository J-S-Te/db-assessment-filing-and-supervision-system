-- 终态结果摘要：发布时对规则结论与覆盖范围取 SHA-256，供离线核对是否被改写。
ALTER TABLE filing_prechecks ADD COLUMN IF NOT EXISTS result_sha256 text;
ALTER TABLE filing_precheck_history ADD COLUMN IF NOT EXISTS result_sha256 text;
