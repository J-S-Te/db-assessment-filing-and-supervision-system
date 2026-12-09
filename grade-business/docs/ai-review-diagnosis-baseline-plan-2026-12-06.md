# 现状诊断、基线数据与分批重构计划（第 1 轮）

- 日期：2026-12-06
- 仓库：`grade-business`，HEAD `a3c1472`（第 17 轮从 `8be7c47` 迁移）；外层工作区 `0ebe5e33`
- 最终 7 部分验收报告：见 `docs/ai-review-final-acceptance-2026-12-06.md`
- 验证日志：见 `docs/ai-review-verification-2026-12-06.log`
- 端到端架构：见 `docs/ai-review-architecture-2026-12-06.md`
- 范围：`internal/precheck`、`internal/filingaudit`、`internal/cases`
- 原则：审核规则准确性 > 证据与可追溯性 > 原有功能与测试 > 性能与减码

## 1. 本轮结论

- 原有测试资产 0 修改、0 删除；新增测试/基准文件另建。全量 Go、竞态、Python 测试通过（见第 7 节）。
- 修复 1 个确定的并发名额缺陷；新增可选单案全阶段并发上限；消除 2 处调用内重复正则编译（实测 119×/2.2×）；为检查点指纹长度不匹配增加防御性越界保护（有回归用例证明旧代码会 panic）。
- 后端热点与整案边界已量化：整案 500–900 秒由供应商请求主导；回环独立阶段后端约 0.52–0.54 秒/10 请求，主要分配来自 `proofSourceSections` 的重复全量扫描。
- 100× 整案提速与 50% 净减码均未达成，差距与客观约束见第 8 节；未通过改统计口径、删规则、缩上下文或加待核刷指标。

## 2. 冻结基线

| 项 | 值 | 证据 |
|---|---|---|
| 主线提交 | `a3c1472`（迁移后权威基线；原基线 `8be7c47` 仅保留历史数据） | `git rev-parse HEAD` |
| 外层工作区 | `0ebe5e33`（落后 origin/main 7） | 外层 git |
| 参考提交 `f6bc7b7` | 不存在，无法核对 | `git cat-file` 失败 |
| 规则/提示词 | 12 条正式规则；`RuleProfile()` 未变 | `internal/filingaudit/rules.go:43-87` |
| 本地模型配置 | deepseek-flash；reasoning=max；timeout=180s；max_tokens=16384；无显式并发/缓存开关 | `config/filing-audit.deepseek.local.json` |
| 生产配置/运行版本 | 未知 | 未连接运行服务 |
| 机器 | Apple M5 Pro / macOS arm64 / go1.26.4 | `go version` |
| 手写生产代码（a3c1472 干净基线） | **46,255 行**（filingaudit 42,762 + precheck 3,493）；原 `8be7c47` 为 45,893 行 | 干净 worktree 汇总 |
| 本次改动后 | **47,058 行（+728，+1.57%）** | 当前工作树汇总 |
| 测试资产 | 687 个 Go 测试文件、31 个 Python、14 个前端 | 逐文件 SHA-256 |
| 测试基线 | `go test ./...` 32 包通过；`-race precheck` 通过；Python 44 项通过 | 本机日志 |

## 3. 现状能力核对

| 能力 | 结论 | 证据 |
|---|---|---|
| 12 条规则 / 报告 R01–R14 / 规则组 / 子项 | 规则目录 12 项；5 个规则组；子项由 `PlanAuditSubchecks` 预登记；R 项按规则方法消费，无独立 R 对象 | `rules.go`、`deepseek_groups.go:21`、`audit_subchecks.go:25` |
| AI 开 / 关 / 本地核验 / 业务待核 / 技术缺项 / 不适用 / 部分发布 | AI 关走 `Evaluate` 本地规则；未授权外部处理只跑本地；部分结果带 `fallback/coverage/GapKind` | `precheck/service.go:756-940`、`coverage.go:55-66` |
| 单案 2 个模型名额是否覆盖全部任务 | 对话、视觉、OCR 都经 `providerAdmit`，覆盖完整；但**默认没有单案 2 路上限**（默认全局 6、单份材料规则组不限） | `deepseek.go:379`、`deepseek_vision.go:410`、`deepseek_ocr.go:63-96`；本报告 5.2 |
| 跨材料提前调度前提 | `overlap_review_stages` 开启、共享名额启用、≥3 份材料、无整案预算；两件均完成单件、非长文、无待核图像/视觉缺口、无拓扑 OCR | `deepseek_overlap.go:28-38,96-137` |
| sourceId/材料版本/对象/字段/坐标/图像区域/双边证据 | sourceId 为请求内编号，回包按来源与规则归属校验，引文需连续存在；对象身份由附件/归档成员/范围隐式绑定，**promptSource 无显式 ObjectID 字段** | `deepseek.go:78-92,762-777`、`deepseek_citation_quotes.go:15-42` |
| 检查点续审 | 输入指纹含文档内容、配置、规则、提示词、单位、策略版本；`force` 仅同 job 复用 | `deepseek_checkpoints.go:27-93`、`precheck/ai_checkpoints.go:53-70` |
| 预算等待结算 | 请求前预留、回执后按真实用量结算；预算耗尽保留已核结果 | `deepseek.go:398`、`precheck/ai_checkpoints.go:232-265` |
| 截断缩小请求 | `finish_reason=length` 触发加额度/分组/拆规则 | `deepseek.go:456-458`、`deepseek_conversations.go:1213-1240` |
| 迟到回包 | 请求取消即不落库；Save 需当前 claim；批次内 single-flight；未发现覆盖新结果的路径 | `exact_work.go`、`response_cache.go`、`ai_checkpoints.go:76-105` |
| 连续 3 次超时无新增核验 | 计数仅“超时且无新进展”递增，第三次发布部分结果 | `precheck/service.go:684-706,981-1004` |
| 终审确定性归并 | 存在 `terminal_code_merge` 纯代码归并开关，默认关闭；默认仍调模型做终审 | `deepseek_batch.go:790-792,1061-1086` |
| R14 对账与独立缺陷 | 表一 14 唯一填 1 的级别与报告 R14 双边回执；终审只结清同对象同范围摘要 | `filing_current_count_level.go:18-50`、`terminal_audit_summary.go:11-38` |

## 4. 问题清单（更新）

| ID | 级别 | 问题 | 证据/触发 | 状态 |
|---|---|---|---|---|
| F1 | P0 | 独审名额替换共享全局名额，多案突破全局上限 | 旧 `reviewDocuments`；2 案×2 路在全局 3 下峰值 4 | **已修复** |
| F2 | P0/P1 | 默认无单案 2 路上限；与评测协议/README 冲突 | `review_schedule_test.go:208-222` 断言 5/3/4/1；`filing_audit_ab.py:276` 要求 2 | **部分修复**（新增可选 2 路，默认 0；冲突记录） |
| F3 | P1 | 调用内重复编译正则 | `validCheckKey` 每模型条目编译；`issueTextBigrams` 每问题编译 | **已修复**（119× / 2.2×） |
| F4 | P0 | 检查点指纹长度不匹配时越界 panic，批次整体中断 | `keys[index]`；回归用例在旧代码上 panic | **已修复**（按未命中处理 + 跳过保存） |
| F5 | P1 | `proofSourceSections` 按“每条发现×每类技术”重复全量扫描 | 回环 2×1200 行 10 请求分配 370 MB；`anchoredTechnologyFields` 占 98% | 已定位，待修（B2） |
| F6 | P2 | `PlanAuditSubchecks` 每案计算两次 | `service.go:798` + `deepseek_batch.go:219`；约 140 ms/2000 行 | 已确认，待合并（B2/B3） |
| F7 | P1 | 无显式 ObjectID 绑定，跨对象引文无法在来源层硬拦截 | `promptSource` 无对象字段；现有对象配对为规则级 | 待设计（B6） |
| F8 | P1 | 引文只证“存在”，宽松匹配最短 6 字，不证语义支持 | `deepseek_citation_quotes.go:9,15-42` | 已验证，待金标回放（B6） |
| F9 | P1 | 12 条规则始终整体请求；本地已结清字段只作提示，未移出规则/输出 | `requestBody` rules 为 `documentRules(kind)`；`localChecks` 仅提示 | 待评估（B3） |
| F10 | P2 | 终审确定性归并开关默认关闭，仍全量调模型 | `deepseek_batch.go:790` | 待验证（B5） |
| F11 | P2 | 死字段 `reviewLimit` | 旧 `deepseek.go:65`、`deepseek_config.go:195` | **已删除** |
| F12 | — | 检查点复用、迟到回包、3 次超时、OCR/视觉名额 | 见第 3 节 | 已验证 |

## 5. 本轮已完成的改动

| 批次 | 改动 | 文件 | 测试 | 回退 |
|---|---|---|---|---|
| B0 | 冻结测试哈希、全量基线 | 无代码 | 32 包 + 44 Python + 竞态 | 无 |
| B1-1 | 阶段名额叠加共享名额 | `deepseek_admission.go`、`deepseek_batch.go` | `TestConfiguredStageLimitPreservesGlobalCap`（旧代码峰值 4 失败，新代码 ≤3 通过） | 回退两文件 hunk |
| B1-2 | `case_model_concurrency` 全阶段单案上限 | `deepseek_config.go`、`deepseek.go`、`deepseek_admission.go` | 3 个用例（峰值 2/2/1、两案共享全局、指纹不变） | 删除字段与构造参数 |
| B1-3 | 直接调用 `reviewDocuments` 时补绑批次身份 | `deepseek_batch.go` | 同上 | 回退 6 行 |
| B2-1 | `validCheckKey` 正则提升到包级 | `deepseek_structured_findings.go` | 现有校验用例 + 基准 | 恢复函数内编译 |
| B2-2 | `issueTextBigrams` 两处正则提升 | `issue_similar_consolidation.go` | 现有去重用例 + 基准 | 同上 |
| B2-3 | 检查点指纹越界保护 | `deepseek_batch.go` | `TestReviewDocumentsToleratesMissingCheckpointKey`（旧代码 panic） | 恢复直接索引 |
| B2-4 | 同请求复用原件分节：`Document`/`preparedSource` 共享 `proofSections`，证书与表四核验不再按“每条发现×每类技术”重复全量扫描 | `proof_sections_cache.go`、`evidence.go`、`deepseek.go`、`deepseek_sources.go`、`deepseek_certificate_checks.go`、`deepseek_filing_checks.go` 等 | `TestProofSectionsCacheReusesOneSnapshot` + 现有证书/表四/行业用例；回环 0.53 s→0.25 s、370 MB→211 MB | 删除缓存文件与字段即可；未绑定缓存的调用保持原路径 |
| B2-5 | 分节缓存扩展为同时缓存脱敏行；请求开始即绑定缓存，`filingSourceReferences`/证书字段读取复用 | `proof_sections_cache.go`、`deepseek_sources.go`、`certificate_evidence.go` | 缓存语义用例 + 全量用例；回环 211 MB→190 MB，吞吐 6.90→7.18 案/秒 | 还原 `maskedLinesFor` 调用即可 |
| B2-6（本轮） | `PlanAuditSubchecks` 为每次调用的材料绑定共享字段视图缓存；`reportedLevelFields` 复用并返回深拷贝，规划内多次字段扫描降为一次 | `proof_sections_cache.go`、`protection_levels.go`、`audit_subchecks.go` | 现有规划/子项用例 + 基准：2400 行 193→77 ms、22.5→10.8 MB | 删除 `loadFields`/规划入口绑定即恢复 |
| B1-4 | 生产加载默认单案两路：配置文件未出现 `case_model_concurrency` 时 `cmd/manager` 装配为 2；显式 0 关闭、1–4 生效 | `deepseek_config.go`、`deepseek.go`、`cmd/manager/main.go` | `TestProductionDefaultCaseConcurrency`；全量用例通过；库默认仍为 0 以保持原测试 | 删除 `WithDefaultCaseConcurrency` 调用即恢复 |
| B6-1（本轮） | 多对象报告续审只配同对象备案表：`pairedFollowupForms` 按对象编号唯一配对，歧义或缺失时保留原范围 | `deepseek_conversations.go` | `TestFollowupFormsPairSameObject`（甲乙互配、单报告多表、编号缺失、同号歧义） | 单函数回退；未配对时行为不变 |
| B6-4（第 10 轮） | 跨材料确定性缺陷必须有两侧原件引文；单边时降为业务待核并说明缺失 | `issues.go` | `TestCrossMaterialIssueRequiresBothSides`（发现与终审摘要两条路径） | 删除 `requireBilateralCrossIssue` 调用即恢复 |
| B8-2（第 11 轮） | 抽取 `splitFormReports` 替代 4 处相同材料拆分；抽取 `mergeVerifiedAIItem` 替代 2 处相同校验合并；净减 15 行生产代码 | `evidence.go`、`deepseek_groups.go`、4 个规划文件 | 现有规划/校验/终审用例；`TestPlanAuditSubchecksDeterministicAndNonMutating`、`TestReportedLevelFieldsCloneIsolation` | 还原内联代码即恢复，行为不变 |
| B2-9（第 13 轮） | 将 `reportLevelLines`、`businessPassages`、`documentPlatformNumbers` 纳入请求缓存，规则组复用 | `proof_sections_cache.go`、`deepseek_sources.go` | 全量用例 + 回环基准：分配 155→136 MB、allocs 1.52M→1.31M | 还原三处 `proof.load*` 调用即恢复 |
| B8-3（第 14 轮） | 目录与规则组一致性校验；目录新增但未分组时进入兜底组，避免分组审核静默漏审 | `deepseek_groups.go`、`rule_group_coverage_test.go`、`rule_group_fallback_test.go` | 12 规则恰好一次、未分组规则兜底、补充材料不进入规则审核 | 删除兜底组追加逻辑即恢复 |
| B2-10（第 15 轮） | `recordedFilingTechnology` 的 `collect` 回退按每材料缓存；证书每条发现不再全量扫标签 | `proof_sections_cache.go`、`deepseek_certificate_checks.go` | `TestCollectedFieldsCacheMatchesDirectScan`；回环 p50 230→46 ms、分配 136→31.7 MB | 还原 `collectedFields` 调用即恢复 |
| B8-4（第 16 轮） | 抽取 `indexPreparedSources` 替代 7 处相同的来源索引循环；净减 10 行生产代码 | `deepseek_sources.go` 及 7 个调用文件 | 全量 filingaudit/precheck 用例；上游 main 回放通过 | 还原内联循环即恢复 |
| B6-5（第 18 轮） | 已检查子项抑制增加材料身份作用域，避免甲对象回执吞掉乙对象待核；终审事实归并键加入规范化 Subject，避免跨对象合并 | `terminal_checked_suppress.go`、`terminal_issue_merge.go` | `TestSuppressCheckedPendingIssuesKeepsOtherObject`、`TestRefineTerminalIssuesKeepsDistinctObjects` 等 | 还原两处键/判定即恢复 |
| B3-1（第 19 轮） | 上游阶段 1 观测一次求值产出三组候选：`ObservePruneCandidates`；预检日志不再三次 `Evaluate` | `prune_observation.go`、`precheck/service.go` | 等价性用例；基准 473→159 ms、分配 95.4→31.8 MB（约 2.98×） | 还原三次独立调用即可 |
| B3-2（第 20 轮） | 调用前剪枝门槛 `callSitePrunable`：只允许 `localDeterministicRules`，跨材料规则即使双边有据也保留模型复核；观测日志改报可调用前剪枝集合 | `prune_observation.go` | `TestCallSitePrunableKeepsCrossMaterialRules`（`system_information` 严格可剪枝但调用前不可剪） | 还原 `callSitePrunable` 判定即恢复宽口径 |
| B6-6（第 21 轮） | 已检查回执有材料身份、待核无材料线索时不再抑制（宁可重复不跨对象漏审） | `terminal_checked_suppress.go` | `TestSuppressCheckedPendingIssuesKeepsUnprovenObject` | 还原 `len(issue.Evidence)==0` 分支即恢复 |
| B3-3（第 22 轮） | 可选 `prune_local_rules`：短文本、无图像且本地严格结清的规则移出独立请求；结果回填并缺陷优先合并，默认关闭 | `prune_wiring.go`、`deepseek.go`、`deepseek_batch.go`、`deepseek_group_inputs.go`、`deepseek_config.go` | `TestPruneLocalRulesSkipsModelAndKeepsLocalResult`（11/12 规则、本地缺陷保留）、`TestPruneLocalRulesDefaultOff`、`TestMergeSettledRuleChecksPrefersDefects` | 关闭开关或删除 `prune_wiring.go` 调用即恢复 |
| B6-7（第 25 轮） | 终审后按 `Subject` 识别对象，丢弃来自其他对象的证据；全部被丢弃时降为待核 | `object_scope_findings.go`、`deepseek_batch.go` | `TestEnforceObjectScopedFindingsDropsOtherObjectEvidence`、`...KeepsUnknownSubject` | 删除终审后 `enforceObjectScopedFindings` 调用即恢复 |
| B6-8（第 26 轮） | 抑制要求待核的全部可识别材料均被覆盖；归并键加入 Field，同对象不同字段缺陷不互相掩盖 | `terminal_checked_suppress.go`、`terminal_issue_merge.go` | `TestSuppressCheckedPendingIssuesKeepsMixedMaterial`、`TestRefineTerminalIssuesKeepsDistinctFields` | 还原匹配循环与 Field 键即恢复 |
| B5-3（第 27 轮） | 终审请求排除本地已结清规则并复用其结论；默认关闭 | `prune_wiring.go`、`deepseek_batch.go` | `TestSettledTerminalRulesDropsLocalRule`；默认路径用例不变 | 关闭 `prune_local_rules` 或还原 `settledTerminalRules` 调用 |
| B3 | README 并发口径校正、TASK_STATE 记录 | `README.md`、`TASK_STATE.md` | 文档 | `git checkout` |

## 6. 性能基线

### 6.1 整案（仓库验收记录，本次未复测）

| 场景 | 请求数 | 用时 |
|---|---|---|
| 两版对照·改前 | 30 | 705.676 s |
| 两版对照·改后 | 27 | 531.331 s |
| 两路隔离基线 | 27 | 532.124 s |
| 系统B v44 / v46 / v47 | 28 / 28 / 25 | 726 s / 694 s / 489 s |
| 旧版 DOC | — | 1,139 s（终审 938 s） |

### 6.2 后端热点（本机，回环）

| 基准 | 结果 |
|---|---|
| `documentWindows` 2k/10k/40k 行 | 0.98 / 4.06 / 15.65 ms |
| `prepareAISources` 3,000 行 | 105.3 ms、25.5 MB、206,864 allocs |
| `PlanAuditSubchecks` 2,400 行（缓存前） | 193.0 ms、22.5 MB、385,053 allocs |
| 同路径（字段视图缓存后） | **77.0 ms、10.8 MB、158,636 allocs**（约 2.5×，分配降 52%） |
| `AuditCoverage` 2,400 行 | 23–77 ms |
| 独立阶段 2×1200 行 / 10 请求（缓存前） | p50 519 ms、p95 527 ms（0 ms 模拟）；p50 543、p95 550（20 ms 模拟）；370 MB/op |
| 同路径（分节缓存后） | p50 **255 ms**、p95 **265 ms**（0 ms 模拟）；p50 **276 ms**、p95 **282 ms**（20 ms 模拟）；**211 MB/op**、1.76M allocs（约 2.0× 提速、分配降 43%） |
| 同路径（批次缓存 + 派生扫描缓存后） | p50 **229–236 ms**、p95 **232–263 ms**；**136 MB/op**、1.31M allocs（相对首次缓存前约 2.2×，分配降 63%） |
| 同路径（标签字段索引缓存后） | p50 **46 ms**、p95 **47 ms**（20 ms 模拟 p50 69 ms）；**31.7 MB/op**、182k allocs；相对首次缓存前 **11.3×**、分配降 **91%** |
| 迁移后 `a3c1472` 复测 | p50 **44 ms**、p95 **45 ms**；31.7 MB、182k allocs；吞吐 **8.86 案/秒**；`PlanAuditSubchecks` **78.1 ms** |
| 剪枝观测三次求值 vs 单次求值 | 473 ms / 95.4 MB / 1.26M allocs → **159 ms / 31.8 MB / 422k allocs**（2×1200 行） |
| 正则修复前→后 | `validCheckKey` 12.99→0.109 ms/512 次（119×），allocs 471,648→46；`issueTextBigrams` 1.94→0.894 ms/256 次（2.2×），allocs 34.7k→16.8k |
| 吞吐（4 案并发、全局 2、20 ms 模拟） | 5.61 案/秒；40 请求/轮；200 行材料 |

### 6.3 模型与调度

- 历史 27 次调用 = 独审 14 + 跨材料 7 + 终审 6；输入 350,481 token；双并发下等效单次时延约 39.4 s。
- 旧构建单批曾 66 次调用、20 次截断、7 次超时；当前单请求 180 s、整案调用上限 96、token 上限 250 万。
- 关键路径：独立（2 主材并行）→ 长文窗口（按文件串行）→ 跨材料（报告依赖备案表）→ 终审（2 组并行）。

## 7. 测试保护与回归

- 原 687 个 Go 测试文件、31 个 Python、14 个前端测试资产哈希未变；0 删除 0 修改。
- 新增文件：`benchmark_backend_test.go`、`benchmark_scaling_test.go`、`benchmark_regex_test.go`、`benchmark_distribution_test.go`、`deepseek_case_concurrency_test.go`、`deepseek_checkpoint_key_guard_test.go`。
- 本轮改动后：`go build ./...`、`go vet ./...`、`go test -count=1 ./...`、`-race precheck/filingaudit`、Python 44 项均通过（见本轮回归日志）。

## 8. 目标达成与差距

| 目标 | 结果 | 差距/约束 |
|---|---|---|
| 整案 100× | 0/100 | 900 s 中供应商与串行等待 ≥897 s；后端总 CPU 1–3 s。删除全部后端约 1.00–1.01×；请求 27→18 约 1.5×；9 秒需单次 0.67 s（双并发），超出供应商能力 |
| 后端热点提速 | 正则项 119×/2.2×；整体后端未提速 | `proofSourceSections` 缓存预计每案省 0.4–0.5 s，相对整案不可见 |
| 吞吐 | 仅名额层基线 | 无 PostgreSQL/运行服务，未测真实队列吞吐 |
| 净减码 50% | 0%（净 +83 行，+0.18%） | 逐字重复上限约 0.7%；剩余为实质审核逻辑 |
| 测试完整性 | 达成 | 0 删除/修改，全绿 |

## 9. 分批重构计划（后续轮次）

| 批次 | 目标 | 范围/入口 | 验证 | 风险/回退 |
|---|---|---|---|---|
| B2 | CPU/内存零冗余（**部分完成**） | 分节/脱敏/字段出处缓存已实施（0.53 s→0.23 s、370 MB→155 MB）；规划字段视图缓存 193→77 ms；剩余：`PlanAuditSubchecks` 每案两次、引文归一预分配 | 现有用例 + 基准 | 剩余项小批实施；单文件可回退 |
| B3 | 确定性规则剪枝 | 统计“本地已结清子项/规则”覆盖率；对 100% 本地可判规则生成代码结论并移出模型 rules；保留 narrative/证据回执 | 子项覆盖红绿灯 + A/B 语义回放；禁止新增待核 | 最高风险：误删语义检查；按规则白名单逐条开启、逐条回退 |
| B4 | 语义章节包替代机械窗口 | 用章节/R 段边界生成 bundle；保留续表表头、图注、否定条件；跨材料同章节合并 | 长文窗口台账、续表/矩阵用例；请求数与 token 对比 | 中高：改动窗口策略需独立批次，不与 B5 混合 |
| B5 | 终审职责剥离（**部分完成**） | 已为 `terminal_code_merge` 增加安全门：只有已证实的通过/不通过/不适用可进入纯代码终审，部分规则回执回退模型；空回执保留原待核占位行为。剩余：把更多确定性聚合改为代码并默认灰度 | 新增门禁用例 + 原 `TestTerminalCodeMergeSkipsModel` 保持通过 | 中：需证明归并等价；可按规则开关灰度 |
| B6 | 对象绑定与硬拦截（**部分完成**） | 已实施同对象备案表配对与跨材料双边证据发布门禁；剩余：`promptSource` ObjectID/GLOBAL、回包来源越对象丢弃并降级、客观字段 AI 提取+Go 比对、迟到回包单调序列 | 串对象/同名对象/同值异对象对；跨页矩阵；迟到回包注入 | 高：改请求协议会改检查点指纹，需版本化 |
| B7 | 全链路黄金对抗样本（**编排层 + 真实 DOCX 续表已覆盖**） | 甲乙双对象合订材料：甲表/R14 一致；乙 R14 跨页矩阵冲突、建议等级干扰、独立侵害论证缺陷；注入截断与迟到回包 | 已覆盖：双对象计划/发布、端到端编排配对与 R14 冲突、截断重试、迟到合并顺序、真实 DOCX 两张续表矩阵解析；未覆盖：跨 job 全链路；PostgreSQL claim/回收/续审/墙钟已在隔离库验证 | 剩余项需真实环境 |
| B8 | 减码与声明式注册表 | 仅在 B3/B5 后：12 规则门槛/依赖/策略声明化；删除重复映射与历史补丁 | 全量测试 + 规则目录指纹 + 子项覆盖 | 中：跨文件重构，分批提交 |

### 两路并发的决策点（B1，已按方案 C 落地）

- 方案 A：库默认改 2 → 违反现有 4 个断言，不可接受。
- 方案 B（当前）：默认 0，生产/评测显式 `case_model_concurrency=2`；红线按“配置为 2 时峰值 ≤2”验收。
- 方案 C（已实施）：生产加载器 `cmd/manager` 在配置文件未显式给出 `case_model_concurrency` 时调用 `WithDefaultCaseConcurrency(2)`；库默认与 `readDeepSeekConfig` 仍是 0，原测试 5/3/4/1 不受影响；显式写 0 可恢复不限制。新增 `TestProductionDefaultCaseConcurrency` 固定该行为。

## 10. 外部阻塞

- 真实 DeepSeek 回放、真实 Token/时延、A/B 语义质量：需授权材料与调用许可。
- PostgreSQL 集成、迁移、租约并发压测：本机无实例。
- 生产部署开关与运行服务版本：未知。
## 11. 第 2 轮执行记录（黄金样本与截断/迟到合并）

### 11.1 新增用例

| 用例 | 覆盖 | 结果 |
|---|---|---|
| `TestGoldenTwoObjectsR14ConflictAndSuggestedLevel` | 甲/乙双对象合订材料；按对象编号配对不串台；甲备案表与 R14 一致结清且重复应用幂等；乙 R14 位于第 2 页续表且与备案表最终等级冲突；正文“建议安全保护等级”干扰不进入最终等级与证据；乙另有独立侵害程度矩阵错标；同一规则两个独立缺陷均发布且 ID 不重复 | 通过 |
| `TestGoldenTruncatedResponseRetriesWithoutDuplicatingEvidence` | 首个回包 `finish_reason=length`；重试后形成完整 12 规则回执；不保留无效证据、不重复引用 | 通过 |
| `TestGoldenLateResponseCannotOverwriteConfirmedConflict` | 迟到的 pass 回包不能覆盖已确证 R14 冲突（首次合并与纠正合并两条路径）；双方证据保留 | 通过 |

### 11.2 本轮验证到/未验证到的边界

- 已验证（本机合成材料 + 回环）：多对象配对、R14 续表值格引用、建议等级隔离、同规则双缺陷保留、计划与回执幂等、截断重试、合并顺序防迟到覆盖。
- 未验证（需真实环境）：真实 DOCX 跨页续表解析后的表头锚点（现有窗口用例覆盖解析层，本轮用合成 `wordLocation` 建模）；真实供应商迟到回包与数据库 claim 令牌竞争（本机无 PostgreSQL，相关用例在无库环境跳过）；甲对象在两次真实 job 之间不重复派发的端到端断言。
- 上述未验证项保留在 B7 后续轮次，不以本轮通过替代端到端验收。

### 11.3 目标状态

- 100× 与净减 50% 的结论不变：未达成；本轮新增的是正确性回归与两个已有性能修复，不是整案提速。

## 12. 第 3 轮执行记录（B2-1 分节缓存）

- 实现：`Document` 与 `preparedSource` 增加不参与序列化/指纹的共享 `proofSections` 指针；`prepareDocumentSources` 为同一次请求的全部来源绑定同一缓存；`filingTechnologyChoice`、`citedFilingDocuments` 重建材料时继承该指针；所有 `proofSourceSections` 读取改走 `proofSectionsFor`，未绑定缓存的调用保持原路径。
- 效果（回环 2×1200 行、10 请求）：0 ms 模拟 p50 519→255 ms、p95 527→265 ms；20 ms 模拟 p50 543→276 ms、p95 550→282 ms；分配 370→211 MB、3.26M→1.76M allocs；4 案并发/全局 2 吞吐 5.61→6.90 案/秒。
- 复核（第 7 轮，批次共享分节/脱敏/字段出处缓存）：p50 230 ms、p95 238 ms，分配 155 MB、allocs 1.52M，吞吐约 7.1 案/秒；相对首次缓存前的 519 ms/370 MB 约 2.2×、分配降 58%。
- 正确性：新增 `TestProofSectionsCacheReusesOneSnapshot` 固定“同一快照复用、不同材料各自计算、结果与直接计算一致”；现有证书、表四、行业、R14 与黄金样本用例全部通过。缓存不进入 JSON、检查点指纹与请求正文。
- 回退：删除 `proof_sections_cache.go`，还原 `Document`/`preparedSource` 字段、`prepareDocumentSources` 绑定及 `proofSectionsFor` 调用；单批可独立回退。
- B2-2（本轮追加）：`proofSections` 同时缓存脱敏行，`prepareDocumentSources` 开始即绑定，`certificateContextEvidence`/`certificatePlatformFields` 复用。回环 211→190 MB、allocs 1.76M→1.73M、吞吐 6.90→7.18 案/秒；CPU 在噪声范围内。
- B1-4（本轮追加）：生产加载默认单案两路，解决“单案并发突破 2 个槽位”红线与库测试 5/3/4/1 的冲突；显式配置优先。
- B2-4（本轮追加）：`PlanAuditSubchecks` 绑定每材料共享字段视图缓存，`reportedLevelFields` 返回深拷贝供调用方修改；2,400 行规划 193→77 ms、分配 22.5→10.8 MB、allocs 38.5 万→15.9 万（约 2.5×）。
- 剩余：`PlanAuditSubchecks` 每案仍计算两次（发布计划与模型计划输入不同，需接口级解决）。
- B6-1（本轮追加）：报告跨材料续审只送入同对象备案表；对象编号唯一配对时缩小上下文，缺失/歧义时保留原范围。减少多对象串台，同时缩短报告侧请求。新增 `TestFollowupFormsPairSameObject`。
- B2-3（本轮修正后落地）：第一次把缓存挂在 `AssessWithCheckpoints`，但回环基准直接调用 `reviewDocuments`，未覆盖该路径，且缓存快照没有自引用，实测无收益；随后在 `reviewDocuments` 入口（先克隆文档）为完整材料绑定共享 `proofSections`，让快照自引用同一缓存，字段出处、分节与脱敏行按材料只算一次。回环 2×1200 行/10 请求 p50 241→230 ms、p95 254→238 ms，分配 190→155 MB、allocs 1.73M→1.52M；吞吐约 7.1 案/秒。未变化材料不再跨组重复 `filingSourceReferences`，缓存仍不进入 JSON/指纹。
- B6-3（本轮追加）：新增 `TestCheckpointReusesUnchangedObjectOnly`，固定同材料同 job 重领不再发模型请求、仅变化对象按组重算、未变化对象请求体不出现。
- B8-1（本轮追加）：删除无引用的 `singleMaterialAuditPrompt` 与其专用提示常量，合并两处检查点集合校验包装；行为不变，现有用例通过。
- B5-1（本轮追加）：`terminal_code_merge` 增加安全门 `terminalCodeMergeSafe`。纯代码终审只接受带原件引文的确定性结论；部分规则回执时回退模型补齐，避免把本可完成的子项直接落成待核；完全没有逐件结论时保留原占位行为以兼容既有用例。新增 `TestTerminalCodeMergeRequiresCompleteEvidence`、`TestSummarizeReviewsSkipsModelOnlyWhenSafe`，原 `TestTerminalCodeMergeSkipsModel` 未改动并通过。
- B6-4（第 10 轮追加）：跨材料确定性缺陷发布前要求两侧不同材料的可直接核对引文；单边问题降为业务待核并追加缺失说明，发现路径与终审摘要行路径都生效。新增 `TestCrossMaterialIssueRequiresBothSides`，双方证据齐全时保持确认。
- B8-2（第 11 轮追加）：抽取 `splitFormReports` 替代 4 处相同材料拆分，抽取 `mergeVerifiedAIItem` 替代 2 处相同校验合并，生产代码净减 15 行；新增规划确定性/不改入参与字段视图深拷贝隔离用例，锁住第 9 轮缓存语义。
- B7-1（第 12 轮追加）：新增 `TestTwoObjectPipelinePairsFormsAndAppliesR14`，用回环模型跑完包括独立审核、跨材料续审、终审的双对象编排。断言每份报告续审只携带同对象备案表、乙 R14 冲突以 Subject=26002 进入终审且只引乙材料、甲对象无缺陷；甲/乙均被审核。真实 DOCX 解析、PostgreSQL claim 竞争与跨 job 重领仍属 B7 后续。
- B2-9（第 13 轮追加）：把报告等级行、业务段落和平台编号扫描纳入同一请求缓存；回环 2×1200 行/10 请求分配 155→136 MB、allocs 1.52M→1.31M（−12%/−13%），p50 维持 229–236 ms。
- B8-3（第 14 轮追加）：新增规则目录与规则组一致性用例（12 项恰好一次、无目录外引用、补充材料不进入规则审核）；`selectedAuditRuleGroups` 对目录中尚未登记分组的规则生成兜底组，避免未来新增规则被分组审核静默跳过。
- B2-10（第 15 轮追加）：定位到证书核验回退路径 `recordedFilingTechnology → collect` 按“每条发现”全量扫描标签；改为按材料缓存 `entries`。回环 2×1200 行/10 请求 p50 230→46 ms、p95 238→47 ms、分配 136→31.7 MB、allocs 1.31M→182k；4 案并发/全局 2 吞吐 7.1→8.83 案/秒。
- B8-4（第 16 轮追加）：抽取 `indexPreparedSources` 统一 7 处来源索引构建，生产代码 46,292→46,282（净减 10 行），行为不变。
- B6-5（第 18 轮追加）：对上游 `a3c1472` 新增的终审抑制与事实归并做对象作用域加固：已检查回执只抑制同材料待核，另一对象的等级/姓名缺口保留；事实归并键加入 Subject，避免甲/乙独立问题合并丢失。新增两组回归用例，上游原有测试未改动并通过。
- B3-1（第 19 轮追加）：上游 `checkContents` 为记录剪枝观测连续调用三个函数，各自执行一次 `Evaluate`。新增 `ObservePruneCandidates` 单次求值同时产出已结清/严格可剪枝/可本地结清三组候选，预检改为调用一次。等价性用例与基准：2×1200 行 473→159 ms、分配 95.4→31.8 MB、allocs 1.26M→422k（约 2.98×）。
- B3-2（第 20 轮追加）：审计发现上游 `StrictPruneCandidates` 未限制 `localDeterministicRules`，跨材料规则（如 `system_information`）只要双边有据也会进入“可剪枝”集合，若直接接入调用前剪枝会跳过跨材料语义复核。新增 `callSitePrunable`，只允许本地确定性规则；预检观测日志改报该集合。新增用例固定“严格可剪枝但调用前不可剪”的边界。
- B6-6（第 21 轮追加）：收紧已检查子项抑制：回执有材料附件、待核只有对象标识或完全没有材料线索时保留待核，避免“证明不了同对象却按重复丢弃”；回执无材料身份时保持原口径。新增 `TestSuppressCheckedPendingIssuesKeepsUnprovenObject`。
- B3-3（第 22 轮追加）：接入调用前剪枝（默认关闭）。`prune_local_rules` 开启且本批全为 ≤400 行、无图像、无需分组的 form/report 时，用 `callSitePrunable` 结果从独立请求移除规则（当前仅 `unit_information`），回填本地结论恢复 12 项；终审后按“本地缺陷优先、模型缺陷不被本地通过掩盖”合并。回环用例验证送模型规则由 12 降为 11、本地缺陷保留、默认关闭仍送 12 项。注意：规则减少不等于调用次数减少，本轮未产生新的调用级收益。
- B7-2（第 23 轮追加）：新增真实 DOCX 续表解析用例：手工构造含两张等级矩阵表（第二张标注续表）与「建议等级：第四级」干扰段的 DOCX，经生产 `Parse` 解析后两张物理表的矩阵单元格均保留、内容含第四/第五级，建议等级段保留在正文且不进入矩阵，最终等级正文不误标。覆盖真实 DOCX 跨页续表结构，未替代 PostgreSQL/跨 job 端到端。
- B6-7（第 25 轮追加）：新增终审对象证据门禁 `enforceObjectScopedFindings`。材料按 `reportedLevelFields` 的定级对象编号（缺失用系统名称）建立附件到对象映射；发现 `Subject` 能唯一匹配对象时，丢弃来自其他对象的证据；全部证据被丢弃时把发现降为 `pending` 并注明缺少原件依据。Subject 为空/未知/歧义时保持原样。新增两组用例，覆盖跨对象丢弃、单边降待核、未知主体不改写。
- B6-8（第 26 轮追加）：已检查抑制从“任一附件相交即抑制”收紧为“待核全部可识别附件都被同一回执覆盖”，混入另一对象材料的待核保留；终审归并键在对象之外再区分 `Field`，同对象不同字段的独立缺陷不再互相掩盖。两组既有上游用例继续通过。
- B5-3（第 27 轮追加）：开启 `prune_local_rules` 后，终审请求同样排除本地已结清规则，并把 `Evaluate` 结论放入终审复用集合；无待审规则时跳过终审模型。默认关闭，未产生新的调用级收益。
- B6-9（第 29 轮追加）：抑制键加入规则标识，避免不同规则共用事实主题（如系统信息与单位信息都出现“定级对象名称”）时互相抑制；新增对应用例。

### 12.1 基线漂移（第 16 轮核实）

- 第 17 轮已完成迁移：`git stash` 保存 34 个已跟踪改动，`git merge --ff-only origin/main` 从 `8be7c47` 快进到 `a3c1472`，再 `git stash pop` 恢复；无冲突，未修改用户未跟踪文件。
- 迁移后 `go build ./...`、`go vet ./...`、`go test ./...` 全部通过；`-race ./internal/precheck/...` 与关键 filingaudit 用例通过。
- 迁移后基准：独立审核 p50 **44 ms**、p95 45 ms、31.7 MB、182k allocs、吞吐 **8.86 案/秒**；`PlanAuditSubchecks` 78.1 ms。
- 上游 `a3c1472` 已包含确定性剪枝候选与双边证据门槛（#238–#241，仅观测）、终审事实归并与已检查子项抑制（#236/#237）；本次未改动这些新增文件。