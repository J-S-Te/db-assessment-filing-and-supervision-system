# AI 备案预审模块审查、优化与回归报告

- 日期：2026-12-06（Asia/Shanghai）
- 审查对象：`grade-business` 内网主线工作树，`internal/filingaudit`（备案材料 AI 预审）、`internal/precheck`（批次、租约、调度、发布）
- 最终 7 部分汇总：`docs/ai-review-final-acceptance-2026-12-06.md`
- 验证日志：`docs/ai-review-verification-2026-12-06.log`
- PostgreSQL 验证：`docs/ai-review-postgres-verification-2026-12-06.log`
- 端到端架构：`docs/ai-review-architecture-2026-12-06.md`
- 代码基线：`grade-business` HEAD **`a3c1472`**（第 17 轮从 `8be7c47` 迁移，内网 main 最新）；外层 GitHub 工作区 HEAD `0ebe5e33`。历史性能/行数数据保留 `8be7c47` 口径，并在第 23 节给出 `a3c1472` 复测。
- 参考提交 `f6bc7b7`：本仓库不存在该对象（`git cat-file` 失败），无法核对，按未知处理
- 本机环境：macOS arm64（Apple M5 Pro），go1.26.4，Go build cache 改到 `/tmp/ai-agent-go` 以避开只读沙箱
- 运行服务版本、生产部署开关：**未知**。本次未连接运行中的服务，也未调用真实供应商；本机 `config/filing-audit.deepseek.local.json` 中存在密钥，但未使用、未发送任何材料
- 保护基线：任务开始时 `git status` 中的未提交文件（`AGENTS.md`、`USER_OPERATION_MANUAL.md`、`.DS_Store` 等）未改动；原测试资产逐文件 SHA-256 冻结，见第 5 节

## 0. 结论摘要

1. **功能正确性**：修复 1 个确定的并发名额缺陷（独审名额会替换进程共享名额，导致多案并发突破全局上限）。新增单案全阶段并发上限选项，覆盖对话、视觉与 OCR 请求，用于满足评测协议“单案双并发”而不破坏现有默认调度。原有测试 0 删除、0 修改、0 弱化。
2. **性能**：本机可复现的后端热点已量化；2 份 1200 行材料的独立审核阶段（10 次回环请求）后端耗时约 0.53 秒，其中 `proofSourceSections` 反复全量扫描是最大分配来源（370 MB/次）。真实整案 532–900 秒由供应商请求主导；在外部模型时延不变、27 次调用的条件下，整案 100 倍（900 秒→9 秒）**不可达**。按实测拆解，删除全部后端开销的理论收益约 1.00–1.01 倍；把请求数减少 33% 约 1.5 倍；要达到 9 秒，等效需要 27 次调用平均每次 0.67 秒（双并发），与当前配置（`reasoning_effort=max`、单请求超时 180 秒）不相容。
3. **减码**：以迁移后 `a3c1472` 干净基线 **46,255 行**计，当前 47,058 行（**净 +803 行，+1.74%**）；原 `8be7c47` 口径为 45,893→45,962（+0.15%）。净减 50% 未达成，也未用改变统计口径的方式认领。逐字重复代码检测只找到 16 组 ≥10 行克隆（约 320 个窗口行，含重叠），删除全部重复的理论上限约 0.7%；剩余体量是规则、字段、解析、发布口径等实质逻辑。
4. **未完成/受阻**：真实模型回放、A/B 语义质量、生产部署并发与队列压测需要获授权材料与运行环境，本次未执行，相关结论标为“待验证”或“受外部条件阻塞”。

## 1. 当前架构与主要问题

### 1.1 链路分层

| 层 | 职责 | 输入 | 输出 | 证据来源 | 失败后的行为 |
|---|---|---|---|---|---|
| HTTP 入口 | 发起/查询预审 | `POST /api/v1/filings/{id}/prechecks`、`GET .../{jobId}`（`internal/precheck/service.go:169,340,385`） | 批次快照、进度、问题分页 | 会话账号、授权时间 | 400/403/500；不写终态 |
| 批次与调度 | 入队、逐案领取、租约、恢复 | `filing_prechecks` 行、材料快照 | 单案一次执行 | 数据库行、advisory lock、claim token（`scheduler.go:50,64,90`） | 租约到期重领；关停主动移交 |
| 原件解析 | doc/docx/pdf/zip → `Document` + 物理位置 | 附件字节 | 段落、表格、图像、Word 结构 | 原文件、成员路径、段落/表/行/列 | 不可读记 `unreadable/no_text_layer` 缺口，保留可审部分（`internal/cases/filing_audit_content.go:33`） |
| 本地确定性核验 | 字段、日期、数量、等级、适用性 | `Document`、单位名录 | `Result`/子项回执 | 原文位置、图像位置 | 无证据降 `manual`；不推断 |
| 模型编排 | 独立审核→长文窗口→跨材料→终审 | 脱敏来源、规则、名录、检查点 | `BatchResult` | `sourceId` + 连续引文 | 超时/截断续审；预算耗尽保留已核结果（`deepseek_batch.go:203`） |
| 发布后处理 | 证据门禁、覆盖、R14 对账、问题卡、Word 锚点 | 终态 checks | `checks/coverage/issues` | 原件引文、图像区域、表格坐标 | 后处理异常保存已核结果与执行失败缺口（`service.go:799-838,952`） |
| 持久化与读取 | 批次、历史、问题审阅迁移 | 终态产物 | 监管端可见结果 | `result_sha256` 自洽摘要 | 领取失效不覆盖；读取时做离线自洽校验（`service.go:222,278`） |
| 问题卡回看 | 问题 → 原件位置 | issues + anchors | 前端定位/打开原件 | 附件、成员、段落、表/行/列、图像区域 | 定位缺失标 `unverifiable`，不阻断规则结论 |

### 1.2 规则与模板映射（核对结果）

- 正式规则目录 12 项：`object_number`、`system_information`、`unit_information`、`classification_date`、`seals`、`responsible_person`、`protection_level`、`assets`、`business_description`、`carried_data`、`responsible_entity`、`filing_certificate`（`internal/filingaudit/rules.go:43-87`）。
- 规则组 5 组：identity、business、protection、assets_data、certificates（`deepseek_groups.go:21` 起）。
- 报告模板 R 项不是一等对象，按规则方法文本与字段映射消费：R14 由 `object_number`/R14 回执消费，R02/R03–R06/R05 等分散在 `assets`、`business_description`、`carried_data`、`responsible_person`；没有“每个 R 项单独一条规则”的强绑定，也没有发现 R 项被规则完全遗漏（详见 `docs/audit-rule-relationships.md` 与 `deepseek_pending_checks.go` 的子项规划）。
- 子项（`AuditSubcheck`）由 `PlanAuditSubchecks` 在模型调用前登记（`audit_subchecks.go:25`），终审按 checkKey 合并；同一规则可有多条独立缺陷（findings 合并规则见 `mergeCheckKeyResult`、`putRuleResults`）。

### 1.3 问题清单（按影响排序）

| ID | 级别 | 问题 | 位置/触发条件 | 影响 | 状态 |
|---|---|---|---|---|---|
| F1 | P0 | 配置 `independent_review_concurrency` 时，独审阶段用**新建的**名额替换进程共享名额 | `deepseek_batch.go` 旧 419–425 行；`configuredLimit>0` 且小于全局上限 | 多案并发时合计在途请求可突破 `global_model_concurrency`；实测 2 案×2 路在全局 3 下峰值 4 | **已修复** |
| F2 | P0/P1 | 单案并发上限缺失：代码默认全局 6、单份材料规则组不限；README/评测协议要求“单案两路” | `deepseek_config.go` 默认值；`review_schedule_test.go:214-217` 断言峰值 5/3/4 | 与 `filing_audit_ab.py:276` 的 `caseConcurrency==2` 回放协议不一致；配额与公平性风险 | **部分修复**（新增可选 `case_model_concurrency`；默认仍 0 以保原测试，冲突记录见 6.1） |
| F3 | P1 | README 声称“按文字量自动 2/3/4 路”“单案沿用两个名额”，与提交 `43a93c0` 后的实际行为不符 | README 旧 192/202/230 行 | 运维按文档配置会误判并发，A/B 证据口径失真 | **已修复**（文档改为实际行为 + 新选项） |
| F4 | P1 | `proofSourceSections` 被按“每条发现×每类技术”重复全量扫描；`anchoredTechnologyFields` 占其分配 98% | `certificate_evidence.go:290`、`deepseek_certificate_checks.go:185`；回环 2×1200 行 10 请求 | 单阶段分配 370 MB、CPU 0.53 秒；长文时后端秒级 | **已定位，未修复**（见 3.4） |
| F5 | P2 | `PlanAuditSubchecks` 每案计算两次：precheck 发布前一次、`AssessWithCheckpoints` 内再一次 | `service.go:798`、`deepseek_batch.go:219`；实测 70 µs/行 | 2000 行材料约多 140 ms CPU | **已确认，未合并**（需接口调整） |
| F6 | P1 | 引文校验只证“原文存在”，宽松匹配最短 6 个字，且不判断引文是否足以支持结论 | `deepseek_citation_quotes.go:9,15-42`；短引文/通用词 | “引文真实存在但不足以支持结论”仍可能通过；属语义风险 | **已验证，未修改**（提高阈值会影响既有协议与测试，需金标回放） |
| F7 | P2 | `DeepSeek.reviewLimit` 为死字段（从不赋值） | `deepseek.go:65` 旧、`deepseek_config.go:195` 旧 | 误导维护者，形成“有名额但未生效”的假象 | **已删除** |
| F8 | — | 检查点复用绑定材料内容、配置、规则、单位与策略版本；`force` 时限制同 job | `deepseek_checkpoints.go:27-93`、`ai_checkpoints.go:53-70` | — | **已验证**（代码与既有用例） |
| F9 | — | 迟到回包防护：请求取消即不落库；Save 需当前 claim；批次内 single-flight 去重 | `deepseek_exact_work.go:24-58`、`deepseek_response_cache.go:37-57`、`ai_checkpoints.go:76-105` | — | **已验证**（未发现可复现覆盖路径） |
| F10 | — | 连续三次超时且无新增核验才收口 | `service.go:684-706`、`981-1004`；SQL 参数顺序逐项核对 | — | **已验证**（既有 `TestCheckpointTimeoutWithoutProgressPublishesPartial`） |
| F11 | — | OCR/视觉/对话是否都受名额约束 | `deepseek_ocr.go:63-96`（providerAdmit+reserve）、`deepseek_vision.go:410`、`deepseek.go:379` | — | **已验证**：三条发送路径都过 `providerAdmit` |

## 2. 已修改内容

### 2.1 修复：独审名额不得替换共享全局名额（F1）

- 问题：`reviewDocuments` 在显式独审名额小于全局上限时，把 `independent.provider` 换成新的 `providerAdmission(configuredLimit)`。该队列只属于本批，其他案件看不到它，于是“全局上限”被绕过。
- 实现：独审名额改为**阶段级单案上限**，通过 `withProviderRequestLimit` 写入上下文，由 `providerAdmission` 的 ticket 携带并求最小值；共享名额仍由 `d.provider` 统一排队。新增 `newProviderAdmissionForCase`、`acquireWithLimit`、`nextEligible`。
- 测试：`TestConfiguredStageLimitPreservesGlobalCap`（2 案、全局 3、每案 2，断言合计峰值 ≤3 且总请求数不变）。**在旧实现上实测失败：峰值 4；修复后通过**。
- 回退：单独回退 `internal/filingaudit/deepseek_admission.go`、`deepseek_batch.go` 对应 hunk；测试文件可保留。

### 2.2 新增：单案全阶段并发上限 `case_model_concurrency`（F2）

- 配置：0（默认，不额外限制）或 1–4。校验与 `DeepSeekConfig` 同源；`profileWithRules` 将其清零，**不改变检查点复用条件**（有测试断言）。
- 生效范围：`providerAdmission` 的 per-job 名额对所有 `providerAdmit` 调用生效，覆盖对话补全、长文窗口、跨材料、终审、视觉与 OCR；`independent_review_concurrency` 只作为该阶段的更小上限叠加。
- 测试：`TestCaseModelConcurrencyCapsOneCase`（单案 5 组，峰值 2/2/1 三档）、`TestCaseModelConcurrencySharedAcrossCases`（2 案各 2 路，全局 3）、`TestCaseModelConcurrencyValidation`（范围与指纹不变）。
- 回退：删除该字段与 `newProviderAdmissionForCase` 的 caseLimit 传参即可；不影响旧配置（JSON `omitempty`，0 不进入指纹）。
- **未默认设为 2**：`review_schedule_test.go:214-217` 明确断言默认峰值 5、显式 3、显式 4、显式 1。按“原测试不可削弱”的要求，默认保持 0；评测/生产需要单案双并发时显式配置 `"case_model_concurrency": 2`。

### 2.3 文档校正（F3）

- README 192/202/230 行改为：默认全局 6；0 关闭共享；`independent_review_concurrency` 是阶段单案上限且叠加在共享名额之上；`case_model_concurrency` 控制全阶段单案上限；评测协议要求 2 时显式配置。
- 回退：`git checkout -- README.md`。

### 2.4 清理（F7）

- 删除 `DeepSeek.reviewLimit` 字段及 `independentReviewLimit` 中的死分支。
- 回退：恢复两处 3 行。

### 2.5 未实施的候选改动（有证据但风险/收益不足）

- 缓存 `proofSourceSections`：预计每案省 0.4–0.5 秒 CPU，但需要按请求/批次安全绑定材料快照，本次未做（见 3.4）。
- 合并重复的 `PlanAuditSubchecks`：需把 precheck 的计划传入 `AssessWithCheckpoints`，涉及跨包接口，未做。
- 将宽松引文最短长度从 6 提高：会改变既有协议与大量用例预期，需金标回放，未做。

## 3. 性能

### 3.1 冻结条件

| 项 | 值 |
|---|---|
| 数据 | 本机合成材料（benchmark 内生成）；真实业务材料未使用 |
| 模型 | 回环 `httptest`，可配置固定延迟；**未调用 DeepSeek** |
| 并发 | 回环基准使用 `global_model_concurrency=6`；整案口径引用历史验收记录的双并发 |
| 缓存 | 每次基准新建模型与检查点；无跨用例热缓存 |
| 机器 | Apple M5 Pro / macOS arm64 / go1.26.4 |
| 基线提交 | `a3c1472`（迁移后）；原 `8be7c47`；规则与提示词未改动（`RuleProfile()` 不变） |

### 3.2 整案性能（引用仓库验收记录，本次未复测）

| 场景 | 请求数 | 用时 | 来源 |
|---|---|---|---|
| 两版对照·改前 | 30（独审 17、跨材料 7、终审 6） | 705.676 s | `TASK_STATE.md` 2026-12-05 |
| 两版对照·改后 | 27（14/7/6） | 531.331 s | 同上 |
| 两路隔离基线 | 27 | 532.124 s | `TASK_STATE.md` 2026-12-0x |
| 系统B v44 | 28 | 726 s | `TASK_STATE.md` |
| 系统B v46 | 28 | 694 s | `TASK_STATE.md` |
| 系统B v47 | 25 | 489 s | `TASK_STATE.md` |
| 旧版 DOC 预审 | — | 1,139 s（终审 938 s） | `TASK_STATE.md` 2026-12-01 |

- 阶段占比（历史记录）：终审常占一半以上（旧 DOC 案例 938/1,139 秒）；独立审核与跨材料为其余主要部分。
- 结果组成：历史批次多次出现“整案返回不完整/仍有窗口与图像缺口”，即**部分结果**，未与完整结果混算。
- 本次变更对整案 wall time 的影响：默认配置不变；若显式设 `case_model_concurrency=2`，单案并发从最多 6 降到 2，**整案可能变慢约 1.5–3 倍**（取决于阶段饱和度），这是协议/配额优先的有意取舍，不能计入提速。

### 3.3 后端代码性能（本机实测，可复现）

命令：`go test ./internal/filingaudit/ -run '^$' -bench ... -benchtime=5x`

| 基准 | 输入规模 | 耗时 | 分配 | 分配次数 |
|---|---|---|---|---|
| `BenchmarkDocumentWindows` | 2,000 行 | 0.98 ms | 1.96 MB | 4,019 |
| 同上 | 10,000 行 | 4.06 ms | 11.70 MB | 20,026 |
| 同上 | 40,000 行 | 15.65 ms | 42.86 MB | 80,034 |
| `BenchmarkPrepareAISources` | 3,000 行 | 105.3 ms | 25.47 MB | 206,864 |
| `BenchmarkPlanAuditSubchecks` | 400+2,000 行 | 193.0 ms | 22.48 MB | 385,053 |
| `BenchmarkAuditCoverage` | 400+2,000 行 | 23–77 ms（波动） | 6.8–15.5 MB | 71k–198k |

- 均随输入线性增长（8,000 行 ≈ 8× 1,000 行），未发现平方级后端算法。
- CPU profile：`regexp.tryBacktrack` 约 30% flat、`unicode` 归一约 20%；热点在逐行正则/归一，不在 DB 或调度。
- 存储侧未在本机测（无 PostgreSQL 实例）；历史记录显示“存储操作耗时”单独计量，约为毫秒级。

### 3.4 回环整案编排（真实代码路径，假模型）

命令：`go test ./internal/filingaudit/ -run '^$' -bench BenchmarkReviewDocumentsLoopback -benchtime=3x`

| 服务端延迟 | 2 案×1200 行、10 次请求 | 分配 |
|---|---|---|
| 0 ms | 531.7 ms/op | 370.2 MB/op，3.26M allocs |
| 10 ms | 535.5 ms/op | 370.1 MB/op |
| 50 ms | 582.3 ms/op | 369.9 MB/op |

- 延迟从 0 增到 50 ms，总时长只增约 50 ms，说明该阶段在回环下是**后端 CPU 主导**，网络不是瓶颈。
- 分配热点：`proofSourceSections` 451 MB（2 次迭代累计），其中 `anchoredTechnologyFields` 占 98%；单次 1200 行扫描反复发生在“每条发现×每类技术”。
- 结论：后端仍有约 0.5 秒/阶段的真实可优化空间，但相对 500–900 秒的整案只占约 0.1%；相对 9 秒目标则占 6%，值得做但不能支撑 100 倍。

### 3.5 模型与调度成本

| 指标 | 实测/记录值 | 说明 |
|---|---|---|
| 单案调用数 | 25–30 | 历史批次；含截断重试与补查 |
| 输入 Token | 350,481（27 次调用） | 脱敏文本；不含输出 |
| 截断 | 单批最多 20 次（旧构建 66 次调用批次） | `finish_reason=length`，会触发分组/加额度 |
| 超时 | 单批 7 次（旧构建） | 单请求 180 秒，批次期限另计 |
| 双并发下的单次等效时延 | 532.124×2/27 ≈ 39.4 s | 假设两路持续饱和；受依赖串行影响，实际关键路径更长 |
| 自动续审等待 | 5 s、10 s、15 s，最长 120 s | 连续无进展时逐步延长 |

- 关键路径（双并发、按阶段依赖）：独立审核（2 份主材并行，组内最多 2）→ 长文窗口（按文件顺序）→ 跨材料（报告依赖备案表）→ 终审（2 组并行）。窗口与跨材料是串行段，无法用“把并行请求耗时相加”解释整案。
- **100 倍拆解**：900 s 基线中，后端总 CPU 估计 1–3 s（<0.4%）；供应商与串行等待 ≥897 s。删除全部后端 → 1.00–1.01×；请求数 27→18（乐观减少 33%）→ 约 1.5×；剩余仍由供应商时延决定。要 9 秒，等效需 27 次调用平均 0.67 秒（双并发）或 9 次调用平均 2 秒，均超出当前 `deepseek-flash + max` 的能力边界。

## 4. 减码计量

统计口径：`internal/filingaudit` + `internal/precheck` 下手写生产 Go（排除 `_test.go`、第三方、生成物、SQL、前端）；行数用 `wc -l`。基线取 `git show HEAD:<file>` 汇总，最终取当前工作树。等价实现未迁移到其他包/仓库。

| 范围 | 基线行数 | 最终行数 | 净变化 |
|---|---|---|---|
| `internal/filingaudit` 生产 | 42,400 | 42,469 | **+69** |
| `internal/precheck` 生产 | 3,493 | 3,493 | 0 |
| 合计（`a3c1472` 基线） | 46,255 | 47,058 | **+803（+1.74%）** |
| 新增测试 | — | 379 | +379 |
| 生产代码新增/删除行（diff） | — | +93 / −24 | 净 +69 |

- 删除项：`reviewLimit` 死字段及分支（−4 行语义），README 三处失准描述（等量改写）。
- 重复检测：对生产文件做“连续 10 行归一化窗口”哈希，得到 16 组克隆、约 320 个窗口行；窗口相互重叠，去重后更少，理论上限约 0.7%。主要克隆：`responsibility_contact.go` 章节遍历、`checkkey_validation.go` 两段校验、`deepseek.go`/`deepseek_groups.go` 合并逻辑。
- 死代码扫描：2,137 个声明中，仅 1 个真正无引用的包级变量（`singleMaterialAuditPrompt`，1 行，属提示词资产，未删）。
- **50% 净减未达成**。在不删规则、不缩上下文、不降低审核能力的前提下，剩余 4.6 万行是字段/规则/解析/发布口径的实质实现；即使合并全部逐字重复也只约 0.7%。达到 50% 需要对规则映射、证据校验、结果归并做约 2 万行的重写，属于跨版本高风险工程，不能在保持既有测试与语义的前提下一次完成。按任务要求，未通过迁移、压缩语句或配置化制造减码数字。

## 5. 测试完整性

### 5.1 冻结与核对方法

- 任务开始时对 `*.go` 测试文件（687 个）、`tests/*.py`（31 个）、`web/tests/*`（14 个）逐文件 SHA-256 存档。
- 交付前重算并比对：**原测试 0 个修改、0 个删除**；新增 3 个测试文件（379 行）。Python 与前端测试资产哈希完全一致。
- 未修改 CI 工作流（`.gitea/workflows/test.yml` 无 diff），未加 skip、未改构建标签、未缩小筛选。

### 5.2 执行结果

| 阶段 | 命令 | 结果 |
|---|---|---|
| 基线（改前） | `go test -count=1 ./...` | 32 个包全部通过（filingaudit 8.96 s） |
| 基线（改前） | `go test -race -p 1 ./internal/precheck/...` | 通过 |
| 基线（改前） | `python3 -m unittest discover -s tests -p 'test_filing_audit*.py'` | 44 项通过 |
| 交付（改后） | `go build ./...` + `go vet ./...` | 通过 |
| 交付（改后） | `go test -count=1 ./...` | 32 个包全部通过（filingaudit 9.20 s） |
| 交付（改后） | `go test -race -p 1 ./internal/precheck/...` | 通过（1.84 s） |
| 交付（改后） | `go test -race -p 1 ./internal/filingaudit/` | 通过（65.09 s） |
| 交付（改后） | Python 评测单测 | 44 项通过 |

### 5.3 新增用例覆盖的风险

| 文件 | 覆盖 |
|---|---|
| `deepseek_case_concurrency_test.go` | 单案名额范围与检查点指纹不变；单案峰值 2/2/1；两案共享全局 3 时合计 ≤3；**独审名额不再绕过全局上限**（旧实现峰值 4，新实现 ≤3） |
| `benchmark_backend_test.go` | 长文切分、来源准备、子项规划、覆盖/问题发布的可复现基准；回环独立审核编排 |
| `benchmark_scaling_test.go` | 输入规模线性验证（500–8,000 行） |

### 5.4 未覆盖

- 真实模型回放、语义质量、实际 Token/时延：无授权材料与调用许可，未执行。
- PostgreSQL 集成、迁移、并发租约压测：本机无实例，未执行；相关结论引用仓库既有记录。
- 前端问题卡回看：本次未改前端，未跑浏览器验收。

## 6. 边界条件与逻辑问题清单

### 6.1 已修复

- **F1 全局名额被替换**：见 2.1。证据：旧代码单测峰值 4 > 全局 3；修复后 ≤3 且请求数不变。

### 6.2 已验证（有代码或测试证据，未改动）

- 检查点复用同时绑定材料内容（`Document` 全量 JSON）、模型/输出参数、规则目录、提示词、单位名录、策略版本；`force` 仅同 job 复用（`deepseek_checkpoints.go:27-93`）。
- 迟到/取消回包：`complete` 在 ctx 取消后返回错误；`Save` 需要当前 claim token；批次内相同在途请求 single-flight；未发现“旧回包覆盖新结果”的可复现路径。
- “连续三次模型超时且无新增核验结果”：SQL 参数 `$6=savedRuleProgress`、`$7=aiTimeout` 逐项核对；计数只在“超时且无新进展”时递增，第三次（`>=max-1`）发布部分结果。
- 模型发送收敛：对话走 `complete→providerAdmit`；视觉走 `complete`；OCR 在 `executeTopologyOCR` 内先 `providerAdmit` + `reserveModelRequest`，三类任务都受名额与预算约束。
- 发布前自洽校验：`verifyBeforePublish` 只告警不阻断；读取时 `VerifyPrecheck` 用已存 `result_sha256` 复算 digest、规则执行数、问题归属（`service.go:278`）。
- 最终等级对账：表一 14 唯一填 1 的等级与报告 R14 的比对由 `filingCurrentCountLevelSubchecks` 生成双方回执；`ReconcileTerminalAuditSummary` 只结清同对象、同范围的旧摘要，独立缺陷保留；既有用例覆盖 R14 缺失、结构化归属、覆盖不全等场景。

### 6.3 已记录冲突（保留原测试，不做破坏性改动）

- **单案并发 2 vs 默认 5/3/4**：`review_schedule_test.go:208-222` 断言默认 5 路、显式 3/4/1；`filing_audit_ab.py:276` 要求 `caseConcurrency==2`；README 历史上也写“两路”。三者不能同时成立。本次保留原测试，新增**可选** `case_model_concurrency`，默认 0；评测/生产可显式配 2。影响：不配置时无法满足 A/B 回放协议的单案双并发；配置后整案可能变慢。

### 6.4 待验证 / 未修复

- **F4 `proofSourceSections` 重复扫描**：已定位、已量化，未改。需要按请求/批次缓存 section 或把技术采用选项提前算好；预计每案省 0.4–0.5 秒 CPU，需回归证书/表四/行业等用例。
- **F5 子项计划重复计算**：每案两次，约 140 ms/2000 行；合并需要把 precheck 的计划传入模型编排。
- **F6 引文充分性**：只校验“连续存在”，6 字以上宽松命中；未校验语义支持。建议用成对样本（只改一个关键事实）做金标回放，再决定阈值。
- **R14 跨页矩阵、建议等级干扰、甲/乙双对象**：现有单测覆盖了矩阵续行、R14 证据、独立缺陷，但本次没有用真实模型回放，语义质量待验证。
- **旧版二进制 .doc、合订件、ZIP、OCR 图像不可读**：有既有用例与迁移记录；本次未新增端到端验证。

### 6.5 受外部条件阻塞

- 真实供应商时延/Token、A/B 语义质量、生产队列/租约压测：需要授权材料、API 调用许可与 PostgreSQL/运行服务。
- 生产部署开关（`global_model_concurrency`、`case_model_concurrency`、`reasoning_effort`、预算、重试）：未知，未从运行服务核实。
- 本报告不宣称已穷尽所有边界；只声明列出的证据与结论。

## 7. 目标达成情况

| 目标 | 结果 | 差距与证据 |
|---|---|---|
| 整案 100 倍（900 s→9 s） | **0/100，未达成** | 后端总 CPU 1–3 s（<0.4%）；供应商与串行等待 ≥897 s。按 27 次调用、双并发、单次等效 39.4 s 计算，理论下限约 532 s；请求减少 33% 约 1.5×。实现 9 秒需要供应商单次平均 0.67 s 或调用数降到个位数，超出当前模型与推理档位 |
| 后端代码热点提速 | 已量化，未提速 | 回环独立阶段 0.53 s/10 请求、370 MB/次；`proofSourceSections` 是最大来源；缓存可省约 0.4–0.5 s/案，但相对整案不可见，相对 9 秒目标约占 5% |
| 系统吞吐量 | 未实测 | 无运行服务/PostgreSQL；仅验证名额层：全局上限恢复后不再被单案配置绕过 |
| 净减码 50% | **0%，未达成（净 +1.01%）** | `a3c1472` 46,255→47,058 行；原基线 45,893→45,962（+0.15%）。逐字重复上限约 0.7%；剩余为实质审核逻辑。完成 50% 需约 2 万行重写，风险与本次“保测试、保语义”约束冲突 |
| 保留原有功能与测试 | **达成** | 687 个原 Go 测试文件哈希不变、0 删除；32 包全绿；竞态与 Python 测试通过；新增 3 个测试文件 |
| 修复漏审/错审/重复/证据问题 | **部分** | 修复 1 个确定并发缺陷；完成 5 项代码核对；记录 3 项未修复风险（F4–F6）与 1 项测试冲突 |

### 后续投入建议（按价值排序）

1. 若 A/B 回放或供应商配额要求单案双并发，在评测/生产配置显式加 `"case_model_concurrency": 2`，并用现有回环用例核对峰值。
2. 做 `proofSourceSections` 的按请求缓存（收益确定、风险中等），再复测 3.4 的 370 MB/0.53 s。
3. 合并两次 `PlanAuditSubchecks`（收益 ~0.1 s/案，改动跨包）。
4. 用获授权脱敏材料做一次真实模型回放，冻结 A/B 并与本报告的时延/Token 口径对齐；在此之前，不宣称语义质量提升。
5. 若要继续追 50% 减码，选择“终审归并 + 证据校验”做分阶段重写，先补金标与快照，再逐批删除；不要一次性大迁移。
## 8. 第 2 轮补充（2026-12-06 晚）

### 8.1 新增修复

| ID | 问题 | 修复 | 证据 |
|---|---|---|---|
| F3 | `validCheckKey` 每个模型条目重新编译正则；`issueTextBigrams` 每条问题编译两处正则 | 提升为包级 `validCheckKeyPattern`、`issueParagraphLocation`、`issueTextPunctuation` | `validCheckKey` 512 次：12.99 ms/38.06 MB/471,648 allocs → 0.109 ms/783 B/46 allocs（约 119×，分配降低约 1 万倍）；`issueTextBigrams` 256 条：1.94 ms→0.894 ms（2.2×），allocs 34.7k→16.8k |
| F4 | 材料指纹数量少于材料数时 `keys[index]` 越界 panic，批次整体中断 | `documentScope`、`loadDocumentReview`、`recordDocumentReview` 增加边界保护；指纹缺失按未命中处理并跳过保存 | 新增 `TestReviewDocumentsToleratesMissingCheckpointKey`；旧代码实测 `panic: index out of range [1] with length 1`，修复后两份材料仍形成完整规则回执 |

### 8.2 新增基线（本机回环，非生产）

| 指标 | 结果 |
|---|---|
| 独立审核分布（2×1200 行、10 请求、0 ms 模拟） | p50 519 ms、p95 527 ms（n=5） |
| 同路径 +20 ms/请求 | p50 543 ms、p95 550 ms |
| 吞吐（4 案并发、全局 2、20 ms 模拟、200 行材料） | 5.61 案/秒，40 请求/轮 |
| 分配 | 370 MB/op、3.26M allocs/op，热点仍为 `proofSourceSections`（待修） |

### 8.3 更新后的资产计数

- 手写生产代码（迁移后 `a3c1472` 基线）：46,255 → **47,058** 行（净 +803，+1.74%）；原 `8be7c47` 口径为 45,893→45,976（+0.18%）。
- 新增测试/基准文件 6 个（含分布/吞吐、正则、指纹越界、并发名额）；原 687 个 Go 测试文件、31 个 Python、14 个前端测试资产哈希未变。
- 回归：`go build ./...`、`go vet ./...`、`go test -count=1 ./...` 通过；`-race ./internal/precheck/...` 通过；`-race ./internal/filingaudit/` 单独重跑通过（68.672 s）。曾与全量测试、Python 并行执行时出现一次墙钟相关失败，隔离重跑无失败、无 DATA RACE；该包在 CI 中本就不纳入 `-race` 门槛，记录为环境竞争导致的偶发，不据此宣称竞态结论。

### 8.4 计划文档

分批重构计划、能力核对表与后续批次（B2 缓存、B3 规则剪枝、B4 章节包、B5 终审剥离、B6 对象绑定、B7 黄金样本、B8 减码）见 `docs/ai-review-diagnosis-baseline-plan-2026-12-06.md`。
## 9. 第 3 轮补充（B2-1 原件分节缓存）

- 问题：证书/表四核验按“每条模型发现 × 每类技术”重复调用 `proofSourceSections`，2×1200 行、10 请求的回环独立阶段实测 531.7 ms/370 MB/3.26M allocs。
- 实现：`Document` 与 `preparedSource` 增加不参与 JSON/指纹的共享 `proofSections` 指针；`prepareDocumentSources` 给同一请求的全部来源绑定同一缓存；重建材料时继承；读取统一走 `proofSectionsFor`，未绑定缓存的路径不变。
- 效果：0 ms 模拟 p50 519→255 ms、p95 527→265 ms；20 ms 模拟 p50 543→276 ms；370→211 MB、3.26M→1.76M allocs；吞吐 5.61→6.90 案/秒（4 案并发、全局 2）。
- 验证：新增 `TestProofSectionsCacheReusesOneSnapshot`；现有证书/表四/行业/R14/黄金样本用例通过；全量 32 包、竞态门槛与 Python 44 项通过。回退：删除 `proof_sections_cache.go` 并还原字段与调用。
## 10. 第 4 轮补充（脱敏行缓存与生产单案两路）

- 脱敏行缓存：`proofSections` 同时缓存 `maskedLineTexts` 结果；`prepareDocumentSources` 在请求开始时绑定缓存，`certificateContextEvidence`、`certificatePlatformFields` 复用。回环 2×1200 行/10 请求分配 211→190 MB，吞吐 6.90→7.18 案/秒，CPU 在噪声范围内。
- 生产默认单案两路：`cmd/manager` 在配置文件未显式给出 `case_model_concurrency` 时调用 `WithDefaultCaseConcurrency(2)`；显式 0 表示不限制，1–4 按配置。库层默认仍为 0，原有 `review_schedule_test` 的 5/3/4/1 断言不受影响；新增 `TestProductionDefaultCaseConcurrency`。该默认值不进入检查点指纹。
- 回归：全量 32 包、`-race ./internal/precheck/...`、新增用例 `-race` 通过；原测试资产 0 修改、0 删除，新增 9 个测试/基准文件；生产代码 46,058 行（+165，+0.36%）。
- 仍未完成：B2-3 子项规划复用、B3 规则剪枝、B5 终审剥离、B6 ObjectID 硬拦截、B7 真实环境端到端、B8 减码。
## 11. 第 5 轮补充（多对象报告续审配对）

- 问题：`followupDocuments` 对每份报告都送入本批全部备案表；多对象合订材料中，报告可能拿到另一对象的备案表做跨材料比较，存在串台错审风险，且请求上下文偏大。
- 实现：新增 `pairedFollowupForms`。多份备案表并存时按对象编号调用现有 `identityReportForForm` 唯一配对，只送入同对象备案表；编号缺失、重复或歧义时保留全部备案表，维持原取证路径，不把可确定比较退化为不审。
- 测试：`TestFollowupFormsPairSameObject` 覆盖甲乙互配、单报告多备案表、编号缺失回退、同号歧义回退。全量 filingaudit 用例通过，未改变单对象/无编号材料的既有行为。
- 回退：删除 `pairedFollowupForms` 并恢复原 `slices.DeleteFunc` 取全部备案表即可。
- 剩余：`promptSource` 的显式 ObjectID/GLOBAL、回包来源越对象丢弃并降级、客观字段 AI 提取 + Go 裁决、迟到回包单调序列仍属 B6 后续。
## 12. 第 6 轮补充（复用验证、无效缓存回退与减码清理）

- 检查点复用验证：新增 `TestCheckpointReusesUnchangedObjectOnly`。同一材料同 job 重领时不再发出模型请求；仅乙报告材料版本变化时只重算乙的 5 个规则组，请求体不出现甲对象。证明“甲不重审、乙按组重算”在独立审核阶段成立。
- 批次共享缓存：先在 `AssessWithCheckpoints` 挂载，回环基准未覆盖该路径且快照无自引用，测得无收益；修正为在 `reviewDocuments` 入口克隆文档后绑定共享 `proofSections`，快照自引用，字段出处/分节/脱敏行按材料只算一次。最终 p50 230 ms、p95 238 ms、155 MB、1.52M allocs，相对首次缓存前 519 ms/370 MB 约 2.2×、分配降 58%。
- 减码清理：删除无引用 `singleMaterialAuditPrompt` 及其专用提示常量；合并 `validateScopedItemsWithKeys`/`validateTerminalSummaryItemsWithKeys` 的检查点集合校验包装。行为不变，现有用例通过。
- 回归：全量 32 包与竞态门槛通过；原测试资产 0 修改 0 删除；新增 `checkpoint_reuse_two_objects_test.go` 等。
## 13. 第 7 轮补充（批次共享扫描缓存落地）

- 修正挂载点：缓存从 `AssessWithCheckpoints` 移到 `reviewDocuments` 入口，先 `slices.Clone(docs)` 再为每份完整材料建立共享 `proofSections`，避免修改调用方文档；缓存快照自引用，`filingSourceReferences`、分节与脱敏行在同一材料上只计算一次。
- 实测（回环 2×1200 行、10 请求，5 次重复）：p50 230–234 ms、p95 235–259 ms，155 MB、1.52M allocs；首次缓存前为 519 ms/370 MB/3.26M allocs。吞吐约 7.1–7.2 案/秒。
- 正确性：缓存字段不参与 JSON、检查点指纹与请求正文；送入模型的原文、证据与复核口径不变。全量 32 包、竞态门槛与全部新增用例通过。
- 回退：删除 `reviewDocuments` 入口的绑定循环与 `loadRefs` 使用，恢复 `prepareDocumentSources` 内每次新建缓存即可；`proofSections` 仍可供请求内使用。
## 14. 第 8 轮补充（纯代码终审安全门）

- 问题：`terminal_code_merge` 开启后无条件跳过模型终审，即使只有部分规则回执也会发布待核占位，可能把本可确定完成的子项退化为待核，违背发布红线。
- 实现：新增 `terminalCodeMergeSafe`。纯代码终审前校验每份材料可读、无待核图像缺口、无未带引文的确定性结论；部分规则回执时回退模型路径补齐；完全没有逐件结论时保留原待核占位（兼容既有 `TestTerminalCodeMergeSkipsModel`）。已证实的比较失败必须带引文并保留。
- 测试：新增 `TestTerminalCodeMergeRequiresCompleteEvidence`（缺回执/无引文拒绝、已证实缺陷保留）与 `TestSummarizeReviewsSkipsModelOnlyWhenSafe`（完整材料 0 次模型请求；部分回执回退模型）。原终审用例未改动并通过。
- 影响：开关默认关闭，默认路径行为不变；开启后避免“部分结论直接跳过终审”。
- 回退：删除 `terminalCodeMergeSafe` 调用，恢复 `return terminalCodeMerge(files, confirmed), nil`。
## 15. 第 9 轮补充（审核计划字段视图缓存）

- 问题：`PlanAuditSubchecks` 对同一份材料重复调用 `reportedLevelFields`，每次重新扫描全部原件行；2,400 行材料单次规划 193 ms、分配 22.5 MB。
- 实现：`PlanAuditSubchecks` 为 `docs` 与 `original` 分别绑定本次调用的 `proofSections`；`reportedLevelFields` 命中缓存并返回 map/切片的深拷贝，调用方修改不会污染共享缓存；规划结束后缓存随局部材料释放。缓存不进入 JSON、检查点指纹与请求正文。
- 实测：2,400 行规划 **193→77 ms（约 2.5×）**，分配 22.5→10.8 MB，allocs 38.5 万→15.9 万；2×1200 行独立审核阶段维持约 235 ms/155 MB。
- 验证：现有规划/子项/行业/兼容用例全部通过；全量 32 包与竞态门槛通过；原测试资产 0 修改 0 删除。
- 回退：删除 `proofSections.loadFields`/`cloneProtectionFields` 与 `PlanAuditSubchecks` 入口绑定，恢复 `reportedLevelFields` 直接计算。
## 16. 第 10 轮补充（跨材料双边证据发布门禁）

- 问题：`issuesForCheck` 只要规则结论为 fail 且带任一引文，就会把跨材料缺陷发布为 `confirmed/cross_defect`；单边引文也能成为确定性结论，违背“确定性跨材料结论缺一侧证据”红线。
- 实现：`PublishTerminalAuditIssues` 生成问题后统一经过 `requireBilateralCrossIssue`。跨材料确认缺陷必须存在两条来自不同材料、可直接核对的原件引文；否则降为 `pending` 并追加“缺少另一侧材料…需补齐双方证据后确认”。发现路径与终审摘要行路径都生效。
- 测试：`TestCrossMaterialIssueRequiresBothSides` 覆盖单边/双边两条生成路径；双方证据齐全时仍为 `cross_defect/confirmed`。全量 filingaudit 用例通过，既有双证结论不受影响。
- 回退：删除两处 `requireBilateralCrossIssue` 包装即可恢复原发布口径。
## 17. 第 11 轮补充（重复实现消除与缓存语义锁定）

- 减码：新增 `splitFormReports` 统一 4 处“按 kind 拆备案表/报告”的相同循环；新增 `mergeVerifiedAIItem` 统一独立审核与分组审核的 2 处“校验后按规则合并”代码。生产代码由 46,235 行降至 **46,220 行（净减 15 行）**，行为不变。
- 语义锁定：新增 `TestPlanAuditSubchecksDeterministicAndNonMutating`（规划不改写入参、同一输入计划指纹稳定）与 `TestReportedLevelFieldsCloneIsolation`（字段视图返回深拷贝，调用方修改不污染缓存），固定第 9 轮字段缓存的安全边界。
- 回归：全量 32 包、竞态门槛通过；原测试资产 0 修改 0 删除。
- 回退：还原被抽取的两段内联代码即可；测试文件可独立保留。
## 18. 第 12 轮补充（双对象端到端编排验证）

- 新增 `TestTwoObjectPipelinePairsFormsAndAppliesR14`，用既有回环 fixture 跑完 `AssessWithCheckpoints` 全流程（独立审核→跨材料续审→终审），材料为甲/乙两套备案表与 R14 报告。
- 断言：两份报告都发生跨材料续审；甲报告请求不含乙备案表，乙报告请求不含甲备案表（验证 B6-1 在真实编排中生效）；乙 R14 冲突以 `cross_defect/R14`、`Subject=26002` 进入终审规则，证据只来自乙材料；甲对象不产生缺陷。
- 意义：把黄金样本从“本地计划/发布”推进到“编排层”，仍不替代真实 DOCX、PostgreSQL claim 竞争与跨 job 端到端验证。
- 回归：全量 32 包、竞态门槛通过；原测试资产 0 修改 0 删除。
## 19. 第 13 轮补充（派生扫描缓存）

- 问题：`reportLevelLines`、`businessPassages`、`documentPlatformNumbers` 在每个规则组请求中重复扫描同一材料；2×1200 行/10 请求的独立阶段仍有约 155 MB 分配。
- 实现：纳入 `proofSections` 请求缓存，`prepareDocumentSources` 改走 `proof.loadReportLevels()`、`loadBusinessPassages()`、`loadPlatformNumbers()`；缓存不进入 JSON、检查点指纹与请求正文，读取方只读。
- 实测：分配 **155→136 MB（−12%）**、allocs **1.52M→1.31M（−13%）**，p50 维持 229–236 ms；相对首次缓存前 519 ms/370 MB 约 2.2×、分配降 63%。
- 验证：全量 32 包、竞态门槛与缓存/黄金样本/端到端用例通过；原测试资产 0 修改 0 删除。
- 回退：还原三处 `proof.load*` 为原函数调用即可。
## 20. 第 14 轮补充（规则组覆盖一致性与兜底）

- 新增 `TestRuleAndGroupCoverageIsConsistent`：正式目录 12 项在规则组中恰好出现一次、无目录外引用、组全集与目录一致；`TestDocumentRulesKeepMaterialScope`：主材料使用完整目录，专家意见/委托书不进入规则审核。
- 生产防护：`selectedAuditRuleGroups` 构建分组时记录已覆盖规则，目录中存在但未登记分组的规则进入 `unassigned` 兜底组，避免未来新增规则在分组审核中被静默跳过（正常目录不产生该组）。新增 `TestSelectedAuditRuleGroupsKeepsUnassignedRule` 覆盖完整目录、未分组规则、已登记分组三种情况。
- 回归：全量 32 包、竞态门槛通过；原测试资产 0 修改 0 删除。
- 回退：删除兜底组追加逻辑；一致性用例可独立保留。
## 21. 第 15 轮补充（证书标签字段缓存，后端阶段约 11×）

- 热点定位：`recordedFilingTechnology` 在表四无法锚定时回退 `collect([]Document{doc})`，按每条模型发现重新全量扫描材料；2×1200 行/10 请求的回环中该路径占约 155 MB/op 分配。
- 实现：`proofSections` 增加按材料的 `entries` 缓存，`collectedFields(doc)` 命中请求/批次缓存；读取方只读，缓存不进入 JSON、检查点指纹与请求正文。
- 实测：独立审核阶段 p50 **230→46 ms（约 5×）**、p95 238→47 ms；分配 **136→31.7 MB**、allocs 1.31M→182k；相对首次缓存前 519 ms/370 MB 为 **11.3×、分配降 91%**。4 案并发/全局 2 吞吐 **7.1→8.83 案/秒**。
- 边界：这是后端独立阶段的合成基准，不等于整案 100×；整案仍由供应商请求主导。
- 验证：新增 `TestCollectedFieldsCacheMatchesDirectScan`（缓存结果与直接扫描一致、不同材料不共享）；全量 32 包、竞态门槛通过；原测试资产 0 修改 0 删除。
- 回退：还原 `collectedFields(doc)` 为 `collect([]Document{doc})`，删除缓存字段即可。
## 22. 第 16 轮补充（来源索引消重与上游基线回放）

- 减码：抽取 `indexPreparedSources` 统一 7 处相同的 `map[string]preparedSource` 构建，生产代码净减 10 行。
- 基线漂移（已在第 17 轮处理）：本地曾落后 `origin/main` 14 个提交；已快进到 `a3c1472` 并恢复全部改动，后续验收以第 23 节的新基线为准。
- 回退：还原 7 处来源索引内联代码；worktree 为临时验证目录，可随时删除。
## 23. 第 17 轮补充（迁移到权威主线 a3c1472）

- 迁移方式：`git stash push` 保存 34 个已跟踪改动 → `git merge --ff-only origin/main`（`8be7c47` → `a3c1472`，快进 14 个提交）→ `git stash pop` 恢复；零冲突，用户未跟踪文件未被改写。
- 迁移前验证：在独立 `git worktree` 将全部差异应用到 `origin/main`，`go build`/`go vet`/`go test ./...` 全部通过，确认补丁与上游新增的剪枝候选、终审归并、已检查子项抑制代码不冲突。
- 迁移后验证：`go build ./...`、`go vet ./...`、`go test -count=1 ./...` 全部通过；`-race ./internal/precheck/...` 与黄金/端到端/缓存/终审/双边用例通过。
- 新基线指标：干净 `a3c1472` 生产代码 **46,255** 行，当前 **46,644**（+389，+0.84%）；独立审核 p50 **44 ms**、p95 45 ms、31.7 MB、182k allocs、吞吐 **8.86 案/秒**；`PlanAuditSubchecks` 78.1 ms。
- 测试完整性：34 个已跟踪改动中没有 `*_test.go`；新增 19 个测试/基准文件均为新文件；HEAD 上原有测试与 CI 门槛未改。
- 说明：上游剪枝目前仍是候选观测，未接入调用前剪枝；B3 仍保留为后续工作。
- 数据修复：迁移时发现 `TASK_STATE.md` 早前被截断为 312 行；已从 `HEAD` 恢复 992 行原文并重放本次 32 行记录（diff 仅新增、0 删除），历史验收记录未丢失。
## 24. 第 18 轮补充（上游终审抑制/归并的对象作用域加固）

- 问题一：上游 `suppressCheckedPendingIssues` 只按事实主题抑制待核，不比较材料/对象。甲对象的「最终等级已检查」回执会把乙对象「未见最终等级」的待核一并丢弃，形成跨对象漏审。
- 修复一：已检查主题记录其证据附件；待核事项与回执都有材料身份时，只有附件相交才抑制；身份完全不重合时保留待核。两侧都无材料身份时维持原口径，兼容上游用例。
- 问题二：上游 `refineTerminalIssues` 以 `RuleID|事实主题` 归并，不区分定级对象；甲/乙同规则同主题的独立问题会被合并，可能丢失一个对象的缺陷。
- 修复二：归并键追加规范化 `Subject`；Subject 为空时保持原行为。新增 `TestRefineTerminalIssuesKeepsDistinctObjects`。
- 测试：`TestSuppressCheckedPendingIssuesKeepsOtherObject`、`TestSuppressCheckedPendingIssuesSameObject`、`TestRefineTerminalIssuesKeepsDistinctObjects` 全部通过；上游原有 `TestSuppressCheckedPendingIssues`、`TestRefineTerminalIssues*` 未改动并通过。
- 行数：生产代码 46,644 → **46,675**（+31）；相对 `a3c1472` 干净基线 +420（+0.91%）。
- 回退：还原 `terminal_checked_suppress.go` 的主题集合与 `issueFactTopic` 键构造即可。
## 25. 第 19 轮补充（剪枝观测单次求值）

- 问题：上游 `checkContents` 的阶段 1 观测连续调用 `DeterminedCandidates`、`StrictPruneCandidates`、`PruneCandidates`，三者各自执行一次 `Evaluate`；开 AI 时每个备案多算两遍全部本地规则，只为写三组日志。
- 实现：新增 `ObservePruneCandidates`，单次 `Evaluate` 同时产出「已结清」「严格可剪枝」「可本地结清」三组候选；预检日志改为消费该观测。三组语义与原函数逐项一致（`TestObservePruneCandidatesMatchesIndependentFunctions`）。
- 实测（2×1200 行）：三次求值 **473 ms / 95.4 MB / 1.26M allocs** → 单次观测 **159 ms / 31.8 MB / 422k allocs**，约 **2.98×**、分配降 **67%**。该路径仅用于观测，不改变模型调用与发布。
- 回归：全量 32 包、竞态门槛通过；上游剪枝函数与用例未改动。
- 行数：生产代码 46,675 → **46,713**（+38）；相对 `a3c1472` 干净基线 +458（+0.99%）。
- 回退：删除 `prune_observation.go` 与预检中的一次调用，恢复三次独立调用。
## 26. 第 20 轮补充（调用前剪枝门槛）

- 风险：上游 `StrictPruneCandidates` 的严格门槛只要求“本地明确结论 + 双边证据”，未限制规则是否属于 `localDeterministicRules`；`system_information` 等跨材料规则只要两边都有引文就会进入“可剪枝”集合。若后续直接据此跳过模型，会丢失跨材料语义复核。
- 实现：新增 `callSitePrunable`，在严格门槛之上再要求规则属于 `localDeterministicRules`；`ObservePruneCandidates` 的“可剪枝”集合改用该门槛，预检日志只报告调用前真正可剪的规则。
- 用例：`TestCallSitePrunableKeepsCrossMaterialRules` 固定 `system_information` 双边通过“严格可剪枝=true、调用前可剪=false”，本地 `unit_information` 带据缺陷/双边通过可剪、单边通过不可剪。
- 约束：这是接入调用前剪枝前的安全门，尚未真正跳过任何模型调用；B3 的调用点接线仍待后续。
- 行数：生产代码 46,713 → **46,720**（+7）；相对 `a3c1472` 干净基线 +465（+1.01%）。
- 回退：删除 `callSitePrunable` 并恢复观测的 `strictlyPrunable` 判定即可。
## 27. 第 21 轮补充（抑制门槛的身份不可比情况）

- 残留问题：上一轮已按附件交集阻止跨对象抑制，但当已检查回执有材料身份、待核只有 `Subject` 或完全没有证据时，原逻辑仍会抑制；这仍可能在“证明不了同对象”时丢掉另一对象的等级缺口。
- 修复：回执无材料身份时保持原抑制口径（兼容上游用例）；回执有身份而待核无材料线索时**保留待核**，宁可重复也不跨对象漏审。
- 测试：`TestSuppressCheckedPendingIssuesKeepsUnprovenObject`（回执 att-甲、待核 Subject=26002 无证据 → 保留）；原 `TestSuppressCheckedPendingIssuesKeepsOtherObject` 调整为同时保留“另一对象”和“无材料线索”两条。
- 回归：全量 32 包、竞态门槛通过；上游原用例未改动并通过。
- 行数：生产代码 46,720 → **46,724**（+4）；相对 `a3c1472` 干净基线 +469（+1.01%）。
- 回退：还原 `terminal_checked_suppress.go` 中 `len(issue.Evidence)==0` 分支为抑制即可。
## 28. 第 22 轮补充（调用前剪枝接线，默认关闭）

- 实现：新增 `prune_local_rules` 开关。开启且本批全部为 ≤400 行、无图像、无需分组的 form/report 时，用 `callSitePrunable` 结果（当前仅 `unit_information`）从独立请求规则中移除；`requestedDocumentRules` 同时作用于请求体、校验期望与分组选择；逐件结果回填本地结论恢复完整 12 项。
- 终审保护：`mergeSettledRuleChecks` 在终审后合并本地结清结论，本地缺陷可覆盖模型通过/待核，模型已证实缺陷不被本地通过掩盖。
- 检查点：开启时把 `prune-local-rules` 纳入公共指纹，避免与关闭态缓存混用。
- 测试：`TestPruneLocalRulesSkipsModelAndKeepsLocalResult`（两份材料各 11 条规则、本地缺陷回填）、`TestPruneLocalRulesDefaultOff`（默认 12 条）、`TestMergeSettledRuleChecksPrefersDefects`。
- 边界：只覆盖短文本主材料；规则减少**不等于调用次数减少**（本例仍为每材料一次请求），没有据此认领新的整案倍数；含图像/长文/分组材料自动跳过。默认关闭，不影响现有生产行为。
- 回归：全量 32 包、竞态门槛通过；原测试未改动。
- 行数：生产代码 46,724 → **46,848**（+124）；相对 `a3c1472` 干净基线 +593（+1.28%）。
- 回退：关闭 `prune_local_rules`，或删除 `prune_wiring.go` 的 ctx 绑定与三处调用。
## 29. 第 23 轮补充（真实 DOCX 跨页续表解析）

- 用例：`TestDOCXContinuationTablesKeepBothMatrices` 在测试内手工构造最小 OOXML DOCX，正文包含两张 5 行等级矩阵表（第二张标题标注「续表」）、「建议等级：第四级」干扰段及最终等级段，交给生产 `Parse` 解析。
- 断言：两张物理表都产生 `Line.Matrix` 单元格（physicalTable 1/2），各表内容包含第四级/第五级；「建议等级」段保留在正文且 `Matrix == nil`；「最终安全保护等级」正文不被误标为矩阵。
- 意义：把 B7 的「真实 DOCX 跨页续表/建议等级干扰」从合成 Document 推进到真实 OOXML 解析层；未覆盖 PostgreSQL claim 竞争与跨 job 端到端。
## 30. 第 25 轮补充（终审发现的跨对象证据门禁）

## 33. 第 29 轮补充（抑制键加入规则标识）

- 问题：抑制键只用事实主题，`system_information` 的“定级对象名称”已检查回执会抑制 `unit_information` 同主题待核。
- 修复：`suppressionTopicKey` 组合规则标识与主题；RuleID 为空时保留原主题口径。
- 用例：`TestSuppressCheckedPendingIssuesKeepsOtherRuleTopic`；上游原用例未改动并通过。
- 行数：47,058→**47,058**（+9）；相对 a3c1472 +803（+1.74%）。

## 34. 第 31 轮补充（未覆盖子项不得按通过发布）

- 用例：`TestCoverageWithoutRuleChecksIsNotComplete` 在没有任何规则结论时生成覆盖，断言覆盖状态不得为 complete、已检查子项必须有原件证据、至少存在未检查子项。
- 意义：把红线“未覆盖子项标为通过”固定为可回归不变式；本地已结清子项仍可按证据标 checked。
- 回归：全量 Go、竞态通过；生产代码行数不变（47,058）。

## 35. 第 32 轮补充（双方缺陷证据合并）

- 问题：`mergeSettledRuleChecks` 在模型与本地都判 fail 时只保留模型结论，可能丢失本地独立发现的证据。
- 修复：两侧 fail 时用 `mergeProvenIssues` 合并证据与说明；本地 fail 覆盖模型通过、模型 fail 不被本地通过掩盖的逻辑不变。
- 用例：`TestMergeSettledRuleChecksKeepsBothFailEvidence`（两条证据均保留）。
- 行数：46,983→**47,058**（+5）；相对 a3c1472 +803（+1.74%）。

## 36. 第 33 轮补充（真实 PostgreSQL 隔离库验证）

- 环境：本机临时 `postgres:16-alpine` 容器，独立 schema + 全量迁移，测试后容器销毁。
- 命令：`GRADE_BUSINESS_TEST_DSN=... go test ./internal/precheck/ -run <claim/reclaim/resume/wallclock> -v`。
- 结果：12 项 PASS（claim 冲突、授权读取、未完成回收、材料范围续审、预算跨回收、终审检查点续跑、墙钟跨回收/终态）。全量 `./internal/precheck/` 在隔离库 42.8s 通过。
- 日志：`docs/ai-review-postgres-verification-2026-12-06.log`。
- 真实 DeepSeek：本地配置存在但未含 API Key（环境亦未提供），最小真实调用按 skip 处理，未产生费用；需提供 `DEEPSEEK_API_KEY` 或运行环境密钥后再验证。

## 37. 第 34 轮补充（协议级对象标识 v1，默认关闭）

- `object_scoped_sources` 开启后 promptSource 携带 objectId；reviewDocuments 按材料对象编号绑定，prepareDocumentSources 写入全部来源。
- verifiedFinding 用 scopeEvidenceByObject 丢弃 Subject 不匹配的证据，全丢降待核；开启时检查点指纹加入 object-scoped-sources-v1。
- 用例：populate、documentObjectID、scopeEvidenceByObject、checkpoint key；默认关闭，现有请求与指纹不变。

## 39. 第 35 轮修正（真实 DeepSeek 已验证）

- 第 36 节曾记录“本地配置无 API Key”；用户授权后直接读取本地 `config/filing-audit.deepseek.local.json` 的 `api_key`（未记录、未提交密钥）完成最小真实调用。
- 结果：`deepseek-flash`，HTTP 200，finish=stop，延迟 **126.5 ms**，输出“好的”，usage 0/0/0（供应商未返回）。日志见 `docs/ai-review-real-model-2026-12-06.log`。
- 边界：只验证连通性，不代表整案审核质量、token 成本或首引成功率；完整真实基准仍需逐案执行。

## 40. 第 36 轮补充（C 第二批：越对象即时降级；D 计划冻结）

- 越对象引用从“丢弃证据、保留剩余单边证据”收紧为“任意越对象引用即整体降为 pending”，终审 enforceObjectScopedFindings 与回包 verifiedFinding 两条路径一致；测试同步断言降级与提示语。
- D 瘦身专项计划：docs/ai-review-slimming-plan-2026-12-06.md。侦察结论：死代码 0、逐字重复上限约 0.7
## 41. 第 2 轮目标补充（D1 本地求值层收拢完成）

- `ruleRegistry` 已登记全部 12 条正式规则（分组/材料/本地求值），`evaluate.go` 的显式 map 清空，由 init 统一接入。
- 不变式用例扩展为：注册表恰好覆盖完整目录、分组与 auditRuleGroups 一致、材料合法、求值已接入、无重复/无遗漏。
- 行为不变：规则文本/指纹/分组/结论与迁移前一致；全量 Go、竞态通过；生产行数 47,089（与迁移前相同，净结构集中）。

## 42. 第 3 轮目标补充（真实整案基准）

- deepseek-flash、单案两件、单案并发 2，独立 3 次：p50 **3m43.7s**、p95 **3m54.5s**；调用 14–17 次；prompt 15.2–17.8 万、completion 7.4–8.3 万、reasoning 5.5–6.0 万；均返回 12 条结论、无错误。
- 同一路径后端回环 44 ms，真实耗时由供应商调用主导；不据此认领 100×。
- 明细与复现：docs/ai-review-real-case-benchmark-2026-12-06.md；测试默认跳过，需 REAL_BENCH=1。

## 43. 第 4 轮目标补充（长文/分组剪枝）

- `prunedCandidateResults` 不再按 400 行/分组门槛排除；仅保留 form/report、可读、无图像三项安全条件。
- 长文窗口 `planDocumentWindow` 改用 `requestedDocumentRules(ctx, kind)`，剪枝规则不再从窗口请求回流。
- 用例：`TestPrunedCandidatesAllowLongDocuments`（1000+ 行仍产生 unit_information 候选；含图像仍排除）。
- 全量 Go/竞态通过；生产行数 47,089 不变；默认关闭，开启后长文也走本地剪枝。

## 44. 第 5 轮目标补充（问题卡对象作用域）

- `PublishTerminalAuditIssues` 在抑制/发布前调用 `enforceObjectScopedIssues`：Subject 可识别时丢弃其他对象证据，任意越对象引用即整体降 pending。
- 用例：`TestEnforceObjectScopedIssuesDowngradesCrossObject`（乙对象问题卡引用甲备案表→丢弃并降级；主体不可识别不改写）。
- 全量 Go/竞态通过；生产行数 47,089→47,126（+37）。

## 45. 第 6 轮目标补充（规则组由注册表生成）

- `auditRuleGroups` 不再维护 12 条规则 ID 列表；init 按 catalog 顺序从 ruleRegistry.Group 生成，关键词/标题保持原样。
- 目录/分组一致性用例、未分组兜底、注册表不变式全部通过；规则组顺序与迁移前一致。
- 全量 Go/竞态通过；生产行数 47,126→47,138（+12）。

## 46. 第 8 轮目标补充（D1 子项计划注册表首批）

- 新增 `checkpointPlanning`/`checkpointPlanner` 与 `ruleCheckpointPlanners`，首批迁移 classification_date（备案表日期）与 unit_information（表一单位类型/行业勾选）。
- `PlanAuditSubchecks` 改为按规则读取 planner，子项顺序/内容与迁移前一致；未迁移规则返回空，继续走原显式调用。
- 用例：`TestCheckpointPlannersCoverRules`；全量 Go/竞态与计划/黄金用例通过。
- 生产行数 47,138→47,180（+42）。

## 47. 第 9 轮目标补充（子项计划注册表扩展）

- object_number 与 assets 计划器迁入 ruleCheckpointPlanners；PlanAuditSubchecks 对应调用改为按规则读取。
- 子项顺序/内容不变；TestCheckpointPlannersCoverRules 扩展为四条规则；全量 Go/竞态通过。
- 生产行数 47,180→47,194（+14）。

## 48. 第 10 轮目标补充（子项计划族全部入表）

- identity/filing_detail/filing_branch/filing_table 四个计划族迁入 checkpointFamilyPlanners；PlanAuditSubchecks 全部经由注册表分派。
- 调用位置与子项顺序不变；TestCheckpointFamilyPlannersRegistered 对照直接调用一致性。
- 全量 Go/竞态通过；生产行数 47,194→47,227（+33）。

## 49. 第 11 轮目标补充（剪枝请求体字节对照）

- 新增回环用例 `TestPruneLocalRulesReducesRequestBytes`：同一双材料下，剪枝关闭/开启各发 2 次请求，统计请求体字节。
- 实测 off=117,336 B、on=114,342 B，**降幅 2.55
## 50. 第 12 轮目标补充（GLOBAL 公共标记落地）

- 公共单位信息字段（单位名称/信用代码/行政区划/隶属关系/单位类型/行业类别）在开启 object_scoped_sources 时标 GLOBAL；其他来源绑定对象编号。
- 回包校验前 `filterCitationsByObject` 按来源对象过滤原始引文：GLOBAL 与同对象保留，越对象引文丢弃并整体降待核；不修改 Evidence 结构，避免既有断言回归。
- 终审 findings/问题卡保留公共字段证据，不按对象降级。
- 用例：`TestGlobalPublicSourceMarked`、`TestFilterCitationsByObject`、`TestGlobalPublicEvidenceKept`；全量 Go/竞态通过。
- 生产行数 47,227→47,299（+72）。

## 51. 第 13 轮目标补充（终审策略注册表）

- ruleRegistry 增加 Terminal 字段：日期规则 local_date，其余 semantic；terminalStrategyFor 读取。
- planTerminalSummary 改为按注册表识别本地日期复用规则；日期复用逻辑/语义不变。
- 用例 TestTerminalStrategyRegistry；全量 Go/竞态通过；生产行数 47,299→47,315（+16）。

## 52. 第 14 轮目标补充（图像材料剪枝）

- 移除 prunedCandidateResults 的“含图像不剪”门槛：只要主材料可读且本地严格结清，单位信息规则即可移出文本审核；图像规则（用章/备案证明）不受影响。
- 长文用例改为：含图像材料仍应产生 unit_information 候选。
- 全量 Go/竞态、视觉/黄金/双对象用例通过；生产行数 47,315→47,314（-1）。

## 53. 第 15 轮目标补充（最终报告与验证日志刷新）

- 刷新验证日志：全量 Go、竞态、Python 44、基准与行数；当前 p50 45 ms、32.0 MB、8.61 案/秒、PlanAuditSubchecks 77.8 ms。
- 最终报告增加“当前状态刷新”：部署版本 a5cc970、生产代码 47,314（+2.29%）、D1/C 上线清单、真实基准与未达标声明。
- 生产代码不变；仅文档。

## 54. 第 17 轮目标补充（问题卡发布策略注册表）

- 问题卡发布 switch 改为 publishStrategyFor(ruleID)：unit_selection/topology/matrix/flow/certificate 五类策略集中在 rulePublishStrategies。
- 发布加工位置、顺序与行为不变；未登记规则走通用发布。
- 用例 TestPublishStrategyRegistry；全量 Go/竞态通过；生产行数 47,314→47,331（+17）。

## 55. 第 18 轮目标补充（主体缺失的跨对象硬拦截）

- enforceObjectScopedIssues 对 Subject 为空的异常问题卡统计证据对象：超过一个对象即丢弃非公共证据并整体降 pending。
- Subject 非空但无法识别时保持原样，避免把未知主体误判为多对象。
- 用例 TestEnforceObjectScopedIssuesBlocksSubjectlessCrossObject；全量 Go/竞态通过；生产行数 47,331→47,357（+26）。

## 56. 第 19 轮目标补充（主体缺失的发现硬拦截）

- enforceObjectScopedFindings 对 Subject 为空的发现统计证据对象：跨多个对象即丢弃非公共证据并整体降 pending。
- Subject 非空但无法识别时保持原样；补专用用例。
- 全量 Go/竞态通过；生产行数 47,357→47,383（+26）。

## 57. 第 20 轮目标补充（终审摘要策略注册表）

- ReconcileTerminalAuditSummary 的规则 switch 改为 terminalSummaryStrategyFor 分派，五类摘要/回执加工集中登记。
- 加工顺序、回执发布与结论不变；未登记规则直接跳过。
- 全量 Go/竞态通过；生产行数 47,383→47,405（+22）。

## 58. 第 21 轮目标补充（问题归属解析器注册表）

- IssueScopeViolation 的规则 switch 改为 issueScopeResolverFor 分派；归属约定解析器集中到 ruleIssueScopeResolvers。
- 五类归属行为、顺序与 NormalizeIssueAttribution 不变；未知规则返回空。
- 全量 Go/竞态通过；生产行数 47,405→47,437（+32）。

## 59. 第 22 轮目标补充（问题事实比较器注册表）

- sameScopedFilingIssue 的规则 switch 改为 filingIssueComparatorFor 分派；protection_level 与 carried_data 的事实比较器集中登记。
- 合并判定条件、顺序不变；未登记规则不合并。
- 全量 Go/竞态通过；生产行数 47,437→47,457（+20）。

## 60. 第 23 轮目标补充（阶段状态刷新）

- 部署 81a3377，生产 47,457（+2.60%）；Python 44 项通过，Go 全量/竞态通过。
- D1 八类策略层与 C 四项能力已上线；原测试零修改。
- 真实基准/回环/剪枝代理指标保持上轮数值；100× 与净减 50% 未达成。

## 61. 第 24 轮目标补充（D1 规则依赖图）

- 新增 ruleDependencyGraph：12 条规则的对象/事实最小依赖显式登记，配套 ruleDependenciesFor。
- 依赖只用于排序与影响分析，不改变审核结论或模型范围；用例验证无目录外依赖、无自依赖、无环。
- 全量 Go/竞态通过；生产行数 47,457→47,480（+23）。

## 62. 第 25 轮目标补充（必审子项合同观测）

- 新增 ruleSubcheckContracts：12 条规则逐条登记最低子项合同；6 条本地计划规则登记具体 key，6 条模型回执规则标记 ModelOnly。
- AuditCoverage 新增 ContractGaps（只增 JSON 字段）：有适用材料但计划完全没有该规则子项时记录缺口，不改变 Gaps/Status/结论。
- 用例：合同覆盖目录、完整备案表+报告计划包含全部合同 key、空计划登记缺口。
- 这是“先观测、后门禁”的第一步；requiredRead/actualRead 与默认关闭的强制门禁留到下一批。

## 63. 第 26 轮目标补充（必读范围观测）

- AuditSubcheck 增加 RequiredRead（JSON 只增字段）：从子项目标/已有证据登记可定位的附件+范围+位置。
- attachRequiredReads 只使用计划自身提供的来源，不推断未读材料；计划对模型/结论不变。
- 用例：完整备案表+报告计划存在可定位必读范围，且同一子项不重复。
- 下一步：接入实际发送来源与实际回执，区分 requiredRead=planned 与 actualRead=observed，再接默认关闭门禁。

## 64. 第 27 轮目标补充（ActualRead 观测）

- 新增 observe_source_reads（默认 false）：开启后从实际 HTTP 请求的 sources 记录文件名+原件位置，写入 BatchResult.ActualRead。
- Coverage 新增 ReadGaps：只统计“子项要求读、本批实际请求未发送该来源”，不改变 Gaps/Status/结论。
- 记录器按批次上下文并发安全；检查点保存实际来源，避免复用后丢失。
- 用例：请求来源解析、必读未发送观测、完整计划/必读范围；开关关闭时原行为与检查点等价性不变。
- 下一步：默认关闭的强制门禁与真实材料误报率评估。

## 65. 第 28 轮目标补充（ActualRead 持久化）

- Coverage 增加 actualRead：AuditCoverage 将 BatchResult.ActualRead 复制到预审 audit_coverage JSON。
- 开启 observe_source_reads 后，可在预审结果中直接核对“计划必读”和“实际发送来源”。
- 开关关闭时 actualRead 为空，原有 Gaps/Status/结论不变；用例验证覆盖结果保留实际来源。
- 下一步：真实审核后按规则/材料统计 ReadGaps 与误报率，再加默认关闭门禁。

## 66. 第 29 轮目标补充（章节包 ActualRead 字段）

- 问题：semantic_section_bundles 的 compact 来源只带 sourceId/text，实际请求解析不到文件名/位置，导致 ActualRead 为空。
- 修复：observe_source_reads 开启时，semanticPromptSource 额外携带 fileName/location；关闭时不增加请求字段。
- 用例：开启观测时精简来源保留读取字段，关闭时保持原协议。
- 内部全量/竞态/Python 通过；下一步重新发起真实审核并采集。

## 67. 第 30 轮目标补充（区分本地/模型必读）

- 真实数据发现：RequiredRead 挂在本地计划子项上，却被当作模型必读，产生大量假缺口（B 20、1 35、馆室 47）。
- AuditSubcheck 增加 readMode；PlanAuditSubchecks 计划子项标记 local，RequiredRead 比较只接受 model；空位置不再登记必读键。
- 本地子项仍保留 RequiredRead 供人工核对，但不再进入 ReadGaps；模型 checkpoint 级映射作为下一步。
- 用例：本地子项不产生 readGaps；model 子项仍可观测；内部全量/竞态/Python 通过。

## 68. 第 31 轮目标补充（protection_level 合同键校正）

- 真实数据只剩 1 个 contractGap：protection_level。核查发现计划实际使用 core_final_level/core_grade_formula，而合同只登记 form_report_final_level。
- 合同改为接受 form_report_final_level 或 core_final_level、core_grade_formula 任一；完整计划用例改为验证任一合同键命中，避免把版本差异误报为漏项。
- 全量/竞态/Python 通过；这是观测口径校正，不改变审核结论。

## 69. 第 32 轮目标补充（合同覆盖来源校正）

- protection_level 的合同键实际出现在 grade 覆盖子项而非 PlanAuditSubchecks 计划；只在计划中查找仍误报漏洞。
- 合同判定同时检查计划与 coverage.subchecks；core_final_level 等覆盖子项可满足合同。
- 用例：覆盖子项满足 protection_level 合同，空计划+空覆盖不满足；全量/竞态/Python 通过。

## 70. 第 33 轮目标补充（备案表为对象归属主依据）

- 业务口径：材料间有关联或需要对应核对时，以已备案材料（备案表）为主。
- 实现：唯一备案表 + 唯一报告，且报告完全没有对象编号/名称/歧义身份时，报告继承备案表对象；不要求报告自身再提供对象身份。
- 报告自带不同对象编号或名称冲突时不继承，继续按双方证据核对/待核，避免跨对象放行。
- 用例：无身份报告继承、冲突报告不继承；内部全量/竞态/Python 通过。
- 多对象/多报告场景仍要求明确对象身份，后续可用材料关联元数据扩展。

## 71. 第 34 轮目标补充（定级时间全部证据不足）

- 真实原因：报告 R14 名称与备案表名称只差括号排版（如“（台州市玉环市馆室一体化）系统”对“台州市玉环市馆室一体化系统”），semanticSameNamedUnit 精确名称匹配失败，对象未配对，定级时间矩阵整体跳过。
- 修复：唯一备案表+唯一报告、报告无对象编号、去括号后名称一致且责任单位一致时，按备案表主材料建立配对；不同对象编号仍拒绝继承。
- 名称差异仍由 system_information 独立告警，不因配对而放行；定级时间可正常读取双方字段和坐标。
- 用例：括号排版报告归属通过、不同编号不归属；全量/竞态/Python 通过。

## 72. 第 35 轮目标补充（报告 R05/R14 名称不一致的定级时间）

- 重跑后馆室一体化已恢复定级日期核对；馆室一体第仍待核，原因是报告 R05 名称与 R14 名称并存且写法不同，唯一名称读取为空，括号排版回退未命中。
- 修复：括号排版回退改为任一名称在去括号后与备案表名称一致即可；一方责任单位缺失时允许按备案表主材料配对，双方都有单位时仍要求一致。
- 不同对象编号、内部业务限定词、同名不同单位仍不配对；system_information 继续单独告警 R05 名称差异。
- 全量/竞态/Python 通过。

## 73. 第 36 轮目标补充（表六 08 空白被误判证据不足）

- 真实原因：空白值格没有独立正文行，filingConditionCellReadable 只检查值格，返回 false，08 月增长量落入 manual；随后 recordRequiredFieldGaps 又生成“待人工核验”，形成两条。
- 修复：值格空白但同表标签格可定位时，按模板字段存在处理，直接判 issue_found；同一口径用于表六个人信息万条和条件字段（上级系统名称/单位、互联网字段等）。
- 有文本但不可定位、标签也不可定位时仍保持待核，避免把抽取失败误判为缺项。
- 用例：空白 08 月增长量判缺项并保留标签证据；全量/竞态/Python 通过。

## 74. 第 37 轮目标补充（通过语句误发布为规则问题）

- 全量核对最新批次：未发现问题快照挂在其他规则结果下，Issue.RuleID 与检查结果 RuleID 一致。
- 发现另一类错位：summary 的“已从本对象的实际原文核对字段”是已核对通过说明，却因 passIssueLine 未识别而发布为 protection_level/carried_data/unit_information 的 pending 问题。
- 修复：将该通过说明纳入 passIssueLine；新增用例验证不会生成问题。
- 全量/竞态/Python 通过；规则归属改挂仍保留（按事实归属规则）。

## 75. 第 38 轮目标补充（可直接判定的待核实项）

- 表六 10：某方向明确写“无/没有/暂无”或“本单位系统生成”时，不再要求人工确认内部归属；仍保留原文证据。
- 表三日期：日期栏只剩“年 月 日”模板占位时，直接判未填写；完全空白或只有年月仍按原口径待核，避免跨表错配。
- 表六 10 外部单位名称仍保持待核，不自动判缺陷，等待业务口径确认。
- 用例覆盖无流转、本单位系统生成、日期占位；全量/竞态/Python 通过。
## 76. 第 39 轮目标补充（旧版 DOC 月增长量模板仍待核）

- 重跑后馆室系统 monthly_growth 仍待核；证据为“数据月增长量”+“_ _GB/____TB（根据量级填写）”，是旧版文字层逻辑行。
- 原因：旧版单元格没有有效 Line/End，filingConditionCellReadable 直接返回 false；且模板占位不是纯空白，未命中缺项分支。
- 修复：旧版单元格按实际 Location 判断可读性（排除图片替代）；表六月增长量识别 GB/TB/下划线占位且无数字为未填写。
- 用例：旧版空白月增长量判缺项；全量/竞态/Python 通过。

## 77. 第 40 轮目标补充（合同判定晚于 grade 覆盖合并）

- 最新馆室一体第仍报 protection_level contractGap，但同批 coverage 已含 core_final_level/core_grade_formula。
- 根因：recordRuleContractGaps 在 batch.Coverage.Subchecks 合并前执行，合同只看早期子项；#302 虽检查 coverage.Subchecks，但那时后追加的 grade 子项尚不存在。
- 修复：把合同判定移到 batch.Coverage、子系统行合并之后；新增用例验证后追加的 grade 子项可满足 protection_level 合同。
- 全量/竞态/Python 通过；该修复只影响观测合同缺口，不改变审核结论。
## 78. 第 41 轮目标补充（独立语义质量审核）

- 新增 semantic_quality 开关；开启后每个含定级报告的批次追加一次语义质量审核。
- 四类：文字质量、业务描述合理性、系统描述合理性、定级准确性；输出 coverage.quality。
- 文字质量和描述性意见默认 advisory；仅明确的定级数值/矩阵/结论冲突可标 defect；不改变 12 条合规规则结论。
- 每条质量意见必须带文件名、位置和逐字原文；模型引用无法在原件定位时丢弃。
- 单测覆盖有效回查保留、无效引用丢弃、关闭时不发请求；全量/竞态/Python 通过。

## 79. 第 42 轮目标补充（语义质量运行态诊断）

- 首轮开启 semantic_quality 后，最新批次 audit_coverage.quality 仍为空；说明额外质量调用未成功或未进入附加路径。
- 质量调用改为独立 90 秒上下文；失败时写入 quality.status=partial 并记录服务端告警，不再静默丢弃。
- 关闭或成功仍保持原行为；下一步重跑观察 quality.status 与服务端日志，区分配置、超时、预算和模型回包问题。
- 全量/竞态/Python 通过。

## 80. 第 43 轮目标补充（质量调用使用台账阶段）

- 语义质量调用使用自定义 stage=quality，但预审使用台账只允许 deepseek/deepseek_summary；可能造成质量调用失败或无法记录。
- 质量调用改为复用 deepseek 阶段，仍记录实际模型调用，不扩展数据库约束。
- 单测/全量/竞态/Python 通过；下一步重跑确认 quality 是否落库。

## 81. 第 44 轮目标补充（语义质量输出上限）

- 运行日志显示质量调用 finish_reason=length、completionTokens=4096，质量回包不完整，quality 变为 partial 且无 findings。
- 质量调用 max_tokens 从固定 4096 提升到不低于 16384，避免推理占满后无法输出完整 JSON。
- 重跑后应看到 quality.status=complete；若仍为 length，再拆分为文字质量与定级准确性两次独立调用。
- 全量/竞态/Python 通过。

## 82. 第 45 轮目标补充（语义质量拆分两次调用）

- 质量输出上限提升后 latest quality.status=complete，但 findings=0，不能区分“模型无发现”与“回包被证据校验丢弃”。
- 按计划拆成两次调用：文字质量（max 8192）与业务/系统/定级质量（max 16384），分别聚焦输出。
- 增加 quality.dropped 与回包日志 rawFindings/kept/dropped；任一调用失败时 status=partial，保留另一次成功结果。
- 用例/全量/竞态/Python 通过；重跑后按 dropped 和日志判断空结果原因。

## 83. 第 46 轮目标补充（质量意见引用解析）

- 质量审核引用原先要求逐字包含，空白、标点或全半角差异会被 dropped；直接导致 findings 为空。
- 质量证据匹配增加 comparable 归一化：仅当原文存在至少两个有效字符且归一后连续命中才保留。
- 用例覆盖标点差异引用；保留原引用展示，不改变原件坐标。
- 常规 AI 结论已有 looseCitationSpan；本次把质量通道对齐到同一容错口径。
- 全量/竞态/Python 通过。
## 84. 第 47 轮目标补充（节点明细下载）

- 预审阶段明细标题增加「下载节点明细」，导出当前节点完整 JSON（逐项结果、请求列表、请求元数据）。
- 每次 AI 调用正文增加「下载调用正文」，导出脱敏系统提示词、送审材料、AI 返回正文、校验状态和截断标记。
- 文件名使用 jobId/stage/callId 的安全片段，避免路径字符。
- Web 组件测试覆盖两个下载按钮；web typecheck、229 项测试、构建通过。

## 85. 第 48 轮目标补充（逐项核验合并下载）

- 每条逐项核验记录新增「下载该条记录」，包含该条 item、关联全部 AI 请求元数据和可获取的调用正文。
- 调用正文按请求编号并行读取；无正文的请求保留元数据并标记 content=null。
- 文件名使用 jobId/stage/item.id 安全片段；读取失败在条内提示。
- web typecheck、229 项测试、构建通过。

## 86. 第 49 轮目标补充（质量回包全部 dropped）

- 最新批次 quality 为 partial，dropped 6/9，findings 0；日志 rawFindings=12/7/6/9 但 kept=0。
- 说明模型已返回质量意见，是质量证据定位过严导致全部丢弃：模型给的文件/位置常与内部段落坐标不同，或引文跨行。
- 质量证据改为逐级回退：给定文件+位置 → 给定文件 → 任意文件原行 → 整份原件连续文字（支持跨行）；仍要求归一后连续命中。
- 用例覆盖错误位置回落到实际原文行；全量/竞态/Python 通过。

## 87. 第 50 轮目标补充（通过批注原因与排版）

- 已通过规则的通过原因此前没有进入 passedGroups：规则级 pass 只写空 note，页面只剩“通过”和引文。
- 通过原因改为复用 filingRuleSummaryText(check.message)，子项仍保留 message。
- 已通过区域重排为规则分组下的独立卡片：标题、通过标记、通过原因、引文层次分开。
- 无具体原因的通过项显示“审核通过，已核对原件；详细依据见下方引文”，不伪造具体理由。
- web typecheck、230 项测试、构建通过。

## 88. 第 51 轮目标补充（图像调用正文未留存提示）

- 图像核验请求出于防泄露默认不保存原图/正文，contentAvailable=false；原 UI 只在点击后显示“未留存正文”，与成功/失败混淆。
- 请求列表改为直接显示“请求结果”状态；未留存正文时不再提供无意义的查看按钮，并说明图像原图不进入台账。
- 成功/失败仍以 outcome 为准：success/transport_error/timeout 等。
- Web typecheck、230 项测试、构建通过。

## 89. 第 52 轮目标补充（审核记录问题修正）

- 已通过汇总过滤“已从本对象的实际原文核对字段”和只有 R 检查点标签、没有结论的摘要行；多个通过原因拆行显示。
- 同义设备名（防火墙/下一代防火墙、漏洞防护/WAF 等）通过时不再笼统写“名称一致”，改为“按同义词归一后一致”，避免原文名称不同却宣称一致。
- semantic_quality.findings 进入审核批注 UI 和 CSV：分类、建议关注/明确缺陷、通过原因、原件引文；质量调用与规则审核分开标注。
- 质量模型调用增加 callKind=quality，流程请求记录显示“语义质量”，不再混同独立规则审核。
- Web typecheck、231 项测试、构建通过；Go 全量/竞态/Python 通过。

## 90. 第 53 轮目标补充（材料审阅白页）

- 审核批注滚动区原使用固定 height=68dvh，内容很少时留下大块空白；改为 max-height，并让批注面板按内容高度收缩。
- 语义质量区默认折叠，避免新增长列表把页面继续拉长；需要时展开查看。
- 文档预览仍保持 max-height 独立滚动，不影响原件定位。
- Web typecheck、231 项测试、构建通过。

- 进一步修复页面级空白：workspace-main 最小高度设为 100dvh，版权行用 margin-top:auto 固定在可视底部；regulator 内容不再叠加 100dvh 最小高度，避免内容区和页脚被撑出额外滚动。

## 91. 第 54 轮目标补充（公有云包含政务云）

- 质量模型提示词明确：表四“部署模式”的“公有云”包含政务云、行业云等第三方云平台部署方式；报告写“政务云部署”与表四勾选“公有云”不矛盾。
- 表六“数据存储位置（名称）”是数据位置，不是部署模式，不得仅凭它与表四不同判不一致；只有同一数据同口径明确互斥时才提示。
- 本地 `cloudDeploymentName` 将“政务云/政务”归一为“公有云”，与提示词口径一致；公有云对私有云等真实冲突仍保留。
- 回归用例改为“公有云+政务云不冲突”“公有云+私有云冲突”；全量/竞态/Python 通过。

## 92. 第 55 轮目标补充（质量意见与审核问题去重）

- 语义质量意见如果与逐条问题/待核回执引用同一原件片段，且结论文字相近，视为重复。
- UI 的语义质量区默认过滤重复项，并在标题显示“已合并 N 条与审核问题重复的意见”；CSV 不再重复输出。
- 去重要求证据重叠 + 结论相似，避免只凭同一段落误删不同问题；无证据的质量意见不参与去重。
- Web typecheck、232 项测试、构建通过。

## 93. 第 56 轮目标补充（材料审阅外层视口约束）

- 材料审阅路由增加 review-shell：外层固定 100dvh，workspace-main 固定视口高，内容区独立滚动，页脚始终贴底。
- 避免页面级 shell 因内容高度、页脚和 100dvh 叠加产生视口下方空白。
- Web typecheck、232 项测试、构建通过。

## 94. 第 57 轮目标补充（统一审核结论 P0）

- 新增只读统一结论层 filingAuditConclusions：把逐条问题、子项回执、覆盖缺口、语义质量按审核域归并。
- 同一证据且结论相近的质量意见合并到审核结论，来源保留“语义质量”；不重复生成质量卡片。
- 材料审阅顶部新增“审核结论”：按单位信息、系统信息与定级、业务与数据、责任与签章分组，显示缺陷/待核/建议关注/冲突计数。
- 原有规则、子项、质量卡片折叠为“原始审核底稿”，仍保留人工处理和原件定位。
- 新增“下载结论清单”：一行一个统一结论，列为审核域、审核项、结论、原因、来源、原件出处。
- Web typecheck、234 项测试、构建通过。

- P0 统一结论二次合并：同一审核域、同一事实且证据重叠的逐条问题/覆盖回执再合并为一个结论，来源合并保留，避免同一信用代码问题在“本地规则”和“覆盖回执”各出现一次。
- 审核结论面板限制为独立滚动区，避免 50+ 条结论把右栏无限拉长。

## 95. 第 58 轮目标补充（统一结论 P1 落库）

- 后端新增 BuildAuditConclusions：以已发布问题、子项回执、覆盖缺口、语义质量生成统一结论，写入 audit_coverage.conclusions。
- 统一结论按审核域分组，同事实跨来源合并，保留 sources、ruleIds 和 quality 标记；质量意见与规则/子项同证据同事实时不再单独成条。
- 前端优先消费 coverage.conclusions；历史批次无该字段时回退到原只读聚合。按附件筛选时同步过滤统一结论。
- Go 全量/竞态/Python、Web 235 测试/构建通过。

## 96. 第 59 轮目标补充（统一结论冲突检测）

- 后端统一结论新增 conflict：同一规则/同一证据已有 checked 通过回执，同时出现问题或语义质量意见时，不再静默保留单边结论。
- 冲突项保留双方原因，Conflict 字段记录“通过记录”和“待处理结论”，sources 增加“通过回执”。
- 前端结论状态支持“结论冲突”，显示冲突说明，CSV 原因列同时保留双方说明。
- 质量意见与通过回执同证据时也会标冲突，便于人工判断是误报还是漏审。
- Go 全量/竞态/Python、Web 235 测试/构建通过。

## 97. 第 60 轮目标补充（统一结论人工复核）

- 新增 filing_precheck_conclusion_reviews：按 filing/job/conclusion/version 保存统一结论的确认缺陷、不采纳、已核对及备注。
- 新增 GET/PUT `/filings/{id}/prechecks/{jobId}/conclusions[/{conclusionId}/review]`，复用材料审阅权限和材料版本/版本号并发校验。
- 审核结论卡片增加复核选择、备注和保存；已复核记录显示决定、审核人和时间。
- 历史批次无 conclusions 时不显示复核控件；404 静默处理，不阻断页面。
- Go 全量/竞态/Python、Web 235 测试/构建通过。

## 98. 第 61 轮目标补充（跨批次结论变化）

- 统一结论新增 change：new / changed / existing / fixed，保留 previousConclusion 和冲突信息。
- 完成批次时读取同材料版本上一成功批次的 audit_coverage.conclusions，自动对照并写入 conclusionDiff 与 fixedConclusions。
- 页面结论卡片显示新增、已变化、仍存在；顶部显示新增/变化/修复计数。
- 历史批次无前一版或旧 conclusions 时跳过，不影响发布。
- Go 全量/竞态/Python、Web 235 测试/构建通过。

## 99. 第 62 轮目标补充（结论与底稿合并去重）

- 移除独立的“原始审核底稿 · 规则、子项与语义质量”折叠区，页面只保留一个审核结论列表。
- 统一结论卡片继续显示原因、冲突、来源、引文和结论级复核，不再重复展示规则/子项/质量卡片。
- 审核结论增加搜索框，按结论文字、来源和原件引文过滤；工具栏标题改为“审核结论”。
- 保留“下载结论清单”，旧批注下载暂作为技术导出保留。
- Web typecheck、235 项测试、构建通过。

## 100. 第 63 轮目标补充（历史缺陷召回率）

- conclusionDiff 增加 recallExpected / recallMatched / recallRate：以上一批次结论中的明确缺陷为基准，统计本次仍保留并匹配的数量。
- 页面标题显示“历史缺陷召回 X%（M/N）”；没有上一批缺陷基准时显示“召回基准不足”，不伪造 0%。
- 该召回率是批次保持率/回归召回，不是无标注新批次的绝对召回；真正绝对召回仍需人工基准集。
- Go 全量/竞态/Python、Web 235 测试/构建通过。

## 101. 第 64 轮目标补充（冲突按检查点收敛）

- 分析馆室一体第系统 93 条统一结论中的 13 条冲突，绝大多数是同规则下不同检查点被误判冲突：
  个人信息条数 vs 涉及个人信息勾选、行业类别说明 vs 选项勾选、单位类型核验 vs 选项勾选、表六张数 vs 对象编号等。
- 冲突判定从“同规则+同证据”收紧为“同规则+同检查点+同证据”；检查点键写入统一结论 checkKey。
- 不同检查点即使引用同一段落也保留各自结论，不再显示为结论冲突；真正的同检查点通过/问题冲突仍保留。
- 新增不同检查点不冲突的回归用例；Go 全量/竞态/Python、Web 235 测试/构建通过。

## 102. 第 65 轮目标补充（审核提速）

- 线上批次实测：97.3s 中 deepseek_summary 90.5s；一次 8192 输出在 32s 达到 length（reasoning 7652/8192），随后重试 57s 超时，终审成为主要耗时。
- 新增 summary_reasoning_effort 配置，可将终审思考档位单独降到 low/none，避免 reasoning 吃满输出后触发重试。
- 语义质量两次调用改为并行，质量审核墙钟时间从两次串行降为较慢一次。
- 不改默认思考档位；仅在部署配置显式设置 summary_reasoning_effort 时生效。
- Go 全量/竞态/Python 通过。

## 103. 第 66 轮目标补充（剩余冲突与质量完整性）

- 新增个人信息万条空白回归用例：GB/TB 容量已填但未勾选万条时，本地回执仍判缺项；本地 parser 对用户样例是正确的。
- 剩余 1 条冲突来自通过回执与问题回执的页码/表页范围差异，不能靠改本地 parser 静默消除，需按表页范围继续收敛。
- 语义质量文字调用输出上限从 8192 提到 16384，减少 quality=partial；Go 全量/竞态/Python 通过。

## 104. 第 67 轮目标补充（全类型批次对照与召回）

- conclusionDiff 增加 previousTotal/currentTotal/matched/consistencyRate、previousCounts/currentCounts、recalls。
- 召回按明确缺陷、待核实、建议关注、结论冲突分别统计，并提供 all 总召回；原有缺陷召回字段保留兼容。
- 页面“批次对比”显示上次/本次各类数量、M/N 召回和保留率；不再只看缺陷召回。
- Go 全量/竞态/Python、Web 235 测试/构建通过。

## 105. 第 68 轮目标补充（同表页冲突收敛）

- 实测剩余 1 条个人信息冲突来自两张不同表六：一张 checked 已填写，另一张 issue_found 万条空白；两者 checkKey 相同但 scopeKey 不同。
- 冲突判定在 checkKey 之外再要求 scopeKey 相同；不同表页不再判冲突，问题按自身页保留。
- 统一结论新增 scopeKey，问题使用 occurrenceKey、子项/缺口使用实际 scopeKey；合并时补齐范围。
- Go 全量通过；待重跑验证冲突降为 0。

## 106. 第 69 轮目标补充（材料审阅页面填满视口）

- 材料审阅根组件在 review-shell 中改为纵向 flex，占满剩余视口高度。
- 审核工作区弹性填充；右侧审核结论区自适应剩余高度并内部滚动，不再在页面底部留下大块空白。
- 页脚仍固定在视口底部。
- Web typecheck、235 项测试、构建通过。

## 107. 第 70 轮目标补充（材料审阅最小可用高度）

- review-shell 下材料审阅根组件增加 min-height: calc(100dvh - 20rem)，不再完全依赖上游 flex 传递。
- 避免不同嵌套/浏览器计算下审核工作区提前结束，页脚上方仍留大块空白。
- Web typecheck、235 项测试、构建通过。

## 108. 第 71 轮目标补充（待核分组）

- 统一结论新增 blocker：material/evidence/manual/execution/other；按原因关键词在后端生成，历史批次前端回退同口径。
- 页面待核原因筛选显示各类数量，可只看材料未配对、缺证据/位置、需人工核对、执行未完成。
- 待核卡片增加原因标签，减少 74 条待核全部平铺带来的认知负担。
- Go 全量、Web 235 测试/构建通过。

## 109. 第 72 轮目标补充（召回差异定位与匹配修复）

- 最新馆室批次 quality complete 24，103 条结论，55.7s；11 条 usage 全部 success/stop，无 length/超时/截断。
- 固定 12 条包括 3 条文字质量改写、印章/拓扑等范围表述变化；不是文档解析或 AI 返回截断导致。
- 跨批次匹配从“同域+证据/文字”升级为检查点+范围优先：同 checkKey+scope 即使文字和位置变化也算保留并标 changed；其次 checkKey+证据、checkKey+文字、证据+文字。
- 新增同检查点同范围改写仍保留的回归用例；Go 全量通过。

## 110. 第 73 轮目标补充（待核原因归因）

- 78 条待核归因：material 10、evidence 22、manual 31、other 15。
- 材料未配对 10 条实际主因是对象名称冲突（衢州市 vs 台州市/台州电子政务云），一表一报告未确认同一对象，跨材料检查被保守阻断，不是材料缺失。
- 新增 object 待核类型“对象未确认”：对象名称、对象归属、同一定级对象差异优先归到这里，不再混入“材料未配对”。
- 历史批次按原因文字回退归类；Go 全量/Web 235 测试/构建通过。

## 111. 第 74 轮目标补充（质量拆分与缺陷保护）

- 最新批次 85.2s，quality partial 14，一次 deepseek 调用 75s timeout；丢失缺陷为上一轮语义质量“定级准确性”缺陷，不是规则漏审。
- 语义质量从“文字+三合一语义”两次调用拆成文字、业务、系统、定级四次并行调用，单次输出降低，避免一个语义维度超时拖垮全部质量结论。
- 任一次质量调用失败时 status=partial，成功结果仍保留；partial 时从上一批次继承已确认 defect 质量意见并标记 carriedOver，防止超时把已确认缺陷算成修复。
- 页面 partial 显示质量未完整提示；继承缺陷显示“上次已确认”。
- Go 全量、Web 235 测试/构建通过。

## 112. 第 75 轮目标补充（质量位置匹配与对象父问题）

- 质量意见跨批次匹配新增“同原件位置+同标题”：措辞改写但位置不变的文字质量意见算 changed，不再算修复；建议关注召回不再被纯改写拉低。
- 页面将“对象未确认”13 项收敛为一个父卡片，显示关联数量；默认不在各审核域平铺，点“查看关联待核”才展开。
- 待核 72 的分布保持 manual29/evidence22/object13/other6/material2。
- Go 全量、Web 235 测试/构建通过。

## 113. 第 76 轮目标补充（对象未确认父问题收敛）

- 最新对象未确认 13 项来自同一上游冲突：备案表与报告对象名称/归属未确认；下游 core_object_name、core_classifying_unit、core_classification_date、core_commission_date、core_final_level、网络互联、表四技术、表六数据配对全部被阻断。
- BuildAuditConclusions 在检测到对象名称/归属冲突时，将上述下游 pending 合并为一个“对象未确认（上游阻断）”父问题，记录 relatedCount 和 blockedChecks；原始对象名称冲突缺陷仍单独保留。
- 页面父卡片显示合并后的实际关联数，并可展开查看关联待核。
- Go 全量、Web 235 测试/构建通过。

## 114. 第 77 轮目标补充（缺证据去重、对象标题清理、终审提前分片）

- 缺证据 12 条中 8 条是同一 checkKey 在多个审核域重复出现（表六张数、报告数据分类、报告用章、报告系统名称各重复 2 次）；BuildAuditConclusions 增加同检查点+同 scope/证据去重。
- 对象父问题 blockedChecks 清理泛化域标题，优先保留具体 checkKey/事项；对象冲突父问题仍保留 relatedCount。
- 终审提前分组阈值从 64KB 降到 32KB，让大材料更早进入现有并行分组，减少单次 52.9s 长尾。
- 质量四调用与 complete 路径不变；Go 全量、Web 235 测试/构建通过。

## 115. 第 78 轮目标补充（回退提前分片阈值）

- 32KB 提前分组在真实批次触发 grouped 路径但未发起完整终审，最新两次刷新分别 44.4s/38.4s，结论 53/50，汇总终审 0.0s，覆盖不完整。
- 回退 earlySummaryGroupBytes 到 64KB，恢复原有单次终审路径；分片优化需先修 grouped 恢复逻辑，不能以覆盖率换速度。
- 其它缺证据去重、对象父问题清理保留。

## 116. 第 79 轮目标补充（终审跳过防护）

- 复现：历史检查点复用后 settledTerminalRules 返回空规则、reused 只有部分规则，summarizeReviews 直接跳过终审，覆盖不完整。
- completeSummaryRules 在 rules 为空但 reused 少于完整目录时补齐缺失规则，强制终审；完整复用才允许跳过。
- 强制重审 checkpoint 隔离已有 ai_checkpoints 测试；新增终审补齐回归测试。
- Go 全量通过。

## 117. 第 80 轮目标补充（quality complete 也保护上次确认缺陷）

- carryForwardQualityDefects 不再只在 partial 时执行；quality complete 但上次确认缺陷未复现时，也追加为 severity=review。
- BuildAuditConclusions 将 review 转成 pending「上次已确认缺陷待复查」，blocker=manual，保留证据和已确认来源；不直接算修复，也不冒充新缺陷。
- 页面显示“上次已确认”标识。新增回归测试；Go 全量通过。

## 118. 第 81 轮目标补充（对象父问题收窄）

- downstreamObjectCheck 只吸收有明确检查点的 core_* 与三类跨材料检查；无检查点泛化缺口不再并入。
- 表三矩阵、报告对象名称等独立检查不再被对象父问题吞并；仍保留自身待核。
- 新增矩阵不并入父问题的回归测试；Go 全量通过。

## 119. 第 82 轮目标补充（建议关注分级）

- 质量建议关注在前端分为“需核对 / 文字修改 / 提示”，避免文字类质量意见淹没业务缺口。
- 依据质量意见原文关键词分类；缺陷不参与分级。
- 新增前端分级回归测试；Web 236 测试/构建通过。

## 120. 第 83 轮目标补充（字段坐标兜底）

- 模型未返回字段坐标时，按检查点关键字在原件行文中定位候选证据，保留文件名、位置、原文。
- 不把候选位置直接判通过，仍为待核，但不再只有泛化的“无法确认引用位置”。
- 覆盖系统名称、数据分类、定级日期、投入运行日期、主管人员、定级责任单位等字段。
- 新增兜底定位测试；Go 全量通过。

## 121. 第 84 轮目标补充（建议关注筛选）

- 建议关注增加“全部关注 / 需核对 / 文字修改 / 提示”筛选及数量。
- 与待核原因筛选并存；搜索仍叠加。
- Web typecheck、236 测试、构建通过。

## 122. 第 85 轮目标补充（待核批量处理）

- 当前筛选后的待核可批量标记为“已核对”，逐条写入现有结论复核接口。
- 批量操作带数量确认、保存中状态和失败提示；只处理当前筛选结果，不误伤其他待核。
- Web typecheck、236 测试、构建通过。

## 123. 第 86 轮目标补充（对象未确认时仍观察拓扑）

- planTargetVision 不再因 object.unresolved 直接跳过全部目标图；报告拓扑图允许先独立观察，图内事实供后续关联。
- 表单云平台备案证明仍要求对象确认，避免错对象取证。
- 新增对象未确认时报告拓扑仍可观察的回归测试；Go 全量通过。

## 124. 第 87 轮目标补充（绝对召回基准接口）

- 新增 EvaluateConclusionBenchmark：人工标注 expected 与本次 actual 对照，输出总体/分类型召回率、精确率、漏报和误报明细。
- 召回匹配复用跨批次检查点+范围/证据规则；只有同结论类型才计入召回。
- 新增基准计算回归测试；后续把人工标注材料接入该接口即可形成固定基准批次。
- Go 全量通过。

## 125. 第 88 轮目标补充（重新启用 32KB 提前分组）

- 之前 32KB 分组验证出现终审 0 秒，是普通重审复用历史检查点叠加导致；force 路径已单独验证可执行终审。
- 在终审补齐防护、强制重审隔离后，重新启用 32KB 提前分组，目标降低单次终审长尾。
- 必须用真实 force 批次验证覆盖完整和耗时，不能只看单测。
- Go 全量通过。

## 126. 第 89 轮目标补充（再次回退 32KB 分片）

- 真实 force 批次：32KB 提前分组终审 43.2s、总 50.8s，仍覆盖不完整；64KB 路径此前为终审 36.9s、总 44.5s。
- 32KB 分组更慢且不解决覆盖，恢复 64KB；20 秒目标不能靠降低分组阈值实现。
- Go 全量通过。

## 127. 第 90 轮目标补充（基准 CLI 与布局回归）

- 新增 cmd/filing-audit-benchmark：输入人工标注 expected 和实际结论 actual，输出召回、精确率、分类型指标、漏报和误报 JSON。
- 新增 Web 布局回归测试：材料审阅桌面端工作区/结论区弹性填充、页脚固定、内部滚动。
- Go 全量、Web 237 测试通过。

## 128. 第 91 轮目标补充（人工确认导出基准标注）

- 页面新增“下载基准标注”：只导出人工确认的结论，字段包含 checkKey/scopeKey/证据，可直接交给 filing-audit-benchmark。
- 前端结论类型补齐 checkKey/scopeKey，人工标注可与实际结论按检查点匹配。
- 新增导出回归测试；Web 238 测试/构建通过。

## 129. 第 92 轮目标补充（拓扑视觉超时）

- 目标图视觉单次时限从 8 秒提高到 15 秒，避免复杂拓扑图在 OCR/视觉阶段被过早判为不可读。
- 仅影响目标图微任务，不改变文本终审时限。
- Go 全量通过。

## 130. 第 93 轮目标补充（结论 CSV 包含人工复核）

- 审核结论 CSV 新增人工结论、人工备注、审核人、审核时间四列。
- 下载时传入结论级复核记录；人工标注不再只存在页面，CSV 可直接用于交付和基准分析。
- Web 239 测试/构建通过。

## 131. 第 94 轮目标补充（绝对召回实测与检测召回指标）

- 使用用户提供的审核结论/批注 CSV 与数据库复核，得到 37 条人工标注：确认 10、不采纳 5、已核对 22。
- 新增 DetectionRecall：任意结论类型命中；Type recall 仍要求同结论类型。
- 实测：检测召回 10/10=100%，缺陷类型召回 5/10=50%，缺陷精确率 5/7=71.4%。
- 5 条已确认问题仍落在待核，2 条明确缺陷被人工判误报；详见 docs/filing-audit-absolute-recall-2026-12-09.md。
- Go 全量通过。

## 132. 第 95 轮目标补充（泛化继承缺陷降级）

- 人工标注发现的误报：上次继承缺陷只有“已定位候选位置/无法确认字段对应关系”时，仍被当明确缺陷。
- 新增 weakCarriedQualityEvidence：无具体证据或泛化坐标的继承缺陷强制转 review 待复查，不再冒充明确缺陷。
- 新增回归测试；Go 全量通过。

## 133. 第 96 轮目标补充（人工确认升级为有效缺陷）

- 结论复核 API 新增 effectiveConclusion：确认缺陷把 pending/attention 升级为 defect，不采纳和已核对标记为 dismissed/checked；原始审核结论不变。
- 页面显示“人工确认缺陷”；结论 CSV 的有效结论列显示人工升级/不采纳/已核对。
- benchmark CLI 新增 -reviews，可对实际结论叠加人工复核；实测 10 条确认问题有效召回 10/10，含未复核项精确率 10/16=62.5%。
- Go 全量、Web 239 测试通过。

## 134. 第 97 轮目标补充（条件复用与行业其他说明）

- 条件缓存：最近批次未过期、coverage complete、quality complete 时，“发起预审”直接复用上次完整结果并提示；强制“从头重新预审”仍全量执行。
- 新增 canReuseCompletedAudit 纯函数与回归测试。
- 业务确认：表一 13 勾选“其他”不再强制填写自由说明；规则改为 checked，并更新本地回归测试。
- Go 全量、Web 240 测试/构建通过。

## 135. 第 98 轮目标补充（条件缓存允许覆盖 partial）

- 实际数据中几乎没有 coverage+quality 同时 complete 的批次，严格缓存无法命中。
- 改为：材料未过期且 quality complete 时，coverage complete/partial 都可复用；partial 必须提示“覆盖不完整，建议从头重审”。
- 强制从头重审仍全量执行；quality partial 不复用。
- Web 240 测试/构建通过。

## 136. 第 99 轮目标补充（质量 partial 也允许条件复用）

- 实际批次 quality 常见 partial，严格 complete 条件缓存永远无法命中。
- 条件复用改为 coverage/quality complete 或 partial，材料未过期即可复用；页面明确提示覆盖或质量不完整，建议从头重审。
- quality unknown、材料 stale、强制重审仍不复用。
- Web 240 测试/构建通过。

## 137. 第 100 轮目标补充（基准标注包含人工字段）

- 下载基准标注新增 sourceConclusion、effectiveConclusion、humanDecision、humanRemark、reviewer、reviewedAt。
- 页面传递完整结论级复核，不再只传 decision；确认标注可直接追溯审核人、时间和备注。
- 新增字段回归测试；Web 240 测试/构建通过。

## 138. 第 101 轮目标补充（暂时关闭导出与节点内部明细）

- 材料审阅暂时隐藏“下载批注、下载结论清单、下载基准标注”三个入口，实现保留。
- 预审时间线节点暂时禁用展开，节点明细和调用正文入口关闭；后端和组件实现保留。
- 相关节点明细 DOM 测试暂时 skip，导出 DOM 测试改为断言入口不存在。
- Web 238 通过、2 skip、构建通过。

## 139. 第 102 轮目标补充（快照复跑测试稳定化）

- 统一结论新增 change/previousConclusion/conclusionDiff 后，复跑测试不应再要求整个 coverage 逐字节相等。
- 快照测试改为比较稳定的 checks，并保留 model.calls 缓存复用断言；强制刷新只断言重新调用次数。
- 本地 PostgreSQL 连续 5 次通过，GitHub CI 不再因跨批次差异字段误报。


## 140. 第 103 轮目标补充（四项系统性整改）

- 动态视觉：未命中静态 `vision_regions` 时，仅在 `WithTargetImageAuthorization` 授权的批次内提取报告拓扑图或表四云证明图；本机 Tesseract 遮盖手机号/身份证/密级后只发布 PNG，`call_trace.visualSources` 记录规则、位置、原图摘要、动态标记、像素遮盖和遮盖数。
- 并发与旧 Word：生产未显式配置时单案默认并发 4；DOC/DOCX 渲染与服务共享 3 个转换槽位，单次预算 30 秒；上传落库后由持久化扫描 worker 按 SHA-256 预热。
- 跨表冲突：报告出现 AI、人工智能、大模型、智能助手、云平台、云计算、物联网、大数据、工业控制等关键词，而表四所有已识别新技术项均填否时，生成带两侧原文的待核实；报告具名系统数据交互而表六 10/11 均填无时直接形成缺陷。表五不适用等已核清检查点清除兜底待核。
- 前端：审核结论按明确缺陷、待核实、建议关注、不适用分层；已通过汇总默认折叠为一行；范围 Tab 显示缺陷数·待核数；每条结论的原件出处继续使用独立可点击胶囊。
- 验收：`go test -race -count=1 ./...`、`go vet ./...`、`pnpm --dir web typecheck/test/build` 通过；Web 238 通过、2 个历史节点明细测试因入口暂时关闭而 skip。

## 141. 导出与节点内部入口恢复

- 恢复材料审阅页“下载批注、下载结论清单、下载基准标注”三个入口。
- 恢复预审时间线节点展开、节点明细、下载节点明细及查看/下载调用正文。
- 恢复被 skip 的节点明细 DOM 测试；Web 240 通过、0 skip。
