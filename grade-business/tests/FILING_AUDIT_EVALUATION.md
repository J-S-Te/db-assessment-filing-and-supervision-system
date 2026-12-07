# 备案材料审核评测

自动预审和人工复核后的召回率分别计算。每个样本以脱敏编号关联审核前冻结的缺陷标注和对应材料版本的结果。分层由标注集决定，可给一份材料同时标记扫描件、长报告、跨材料冲突等场景。

## 采集实际业务结果

1. 使用经授权的脱敏业务样本建立独立标注集。包含无缺陷的正常备案，记录每处缺陷的规则、对象、字段、脱敏附件号和原件位置。ZIP 成员另外填写 `memberPath`。在运行模型前固定标注、材料版本和评测口径。
2. 对同一模型与规则版本运行预审。由有权限的人员从 `GET /api/v1/filings/{id}/prechecks/{jobId}/issues?offset=0` 开始读取同一批次，依次沿 `nextOffset` 取完。将响应原有字段和请求的 `offset` 一并放入 `issuePages`。脱敏时统一样本编号、附件编号和对象别名，删去无需评分的文件名原文、引文、意见正文和审核人信息。ZIP 证据保留脱敏的 `备案.zip / 成员路径` 格式。
3. 自动阶段使用问题的原有 `status`，排除人工补录。对照原件完成整案人工复核后，由评测负责人填写 `reviewComplete: true`，并保留每条问题的 `review.decision`。已经人工确认的内容缺陷计入最终阶段。覆盖缺口须标为 `checked`，它表示核查了范围。遗漏的实际缺陷通过人工补录形成独立问题。
4. 有多处证据时用 `issueAnchors` 按 `issueId` 指明评分方案约定的主证据，须匹配该问题已有的附件、位置和 ZIP 成员路径。已确认的人工补录若只记录了外层 ZIP，可以由评测人员对照该批次归档原件核验包内成员，再在同一附件和同一位置下补填 `memberPath` 和 `memberPathVerified: true`，并在评测记录中保留核验依据。缺少对象、字段或可确定证据的确认问题会进入 `unscorable`。

命令从本地文件读取数据，不请求业务接口。

```bash
python3 tests/filing_audit_eval.py gold.json observed.json > report.json
```

报告分别提供 `automated`、`endToEnd`、`byRule` 和有标签时的 `byStratum`。未完成采集的样本在 `missingCases`，其标注缺陷仍进入召回分母。没有任何闭合复核时，`endToEnd` 为空。阶段内有缺失样本或无法匹配的确认问题时，`scoringComplete` 为假。无法匹配确认问题时精确率置空。不同分层允许重叠。

## 子项覆盖与证据定位评测

在黄金样本的 `cases[].subchecks` 中加入事先标注的应审子项。每条填 `ruleId`、`key`、`scopeKey`，相同规则和子项键下的不同设备、材料或区域各用自己的范围键。标注时根据同份冻结材料确定预期范围，保留与审核回执相同的范围键或在两侧一致脱敏。需要评价原件定位的子项可另外标注非空 `evidence` 列表。

为观测样本从 `GET /api/v1/filings/{id}/prechecks/{jobId}` 采集同一批次、同一材料版本的 `coverage.subchecks`，放到 `cases[].coverage` 下，与该批次的问题分页或扁平缺陷记录一并评测。保留每条 `ruleId`、`key`、`scopeKey`、`status` 和完整证据列表。证据仅保留脱敏的 `attachmentId`、`location`、适用的 `scopeId`、`visualRegionId`、`wordAnchor` 和归档成员。ZIP 成员可用 `memberPath`，或保留脱敏后的 `外层.zip / 成员路径` 格式。Word 表格证据保留同份文件的 `paragraph`、`table`、`row`、`column`。评分不需要报告原文或证据引文。

- `subcheckCoverage` 以全部标注子项为分母。唯一且身份匹配的回执计入 `recorded`，其中 `checked` 和 `issue_found` 计入 `verified`。`not_applicable`、`insufficient_evidence` 和 `execution_failed` 在 `byStatus` 单独计数。缺失、重复和计划外回执各有明细。旧批次缺 `scopeKey` 的回执无法匹配新版应审子项。
- `evidenceExactMatch` 以标有证据的子项为分母。观察到的完整原件位置集合与标注一致才计一次匹配。证据顺序或同一位置的重复项不影响结果。原件、归档成员、合订范围、图像区域或 Word 坐标不符，缺少双边证据之一，或者多返回其他位置时，均计入 `mismatched`。缺失或重复的对应子项列入 `missingSubchecks`，仍计入证据评分分母。
- 历史标注无需新增字段。只有标注包含 `subchecks` 时报告才追加子项覆盖指标，只有标有原件证据时才追加证据精确匹配指标。原有自动审核及人工复核缺陷评分仍按自己的标注计算。

## 必传材料单独验收

必传缺件来自预审批次的 `findings`，逐条内容审核接口的 `issuePages` 范围是材料内容及覆盖缺口。验收必传缺件可复用原来的扁平 `automated`、`final` 输入。对确实不存在的附件采用固定虚拟定位。例如将规则 `classification_report.missing` 编码为 `ruleId`，以 `classification_report` 为 `field`，用 `@missing` 和 `必传材料清单` 作为 `attachmentId` 与 `location`，`subject` 使用样本相同的脱敏对象名。按同一口径转换标注和已确认结果，并将这个分项的指标单独报告。

## 三方案离线比较

使用同一份冻结标注比较原流程、分流、分流加兜底。先用相同的材料原件、
规则、模型版本和采集口径运行三种实现，再按前文导出每案结果。记录实现版本，
并固定评测环境、预算、并发、缓存初始状态和人工复核口径。涉及多种模型时，
用统一的版本标识记录整个冻结配置，包括预先约定可被兜底路径调用的模型。

```bash
python3 tests/filing_audit_eval.py gold.json original.json \
  --compare routing.json routing-with-fallback.json > comparison.json
```

标注和三份结果均须提供相同的 `metadata.datasetVersion`、`metadata.ruleVersion`、
`metadata.modelVersion`，使用非空字符串。可在各方案的 `metadata.implementationVersion`
记录实际实现或构建标识，随质量报告原样输出。以下为仅演示输入形状的合成标注。

```json
{
  "metadata": {
    "datasetVersion": "fixture-1",
    "ruleVersion": "rules-1",
    "modelVersion": "model-profile-1"
  },
  "cases": [
    {"id": "case-a", "materialRevision": 7, "defects": []}
  ]
}
```

三份结果都须完整覆盖相同样本编号，顺序可不同。黄金标注与扁平结果逐案填写
`materialRevision`。使用 `issuePages` 时以完整分页的版本为准，若同时填写案级版本，
二者须一致。保留采集到的失败或不可用回执及其正确版本，质量报告会标记缺失阶段，
并将该案保留在分母内。漏采样本及样本或版本不一致会使比较报错。

每份结果可在 `cases[].metrics` 记录下列实测量。各项接受非负整数、`null` 或省略。
确实观测为零时填写 `0`。例如一案有两项人工待核并实际调用三次模型，其中一次
送图，模型有一笔用量回执缺失，自动预审耗时 1500 毫秒时，填写如下。

```json
{
  "manualReviewItems": 2,
  "modelRequests": 3,
  "visualRequests": 1,
  "totalTokens": null,
  "wallClockMs": 1500
}
```

| 字段 | 采集口径 |
| --- | --- |
| `manualReviewItems` | 自动预审完成、人工处置前同一批次的 `recommendation.pendingIssueCount`，即面向人工的内容待核项数。已确认缺陷和独立覆盖缺口另见质量报告。历史版本也须按同一口径采集。 |
| `modelRequests` | 整案各阶段实际发出的模型请求数，包含重试和 OCR。确认回执记录完整时，可使用整案模型用量汇总的 `calls`。 |
| `visualRequests` | 模型请求中实际发送图像的请求次数，包含送图的视觉模型和 OCR。可核对逐次请求的 `call_trace.imageCount` 和调用类型，每次请求只计一次。 |
| `totalTokens` | 整案实际输入 Token 与完成 Token 之和，完成 Token 已包含推理 Token。仅在计量完整且汇总的 `usageUnknownCalls` 为 0 时使用 `inputTokens + completionTokens`。 |
| `wallClockMs` | 同一批次自动预审的 `finishedAt - createdAt`，转成整数毫秒。包括排队及自动续审等待。 |

报告 `variants` 中的 `original`、`routing`、`routingWithFallback` 分别提供
原口径的 `quality` 和新增的 `operations`。质量报告保留漏报、误报、精确率、
分层、规则明细，以及有黄金子项证据时的精确定位指标。使用 `scoringComplete`
及缺失明细判断各阶段评分是否齐备。

`operations.byCase` 保存逐案测量。`operations.metrics` 按整组样本汇总请求、
Token 和人工待核总数。耗时以毫秒计，P50 使用中位数，P95 使用最近秩
`ceil(0.95 × 样本数)`。某指标只要有一案未知，该方案的相应总数或耗时分位数
便为 `null`，并在 `missingCases` 列出缺数样本。

## 可执行的合成样本

在仓库根目录运行以下命令。它验证分页、去重、人工补录、未闭合复核、归档定位、分层、子项覆盖、证据定位，以及三方案比较、版本约束和未知实测指标。

```bash
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s tests -p test_filing_audit_eval.py
```

## 同一优化开关的 A/B 回放

下列命令沿用同一评估入口。A、B 使用同份冻结标注，A 关闭登记的优化，B 只打开该优化。

```bash
python3 tests/filing_audit_eval.py gold.json a.json --ab b.json > ab-report.json
python3 tests/filing_audit_eval.py --synthetic-ab > synthetic-ab-report.json
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s tests -p 'test_filing_audit*.py'
```

### 冻结协议和离线输入

三份文件使用相同的 `metadata.datasetVersion`、`ruleVersion`、`modelVersion` 和 `protocol`。
A、B 设置 `optimizationEnabled` 为 `false`、`true`，并用 `captureSource` 声明采集来源。
每臂的 `cases` 是独立采集的业务结果。可继续使用上述问题分页或扁平缺陷输入。

| 协议字段 | 说明 |
| --- | --- |
| `source`、`optimization` | 来源为 `hand_authored`、`go_loopback` 或 `provider`。优化名称登记一项开关。 |
| `parserVersion`、`budgetVersion`、`terminalEvent` | 冻结解析器和预算策略及双方一致的业务终点。 |
| `caseConcurrency`、`capacity`、`dispatchPolicy` | 单案固定为 2。全局容量使用正整数。默认 `fifo_eligible` 按就绪先后分配，`prefer_idle_job` 优先给当前没有在途请求的案件，用于回放进程内启用该准入策略的采集。两者均遵守单案上限。 |
| `targetCases`、`bootstrapSamples`、`bootstrapSeed` | 事先登记目标基础病例、配对重采样次数和唯一随机种子。 |
| `requiredRuleSubchecks` | 把冻结规则集的原子子项清单导出为 `[ruleId, key]` 二元组列表。缺少登记或金标缺少任一登记子项时不通过发布门槛。 |

金标和观测子项主动记录 `status`、`subject`、`applicability`、`businessStatus`、
`technicalStatus`、`pair`、`pendingReason`。用同一套脱敏标识保留对象和双边配对关系。
金标用非空 `requiredRead` 声明必读原件范围，观测用 `actualRead` 记录实际发送的来源。
确定结论和不适用都须标注证据位置。两臂各自对金标评测，独立报告子项差异、必读范围差异、
缺陷及原件定位。金标病例用 `family` 标注所属合成样本族。

每臂用 `scenarios[].id` 标注负载场景，`scenarios[].runs[].seed` 对齐独立时钟上的运行种子。
每组 `jobs` 以 `id` 配对，两臂的 `caseId`、`materialRevision` 和 `arrivalMs` 必须一致。
`sharedSlowdowns` 为可选的 `[开始毫秒, 结束毫秒, 整数倍率]` 时窗列表，两臂共用。
它在虚拟 HTTP 启动时作用于时长，导入真实观测时保留原有响应时间并省略该字段。

### 导出逐案规则计划和评分身份

```bash
go run ./tests/filing_audit_plan < planning-input.json > coverage-plan.json
python3 tests/filing_audit_capture.py scored-snapshot.json
python3 tests/filing_audit_schedule.py admission-capture.json
```

计划输入包含冻结的 `ruleVersion`，每案提供 `id`、`materialRevision`、`documents`、
`unit` 及已独立冻结的 `topologyObservations`。`documents` 使用 Go 解析结构。
把输出放入 `gold.coveragePlan`，用同一批材料实际应审的范围核对金标。
真实 A/B 要标注全部正式规则状态。运行结束后，用实际参与评分的稳定快照计算
`jobs[].resultIdentity`。摘要涵盖自动发现、正式规则、子项状态、原件位置及覆盖缺口。
应将 A、B 都启用的业务回执口径记录为冻结协议，试验只切换本轮登记的一类优化。

名额采集输入包含单案的 `startUnixMs`、`endUnixMs`、`admissions` 和 `traces`。
按日志的 `jobId` 汇集「备案预审共享模型名额」事件中的 `admission` 对象。
通过用量行 `call_trace.globalAdmissionId` 关联实发请求。工具验证实际共享名额占用时窗，
并把排队取消、预算阻断等无发包事件的等待一起计入 `observedGlobalWaitMs`。
工具产出的 `sharedSlotsByCall` 只代表本进程的共享名额。单案名额、供应商远端完成及
跨领取检查点依赖需要各自的实测依据。

### 从 Go 观测归一为依赖图

归一时给每次采集一个数据版本，保留同一个 `jobId` 下的多次领取、失败请求和已观察到的
续审记录。业务结果取同一批次的首个稳定落库快照，`resultIdentity` 对该快照规范化后的
状态、缺陷、覆盖和证据位置计算摘要。脱敏后统一排序，去掉时间、观测 ID 和人工处置变更。
仅凭 `status=succeeded` 无法断定两臂的业务输出一致。

| 回放字段 | 归一方法及证据来源 |
| --- | --- |
| `jobs[].arrivalMs`、`terminal`、`endpointId` | 到达时钟来自负载计划，也保留原批次 `createdAt`。终点为最终自动预审结果持久化可复核，按备案预审接口同批次 `finishedAt` 和终态核验。用本地节点表示终点。已超时、失败、取消仍记录到其终止事件。观察截止还在运行的案件用 `incomplete`，以截止时已观察到的时长入分母。 |
| `nodes[].id`、`taskId`、`attempt` | 模型物理尝试来自 `filing_precheck_ai_usage`。优先以 `call_trace.callId` 作为节点 ID，以批次的 `logicalTaskId` 关联同一职责，保留完整尝试序号。当前 `logicalTaskId` 包含阶段、范围、规则组、规则 ID、窗口、焦点及依赖摘要。续审中重置的序号按源领取和真实因果顺序归一，同一完整职责从 1 连续编号。变窄补查改变原子职责集合时用独立任务，并连接其来源。 |
| `stage`、`subchecks`、`workIdentity` | 阶段来自实际分组职责。跨材料等级阶段在报告中编码为 `grade`。从实际发送的规则组和工作清单保留原子身份，包含对象、材料或解析版本、子项、职责及必读来源摘要。对完全同义的求证使用同一 `workIdentity`，并保留供应商重试及要求独立的复核的身份和原因。只有 `ruleGroup`、`ruleIds` 或 `inputDigest` 无法确认精确重复。 |
| `kind`、`dependsOn`、`delayMs` | `model` 为实际 HTTP，`local` 为解析、提交、阶段屏障等本地步骤。边来自实际调度的前驱义务和被消费的有效检查点。逐件、跨材料及终审要以 `AssessWithCheckpoints` 内各阶段及 `reviewDocuments`、`summarizeReviews` 的调用出入为准。跨等级边使用 `gradeDependencyCheckpointInput` 关联表单和报告的实际上游回执，再连到消费它们的跨材料任务。检查点写入通过预审运行日志的 `jobId`、`checkpoint` 和 `committedUnixMs` 关联。纯阶段屏障也要保留前驱。重试、续审在前驱完成后另有退避时写入 `delayMs`，请求等待名额的时间由回放重算。 |
| `httpMs`、`firstContentMs` | 使用用量事件的 `duration_ms`，与 `responseEndedUnixMs - startedUnixMs` 核对。`requestSentUnixMs` 记录客户端完成写出 HTTP 请求的独立时点。若抓到首个正文，记录 `firstBodyUnixMs - startedUnixMs`。首段正文时间是客户端观测。没有首段正文时明确为 `null`。 |
| `holdMs`、`durationMs` | `holdMs` 为从实际名额占用到释放或在途结算的持续时间，至少覆盖 HTTP。用实际调度器的名额归还事件及超时后待结算记录。现有用量行有 `readyUnixMs`、`slotAcquiredUnixMs`、`startedUnixMs`、`responseEndedUnixMs`、`validationEndedUnixMs`，启用共享配额时另有客户端共享名额释放事件，单案名额和远端结算仍缺统一释放记录。若名额先于发包取得，用本地步骤或归一后的同一起点表达前置开销，禁止把客户端超时视为已知在途请求结束。节点完成耗时至少覆盖名额结算及业务验证，检查点提交本身可以单列本地节点。 |
| `observedSlotStartMs`、`observedSlotEndMs` | 真实时钟输入中的每笔名额起止时刻，以相同种子的运行时钟为零点。它们用于独立核验单案峰值、共享峰值和重复工作重叠，计算不依赖模拟调度。观察截止时仍在途的占用用截至该时点的区间和 `incomplete` 保留。 |
| `status`、`reason`、`citationOutcome` | 从 `http_status`、`outcome`、`finish_reason`、`validation_status` 及 `retryReason`、`validationReason` 归类。例如 `429`、`5xx`、`timeout`，因长度停止用 `truncated`，缺回执用 `missing_response`，明确引文错误用 `invalid_citation`。未执行引用验证用 `citationOutcome: null`，以实际验证明细区分 `verified` 和 `invalid`。供应商重试、截断续审、缺项补查、证据修复及独立复核分别用 `retry`、`continue`、`missing_context`、`repair`、`independent_review`。只有已证实完成同一义务又发出的请求才标为 `repeated_completed`。 |
| `inputTokens`、`outputTokens` | `usage_reported` 为真且回执可信时使用 `prompt_tokens`、`completion_tokens`。输出已包含推理量。用量缺失填 `null`，保留每笔失败和重复尝试，预算预留、缓存细分和调用请求上限都不能替代供应商使用量。 |
| `observedWallMs`、`observedGlobalWaitMs`、`observedCrossMaterialMs` | `go_loopback`、`provider` 提供实际业务终点时长、每案全局等待累计及跨材料阶段总时长。现有 `globalWaitMs` 随已发请求记录，记录等共享名额至实际取得名额的时间，取得后重新校验租约。该字段不能覆盖取消前未发的排队。需根据实际调度事件按双方一致口径单独核实。跨材料从该阶段就绪到最后必要结果提交，使用阶段事件和检查点记录。 |

每笔 `call_trace.dependencies` 给出同一次领取中可观测的物理模型前驱 ID。
`materialDigest` 可关联同份材料的调用，`earlyComparison` 记录提前比较。
带逐项协议的等级及矩阵调用由 `subcheckIds` 提供实际要求模型处理的子项。
已从检查点恢复且本轮没有发包的上游、逐窗或逐规则的新职责，以及结果落库节点，
仍需要按实际检查点、窗口账本和阶段事件归一。
现有 `dependencyDigest` 是依赖身份摘要，`gradeDependency` 是判定码，
`readContextDigest` 是必读摘要。它们不能反解为前驱节点、对象及实际送入的原件范围。
HTTP 时间戳只能核对一段执行耗时。生产用量、检查点或终点若采集不全，应先保留
缺口并补采调度事件。禁止按时间相邻、同组名、重复输入摘要或随意连接终点补造因果边。
`go_loopback` 和 `provider` 均由使用方离线归一导出，评估器未连接服务或数据库。

### 报告和验收证据

报告分别给出纯依赖时长、受并发影响的关键链、代表案件节点时钟、阶段墙钟、
HTTP 区间并集、全量请求工作量、单案与共享名额等待、各尝试失败及已知和未知计量。
全局排队 P95 以每案的全部共享名额等待之和计算。每个运行种子使用独立时钟。
P95 区间按基础案件对两臂配对重采样。终止和观察截止也计入分位数，观察截止会阻止门槛通过。
目标 P50 只使用应验目标中两臂均稳定落库、结果摘要一致且都有模型调用的配对。
`target.excludedRuns` 列出排除及原因，`targetJobs` 仍显示事先登记的目标组大小。
任何输入或输出 Token 未知时，总 Token 门槛保留为 `null`，已知量仍独立列账。

内置样本是 12 族各 10 份的手工语义场景描述。观测形状由标注构造以测试评分协议。
它未生成实际 DOC、矩阵、图像或长文附件，也未经过 Go 调用、解析、引文校验和持久化。
内置低负载、80%、95%、突发和重材料混合场景各按 3 个种子跑每臂共 1,125 个虚拟运行。
这些负载使用脚本耗时和 Token 估算。Go 回环采集的同口径观测另列，生产发布门槛还需提供
`provider` 来源证据。内部模拟或回环来源均不可能把 `releaseGatePassed` 置为真。
