# AI 预审模块端到端架构（2026-12-06）

代码基线：`grade-business` HEAD `a3c1472`。本文按“原件上传 → 解析 → 计划 → 模型审核 → 跨材料 → 终审 → 发布 → 回看”描述每层职责、输入输出、证据来源与降级行为。

## 1. 分层与职责

| 层 | 位置 | 输入 | 输出 | 证据/降级 |
|---|---|---|---|---|
| 上传与版本 | `internal/cases`、`internal/precheck/service.go` | 附件、材料版本、revision | 待审任务、claim | 版本变化使旧 claim 失效；不可读材料保留记录并转人工 |
| 原件解析 | `internal/filingaudit/parse.go`、`internal/wordtext` | DOC/DOCX/PDF 字节 | `[]Line`（段落、表格单元格、图像、Word 锚点） | 解析失败返回错误；低置信表格不直接判缺项 |
| 本地计划 | `PlanAuditSubchecks` | 材料、单位名录 | 原子子项（字段/日期/等级/资产/模板） | 本地回执先于模型；证据位置必须真实可回查 |
| 调度与名额 | `deepseek_admission.go`、`deepseek_batch.go` | 批次、阶段、单案/全局上限 | 在途许可 | 单案 ≤2、全局共享；超时释放；3 次无进展发布部分结论 |
| 模型审核 | `reviewDocument*`、`requestDocumentGroup` | 分节/分组来源、规则 | 规则级回执、findings | 每条引用校验 sourceId/quote/坐标；无据通过降待核 |
| 跨材料 | `followupDocuments`、`pairedFollowupForms` | 报告 + 同对象备案表 | 比较回执、跨材料缺陷 | 只配同对象；双边证据缺失降待核 |
| 终审 | `summarizeReviews`、`planTerminalSummary` | 逐件/比较结论 | 12 条规则结论、问题卡 | 确定性规则本地复用；语义冲突才调用模型；失败保留部分 |
| 发布 | `AuditIssues`、`PublishTerminalAuditIssues`、`AuditCoverage` | 结论、覆盖、材料 | Issue、Coverage | 未覆盖子项不得按通过；单边跨材料结论降待核；对象越界证据丢弃 |
| 回看 | `internal/precheck` 查询 API、问题卡 | Issue ID、材料/坐标 | 原件定位 | 只返回已发布且可回查的引用；无坐标显示待核位置 |

## 2. 主链路

```
上传/版本 → claim(rev, token) → Parse
  → PlanAuditSubchecks（本地子项 + 证据位置）
  → reviewDocuments（单件/分组/窗口；名额=min(单案2,全局)）
  → followupDocuments（同对象配对；比较）
  → 视觉/OCR（按批准图像区域；单独名额）
  → summarizeReviews（确定性规则复用 + 语义终审）
  → AuditCoverage / ApplyProven*Subchecks
  → AuditIssues → 双边/对象/抑制/归并门禁 → 持久化
  → 监管端问题卡 → 原件段落/单元格/图像坐标
```

## 3. 关键契约

1. **来源契约**：每个 `sourceId` 对应一份材料、一段可回查原文/图像区域；回包引用必须能在该来源内定位。跨对象证据在终审后按 `Subject` 与附件对象映射丢弃。
2. **证据契约**：结论为 pass/fail/not_applicable 时必须有可直接核对引文；无据降 manual。跨材料确认缺陷必须有两侧不同材料的引文，否则降待核。
3. **覆盖契约**：应审子项 → 已计划 → 已发送 → 已返回 → 已验证 → 已发布；任一环缺口进入 Coverage，未覆盖不得发布 pass。
4. **检查点契约**：键含材料内容、规则、提示词、单位、协议版本；claim token 防止旧 job 覆盖；同一 job 内已结清材料不重跑。
5. **并发契约**：单案在途 ≤2（生产默认，显式 1–4），全局共享名额不可被单案阶段名额替换或突破。
6. **降级契约**：供应商超时/截断/部分失败保留已核结论并标 `ErrSummaryIncomplete`；连续 3 次无新结果才发布部分；图像不可读、表格无锚点、对象不明一律待核。

## 4. 门禁清单（发布前）

| 门禁 | 位置 | 作用 |
|---|---|---|
| 引文存在 | `verifyBaseAIItem` | sourceId 存在、quote 连续可定位 |
| 双边证据 | `requireBilateralCrossIssue` | 跨材料确认缺陷必须两侧材料 |
| 对象作用域 | `enforceObjectScopedFindings` | Subject 可识别时丢弃其他对象证据 |
| 已检查抑制 | `suppressCheckedPendingIssues` | 同规则、同对象、全部材料被覆盖才抑制 |
| 事实归并 | `refineTerminalIssues` | 同对象、同规则、同字段、同主题才合并 |
| 纯代码终审 | `terminalCodeMergeSafe` | 完整、有据、无待核图像才跳过模型 |
| 并发 | `providerAdmission` | 单案/全局名额、阶段上限 |
| 检查点 | `checkpointKeys` + claim token | 材料/规则/提示词变化重算，旧 job 不可写 |

## 5. 失败与降级矩阵

| 场景 | 行为 |
|---|---|
| 材料不可读 | 保留材料记录、生成缺口、可审部分继续 |
| 输出截断 | 缩小请求/重试；仍失败保留已核结论 |
| 供应商超时 | 释放名额；3 次无新增结果发布部分并提示 |
| 图像区域未批准 | 不送视觉；写成待核，不据 OCR 文字坐实数量/矛盾 |
| 表格锚点不明 | 不判缺项；待核并保留位置 |
| 多对象/同名对象 | 按编号配对；歧义时保留原范围并待核 |
| 迟到旧回包 | claim token/单调序列拒绝覆盖 |
| 部分规则失败 | 失败规则进入 Coverage/待核，其余已核结论保留 |

## 6. 已知缺口

- 协议级 `ObjectID/GLOBAL` 字段与“回包引用即判违约”尚未版本化落地；当前以终审后对象映射门禁兜底。
- PostgreSQL claim 竞争、跨 job 端到端、真实供应商 token/延迟未在本机验证。
- 长文窗口与图像场景的确定性剪枝尚未覆盖；当前 `prune_local_rules` 仅短文本、无图像、无需分组。
- 终审仍保留一次语义模型调用；更多确定性聚合可继续代码化。

## 7. 验证入口

- 全量/竞态/Python/基准日志：`docs/ai-review-verification-2026-12-06.log`
- 7 部分验收：`docs/ai-review-final-acceptance-2026-12-06.md`
- 诊断与分批：`docs/ai-review-diagnosis-baseline-plan-2026-12-06.md`
- 审计与逐轮补充：`docs/ai-review-audit-2026-12-06.md`
