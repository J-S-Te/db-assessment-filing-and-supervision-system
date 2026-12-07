-- 备案预审周度观测查询（只读）
-- 用法：psql "$GRADE_BUSINESS_DSN" -f deploy/filing-audit-metrics.sql
-- 约束：仅执行 SELECT；建议连接只读账号或设置 default_transaction_read_only=on。

\echo '== 1. 引文核验状态（按周，含已归档批次）=='
-- 统计 locate_evidence 启用后写入的 verificationStatus，观察 verified/unverifiable 比例。
with all_batches as (
  select id, created_at, check_results from filing_prechecks
  union all
  select id, created_at, check_results from filing_precheck_history
)
select date_trunc('week', p.created_at)::date as week,
       count(distinct p.id) as batches,
       count(*) as evidence,
       count(*) filter (where e->>'verificationStatus'='verified') as verified,
       count(*) filter (where e->>'verificationStatus'='unverifiable') as unverifiable,
       round(100.0*count(*) filter (where e->>'verificationStatus'='unverifiable')/nullif(count(*),0),1) as unverifiable_pct
from all_batches p,
     jsonb_array_elements(coalesce(p.check_results,'[]'::jsonb)) c,
     jsonb_array_elements(coalesce(c->'evidence','[]'::jsonb)) e
where e ? 'verificationStatus'
group by 1 order by 1 desc;

\echo '== 2. 调用次数与用量分布（按周，含已归档批次）=='
-- 以用量明细按任务聚合，取消和重跑归档的批次也会计入；阈值 50 对应运行日志告警。
with per_job as (
  select job_id,
         min(recorded_at) as started,
         count(*) as calls,
         sum(prompt_tokens + completion_tokens) as tokens
  from filing_precheck_ai_usage
  group by job_id
)
select date_trunc('week', started)::date as week,
       count(*) as jobs,
       count(*) filter (where calls > 50) as high_call_jobs,
       round(percentile_cont(0.95) within group (order by calls)) as p95_calls,
       max(calls) as max_calls,
       round(max(tokens)/1000) as max_tokens_k
from per_job
group by 1 order by 1 desc;

\echo '== 3. 输出截断与响应质量（按周）=='
-- truncations 高说明 max_tokens 可能不足；incomplete/invalid 反映模型回包质量问题。
select date_trunc('week', recorded_at)::date as week,
       count(*) as calls,
       count(*) filter (where finish_reason='length') as truncations,
       count(*) filter (where outcome='incomplete_response') as incomplete,
       count(*) filter (where validation_status='invalid') as invalid
from filing_precheck_ai_usage
group by 1 order by 1 desc;

\echo '== 4. 最近批次（含归档）=='
select source, job, created, status, calls, coverage, issues from (
  select 'active' as source, left(id::text,8) as job, created_at,
         to_char(created_at,'MM-DD HH24:MI') as created, status,
         ai_budget_calls as calls,
         coalesce(audit_coverage->>'status','-') as coverage,
         jsonb_array_length(coalesce(audit_issues,'[]'::jsonb)) as issues
  from filing_prechecks where check_source='deepseek'
  union all
  select 'archived', left(id::text,8), created_at,
         to_char(created_at,'MM-DD HH24:MI'), status,
         ai_budget_calls, coalesce(audit_coverage->>'status','-'),
         jsonb_array_length(coalesce(audit_issues,'[]'::jsonb))
  from filing_precheck_history where check_source='deepseek'
) recent
order by created_at desc limit 10;
