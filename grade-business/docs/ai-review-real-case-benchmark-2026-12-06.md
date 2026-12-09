# 真实整案基准（单案合成材料）

生成时间：2026-12-06
模型：deepseek-flash（本地配置，reasoning=high）
材料：goldenForm + goldenReport，单对象两件（备案表、定级报告）
并发：单案 case_model_concurrency=2；串行 3 次，每次独立检查点
口径：进入 AssessWithCheckpoints 到返回稳定结果；不含队列等待/数据库落库
调用统计：供应商 usage 汇总；未返回 usage 的调用按 0 计

## 结果

| run | 耗时 | 调用数 | prompt tokens | completion tokens | reasoning tokens | 规则结论 | 错误 |
|---|---|---|---|---|---|---|---|
| 1 | 3m43.730s | 16 | 167,554 | 73,902 | 56,581 | 12 | 无 |
| 2 | 3m28.504s | 14 | 152,377 | 76,389 | 54,764 | 12 | 无 |
| 3 | 3m54.532s | 17 | 178,038 | 82,631 | 59,833 | 12 | 无 |

- **P50：3m43.730s（223.7 s）**
- **P95：3m54.532s（234.5 s）**
- 最小 3m28.504s，最大 3m54.532s
- 平均：调用 15.7 次、prompt 166,323、completion 77,641、reasoning 57,059

## 解读

1. 提供商时延占绝对主导：同一路径后端回环仅 44 ms，真实单案 224–235 s，差异来自 14–17 次模型调用与高 reasoning 输出。
2. 单案两件材料的 prompt 达 15–18 万 token、completion 7–8 万，说明“送审上下文/输出预算”是成本主因；后续剪枝/章节包应优先验证 token 收益，而不是只减规则条数。
3. 3 次均返回 12 条规则结论且无错误；调用数波动（14/16/17）来自截断/补查与分组差异，需在日志中逐案核对。
4. 该结果不能与历史 489–726 s 整案直接比较：材料规模、对象数、图像/拓扑与是否预热均不同；不据此认领 100×。

## 复现

- 测试：internal/filingaudit/real_case_benchmark_test.go，需设置 REAL_BENCH=1（默认跳过，CI 不发起真实调用）。
- 配置：../../config/filing-audit.deepseek.local.json（key 不写入日志/提交）。
