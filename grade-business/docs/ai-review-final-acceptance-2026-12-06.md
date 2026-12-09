# AI 预审模块最终验收报告（7 部分）

生成时间：2026-12-06（第 24 轮汇总）
代码基线：`grade-business` HEAD **`a3c1472`**（内网 main 最新；第 17 轮由 `8be7c47` 迁移）
工作区：未提交改动，按文件/批次可独立回退
验证日志：`docs/ai-review-verification-2026-12-06.log`（构建/全量测试/竞态/Python/基准/行数）
PostgreSQL 验证：`docs/ai-review-postgres-verification-2026-12-06.log`（临时 postgres:16 容器 + 独立 schema 迁移）
架构：`docs/ai-review-architecture-2026-12-06.md`（端到端分层、契约、门禁、降级）

---

## 1. 现状诊断与漏洞清单

### P0（已修复，均有回归用例）

| 缺陷 | 位置 | 触发条件 | 影响 | 证据/用例 |
|---|---|---|---|---|
| 单案阶段名额替换共享名额，多案可突破全局上限 | `deepseek_admission.go`、`deepseek_batch.go` | 显式 `independent_review_concurrency` < `global_model_concurrency` | 多案并发超过全局名额，峰值实测 4 > 3 | `TestConfiguredStageLimitPreservesGlobalCap`、`deepseek_case_concurrency_test.go` |
| 检查点材料指纹少于材料数时整批 panic | `deepseek_batch.go` | 旧检查点键数量与材料不一致 | 单个任务中断、可能丢结果 | `TestReviewDocumentsToleratesMissingCheckpointKey`（旧实现 panic） |
| 跨材料确定性缺陷可单边发布 | `issues.go` | `cross_defect` 仅一侧引文 | 违反“跨材料结论缺一侧证据”红线 | `TestCrossMaterialIssueRequiresBothSides` |
| 上游已检查回执抑制不比较对象 | `terminal_checked_suppress.go`（上游新增） | 甲对象最终等级已检查、乙对象待核 | 跨对象漏审 | `TestSuppressCheckedPendingIssuesKeepsOtherObject`、`...KeepsUnprovenObject` |
| 上游终审事实归并不区分对象 | `terminal_issue_merge.go`（上游新增） | 甲/乙同规则同主题 | 合并丢失一个对象的独立问题 | `TestRefineTerminalIssuesKeepsDistinctObjects` |

### P1（已修复）

- 生产默认单案并发未限制为 2：`cmd/manager` 未显式配置时调用 `WithDefaultCaseConcurrency(2)`，库默认保持 0 以兼容 `review_schedule_test.go`（5/3/4/1）。
- 多对象报告续审把全部备案表送入：新增 `pairedFollowupForms`，按对象编号唯一配对；歧义/缺失保留原范围（`TestFollowupFormsPairSameObject`、`TestTwoObjectPipelinePairsFormsAndAppliesR14`）。
- `terminal_code_merge` 无条件跳过终审：新增安全门，仅完整、有据、无待核图像时纯代码终审，部分回执回退模型（`terminal_code_merge_safety_test.go`）。
- 后端重复全量扫描：分节/脱敏/字段/标签缓存、`PlanAuditSubchecks` 字段视图缓存、`collect` 每发现重复扫描（详见第 3 节）。
- 上游剪枝观测每案 3 次 `Evaluate`：改为 `ObservePruneCandidates` 单次求值（473→159 ms）。
- 上游 `StrictPruneCandidates` 未限制本地确定性规则：新增 `callSitePrunable`，跨材料规则不进入调用前剪枝。
- 规则组静默漏审风险：新增目录/分组一致性用例与未分组兜底组。

### P1/P2（未完成，见第 6 节）

- `sourceId` 强制 ObjectID/GLOBAL、跨对象引用即丢弃降级；客观字段 AI 只提取、Go 裁决；迟到回包数据库单调序列。
- 真实 PostgreSQL claim 竞争、跨 job 端到端、真实供应商 token/耗时复测。
- 终审更多确定性聚合代码化；更大范围重复映射消除。

---

## 2. 改动清单与回退路径

| 批次 | 改动 | 关联问题 | 测试 | 独立回退 |
|---|---|---|---|---|
| B1 | 单案名额叠加、`case_model_concurrency`、生产默认 2 | 并发红线 | `deepseek_case_concurrency_test.go`、`case_concurrency_default_test.go`、`review_schedule_test.go`（原样通过） | 还原 `deepseek_admission.go`/`deepseek_config.go`/`cmd/manager` 对应段 |
| B2 | `proofSections` 缓存：分节、脱敏、出处、字段、标签、等级/业务/平台编号 | 后端重复扫描 | `proof_sections_cache_test.go`、`collected_fields_cache_test.go`、`plan_cache_safety_test.go` | 删除 `proof_sections_cache.go` 与调用点 |
| B2 | `PlanAuditSubchecks` 字段视图缓存 | 规划 2.5× | 现有规划/子项/兼容用例 | 还原 `reportedLevelFields` 与入口绑定 |
| B3-1 | 剪枝观测单次求值 | 每案 3 次 Evaluate | `prune_observation_test.go`、基准 | 还原预检三次调用 |
| B3-2/3 | `callSitePrunable`、可选 `prune_local_rules`、本地结果回填/缺陷优先合并 | 跨材料误剪、规则裁剪 | `prune_call_site_test.go`、`prune_wiring_test.go`、`prune_merge_test.go` | 关闭开关或删除 `prune_wiring.go` 调用 |
| B5 | 纯代码终审安全门 | 部分结论跳过终审 | `terminal_code_merge_safety_test.go` | 恢复无条件 `terminalCodeMerge` |
| B6 | 同对象续审配对、跨材料双边发布门禁、上游抑制/归并对象作用域 | 串台/漏审/独立缺陷丢失 | `followup_form_pairing_test.go`、`issue_bilateral_evidence_test.go`、`terminal_checked_suppress_scope_test.go`、`terminal_issue_merge_subject_test.go` | 按函数还原 |
| B7 | 黄金样本、双对象端到端、截断/迟到、真实 DOCX 续表 | 验收必测 | `filing_golden_adversarial_test.go`、`golden_pipeline_test.go`、`docx_continuation_parse_test.go` | 测试文件独立，可保留 |
| B8 | 死代码/重复实现消除、来源索引/材料拆分/合并辅助 | 减码 | 全量用例 | 还原内联代码 |

---

## 3. 性能对照表

### 3.1 整案（真实供应商）

本会话未获准真实模型与生产 PostgreSQL，**没有新的整案 wall time 可认领**。历史基线仍为：两路隔离 532.124 s；系统 B v44/v46/v47 约 726/694/489 s。按要求不把并行 HTTP 耗时相加，也不据此宣称倍速。

### 3.2 后端代码热点（本机 M5 Pro、Go 1.26.4、回环 2×1200 行/10 请求）

| 指标 | 首次缓存前 | 当前（a3c1472） | 变化 |
|---|---|---|---|
| p50 / p95 | 519 / 527 ms | **44 / 45 ms** | **11.8×** |
| 分配 | 370 MB | **31.7 MB** | −91% |
| allocs | 3.26M | **182k** | −94% |
| 吞吐（4 案并发、全局 2、20 ms 模拟） | 5.61 案/秒 | **8.86 案/秒** | +58% |
| `PlanAuditSubchecks` 2,400 行 | 193 ms / 22.5 MB | **78.1 ms / 10.8 MB** | 2.5× |
| 剪枝观测三次求值 → 单次 | 473 ms / 95.4 MB | **159 ms / 31.8 MB** | 2.98× |

### 3.3 模型与调度成本

- 独立审核请求数未变（每材料 1 次/组路径不变）；本会话无真实 token 账单。
- `prune_local_rules`（默认关闭）在短文本无图像场景可把送审规则 12→11（当前仅单位信息），**不减少请求次数**；未据此认领调用级收益。
- 单案并发上限：生产默认 2，显式 1–4，全局共享上限不被突破。
- 截断/补查/失败率：回环用例覆盖，未获真实供应商统计。

---

## 4. 代码瘦身对照表

| 项 | 行数 |
|---|---|
| 干净基线 `a3c1472`（filingaudit 42,762 + precheck 3,493） | **46,255** |
| 当前工作区（同范围） | **47,058** |
| 净变化 | **+719（+1.55%）** |

- 净减 50% **未达成**；也没有通过删规则、缩上下文、增待核来刷指标。
- 已完成的净减少：删除无引用单材料提示词变量/常量、合并检查点集合校验、`indexPreparedSources`（7 处）、`splitFormReports`（4 处）、`mergeVerifiedAIItem`（2 处）、删除未赋值 `reviewLimit`；单批净减 15/10 行级别。
- 当前增长主要来自并发名额、缓存、剪枝安全门、双边/对象作用域与端到端/回归用例所需的显式逻辑。

---

## 5. 测试完整性证明

- 已跟踪 `*_test.go` 修改：**0 个**（`git diff --name-only | grep _test.go` 为空）；新增 29 个测试/基准文件。
- Go：`go build ./...`、`go vet ./...`、`go test -count=1 ./...` 32 包通过；`-race ./internal/precheck/...` 通过；黄金/端到端/终审/抑制/剪枝/缓存用例 `-race` 通过。
- Python：`python3 -m unittest discover -s tests -p 'test_filing_audit*.py'` → **44 tests OK**。
- 前端 14 个测试资产未改动；本会话未重跑前端（仅文档/Go 改动）。
- 完整命令与输出：`docs/ai-review-verification-2026-12-06.log`。
- 原 CI 门槛 `.gitea/workflows/test.yml` 未改。

---

## 6. 边界条件与漏洞台账

| 项 | 状态 | 证据 |
|---|---|---|
| 单案并发 ≤2（生产默认） | [已修复] | 默认值用例 + 峰值用例 |
| 单案阶段名额不突破全局 | [已修复] | `TestConfiguredStageLimitPreservesGlobalCap` |
| 检查点键不足不中断 | [已修复] | 回归用例 |
| 跨对象 R14 冲突不串台 | [已修复] | 双对象端到端用例 |
| 跨材料确认缺陷必须双边 | [已修复] | 双边门禁用例 |
| 终审发现不得引用其他对象材料（Subject 可识别时） | [已修复] | `TestEnforceObjectScopedFindings*` |
| 已检查回执不吞另一对象待核 | [已修复] | 对象作用域用例 |
| 终审事实归并不跨对象合并 | [已修复] | Subject 归并用例 |
| 纯代码终审不跳部分结论 | [已修复] | 安全门用例 |
| `sourceId` 强制 ObjectID/GLOBAL、越对象即降级 | [待验证] | 需协议版本化与真实回包 |
| 客观字段 AI 提取 + Go 裁决全量覆盖 | [待验证] | 现有局部校验未覆盖全部字段 |
| PostgreSQL claim/回收/续审/墙钟 | [已验证] | 12 项隔离库用例通过（`docs/ai-review-postgres-verification-2026-12-06.log`） |
| 跨 job 端到端不重复派发 | [待验证] | claim/reclaim 已在隔离库验证；跨 job 全链路仍未覆盖 |
| 真实供应商迟到回包/截断统计 | [受外部条件阻塞] | 未获准真实模型 |
| 真实 DOCX 跨页续表解析 | [已验证] | 两张矩阵表 + 建议等级干扰用例 |
| 10 万行长文窗口/成本 | [待验证] | 合成基准，未接真实文档 |

---

## 7. 挑战目标达成评估

| 目标 | 达成度 | 说明 |
|---|---|---|
| 整案 100× | **未达成** | 无真实模型复测；整案由供应商请求主导，后端优化不能压缩供应商时延。历史整案 489–726 s 未变。 |
| 后端热点 100× | **未达成（11.8×）** | 519→44 ms，分配 −91%；继续压缩空间已明显变小。 |
| 系统吞吐 100× | **未达成（+58%）** | 5.61→8.86 案/秒（回环、全局 2）；受 20 ms 模拟时延与并发上限约束。 |
| 手写生产代码净减 50% | **未达成（净 +1.74%）** | 46,255→47,058；重复实现理论上限 <1%，剩余为实质规则/解析/证据逻辑；未删规则或降级。 |
| 审核正确性红线 | **已验证（本机合成/回环）** | 并发、双边证据、对象作用域、串台、待核、独立缺陷、截断/迟到、真实 DOCX 续表均有回归。 |
| 原有测试零删改 | **达成** | 0 个已跟踪测试修改，26 个新增文件，全量通过。 |

**结论**：本轮交付可运行、可审查、可回退的后端与正确性改进，并如实保留未达成的 100×/50% 目标。后续价值最高的投入是：真实供应商与 PostgreSQL 环境复测、B6-2 协议级 ObjectID、长文/图像剪枝，以及终审职责继续代码化。
## 附：真实模型验证

- 2026-12-06 经本地配置最小调用 `deepseek-flash`：HTTP 200、126.5 ms、finish=stop。日志：`docs/ai-review-real-model-2026-12-06.log`。
- 仅连通性验证；整案真实质量/成本仍待完整运行。

## 附：D 瘦身专项

- 计划与基线：docs/ai-review-slimming-plan-2026-12-06.md；逐字重复上限约 0.7
## 附：真实整案基准

- 单案两件、deepseek-flash、并发 2、3 次：p50 3m43.7s，p95 3m54.5s；调用 14–17 次，prompt 15.2–17.8 万 token。
- 明细：docs/ai-review-real-case-benchmark-2026-12-06.md。
# 当前状态刷新（第 15 轮目标，2026-12-07）

- 内网部署版本：`a5cc970`（`/readyz` 200）。
- 生产代码：**47,314 行**；干净基线 `a3c1472` 46,255 行，净 **+1,059（+2.29%）**；原测试零修改。
- D1：求值注册表 12/12、规则组派生、子项计划（规则级 + 计划族）、终审策略已入表。
- C：长文/分组剪枝、图像材料剪枝、GLOBAL 公共标记、问题卡/发现对象作用域均已上线；默认关闭开关不影响现有生产。
- 真实整案基准：deepseek-flash 单案两件、3 次，p50 **3m43.7s**、p95 **3m54.5s**；调用 14–17 次；prompt 15.2–17.8 万、completion 7.4–8.3 万。
- 后端回环：p50 **45 ms**、p95 48 ms、32.0 MB、182k allocs；吞吐 **8.61 案/秒**；`PlanAuditSubchecks` **77.8 ms**。
- 验证日志：`docs/ai-review-verification-2026-12-06.log`（全量 Go/竞态/Python/基准/行数已刷新）。
- 100× 与净减 50% 仍未达成；未删规则、未缩必读上下文、未跳过引文校验、未增加待核。

## 第 23 轮刷新（2026-12-07）

- 部署版本：`81a3377`；生产代码 **47,457 行**（基线 46,255，净 +1,202，+2.60%）。
- D1 已注册策略层：求值、规则组、子项计划（规则级+计划族）、终审策略、发布策略、终审摘要、问题归属、问题事实比较。
- C 已上线：长文/分组剪枝、图像材料剪枝、GLOBAL 公共标记、发现层与问题卡层对象作用域（含主体缺失）。
- 回归：Go 全量/竞态通过；Python **44 项通过**；原测试零修改；本次无新增业务规则。
- 真实基准仍为 p50 **3m43.7s**、p95 **3m54.5s**；回环 p50 **45 ms**、8.61 案/秒；剪枝请求体代理 **−2.55%**。
- 100× 与净减 50% 未达成，继续如实报告。

## 收口审计与后续里程碑（2026-12-07）

- PR #257–#264 全部 merged；原测试差异仅 40 个新增文件、0 修改/删除。
- 可选开关 prune_local_rules、object_scoped_sources 决策为**保持关闭**，启用条件/回退见 docs/ai-review-closeout-audit-2026-12-07.md。
- 真实 token 对照与净减 50% 另列里程碑：docs/ai-review-token-slimming-milestones-2026-12-07.md；M1 尚无稳定真实结果，不认领 token 收益。

## 真实剪枝 Token 对照（2026-12-07）

- 稳定最小双材料、unit_information 本地结清；deepseek-flash low reasoning：
  - 剪枝开启：4 调用、58,867 prompt、22,168 completion、1m08.84s；
  - 剪枝关闭：14 调用、146,623 prompt、45,068 completion、2m13.54s；
  - 调用 −71.43%、prompt −59.85%、completion −50.81%、耗时 −48.45%，12 条结论一致。
- 仍是单样本，不据此直接全量开启开关；进入多对象 canary 候选。

## 多对象 canary 与减码第一批（2026-12-07）

- 真实多对象/图像 canary：11 调用、prompt 126,414、completion 51,444、2m36.61s、12 条结论、无错误；开关仍默认关闭。
- 减码第一批：删除 4 个不可达符号与 1 个未使用变量，生产代码 47,480→47,401（−79）；deadcode/staticcheck 无残留。
