-- 记录正在执行的阶段最近一次存活时间，以便租约过期时只累计已观测的运行时段。
ALTER TABLE filing_prechecks ADD COLUMN progress_observed_at timestamptz;
