# AI 备案审核 · 重构基线（阶段 0）

> 冻结时间：2026-12-06，代码基线 main 08a34dc。
> 用途：后续每个重构阶段用同一批备案复跑，对比调用数、耗时、token 与问题结构。

## 1. 基准批次

| 批次 | 备案 | 调用 | token | 耗时 | attempt | 完成时间 |
|---|---|---|---|---|---|---|
| `3abcb217` | 馆室一体化系统 | 30 | 827k | 753s | 1 | 2026-12-06 |
| `7e26b145` | 网上银行系统 | 26 | 613k | 597s | 1 | 2026-12-06 |
| `ca9aae54` | 民意电话调查 CATI | 25 | 588k | 529s | 1 | 2026-12-06 |

均值：**27 次调用 / 676k token / 626 秒**，全部 attempt=1（期限与并发调整后无续审）。

## 2. 阶段耗时占比（近 20 任务聚合）

| 阶段 | 调用 | 总耗时 | 占比 |
|---|---|---|---|
| deepseek（单件） | 385 | 16,359s | 64% |
| deepseek_compare | 184 | 4,616s | 18% |
| deepseek_summary | 117 | 4,418s | 17% |
| deepseek_vision | 20 | 289s | 2% |

## 3. 复跑方法

```sql
-- 批次总览
select left(id::text,8) as job, ai_budget_calls, round(ai_budget_tokens/1000) as tokens_k,
       round(extract(epoch from (finished_at-created_at))) as seconds, attempt
from filing_prechecks where id = '<job>';

-- 阶段分布
select stage, count(*), round(avg(duration_ms)) as avg_ms, round(sum(duration_ms)/1000.0) as total_s
from filing_precheck_ai_usage where job_id = '<job>' group by 1 order by total_s desc;
```

## 4. 阶段 0 新增观测

- `filingaudit.PruneCandidates`：计算本批可完全由本地确定性规则结清的规则（当前仅单位信息，跨材料规则不进入候选）。
- 预审结束时写日志 `备案预审可本地结清规则`，用于统计剪枝命中率。
- 该观测**不改变任何模型调用**，仅用于阶段 1 收益评估。

## 5. 阶段验收口径

- 阶段 1：调用数较基线下降 ≥20%，单位信息等确定性规则 100% 本地结清。
- 阶段 2：每批再减少 4–5 次汇总调用。
- 每个阶段必须满足：698 个既有测试全绿、3 个基准批次复跑无回归、问题结构（CSV 记录类型与归属）不劣化。
