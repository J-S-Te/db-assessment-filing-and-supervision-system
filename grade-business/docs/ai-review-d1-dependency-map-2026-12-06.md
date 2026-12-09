# D1 规则注册表：依赖图与迁移基线

生成时间：2026-12-06
基线：origin/main cfdd586（已部署 cfdd586 到内网）
目的：为 12 条正式规则建立声明式注册表，逐步替换规则目录、提示词、子项计划、本地求值与终审之间的分散映射。

## 1. 当前规则链路的五个分散点

| 环节 | 位置 | 当前形态 | 注册表目标 |
|---|---|---|---|
| 规则目录/方法 | internal/filingaudit/rules.go（Rules/catalog） | Rule{ID,Title,Method} 常量表 | 保留 Rule 值，注册表引用同一 ID |
| 规则分组 | deepseek_groups.go（auditRuleGroups） | 5 组的规则 ID 列表 + 关键词 | 注册表条目声明 group + keywords |
| 本地求值分派 | evaluate.go（Evaluate → evaluate* 函数） | 大型 switch/if 分派 | 注册表 evaluator 函数指针 |
| 子项计划 | audit_subchecks.go（PlanAuditSubchecks 等） | 多组 plan*Subchecks 函数 | 注册表声明 checkpoint 生成器/适用材料 |
| 终审/发布 | deepseek_batch.go、issues.go、terminal_*.go | 规则 ID 条件分支 + 专用归并 | 注册表声明终审策略/归并策略 |

## 2. 主要文件体量（生产代码）

| 文件 | 行数 |
|---|---|
| deepseek_batch.go | 1,558 |
| deepseek_conversations.go | 1,331 |
| precheck/service.go | 1,066 |
| deepseek_group_inputs.go | 949 |
| deepseek_review_windows_text.go | 877 |
| deepseek.go | 827 |
| protection_levels.go | 797 |
| evaluate.go | 787 |
| responsibility_contact.go | 730 |
| audit_form_branch_subchecks.go | 684 |
| deepseek_certificate_checks.go | 635 |
| issues.go | 616 |

## 3. 规则依赖图（逻辑）

```
Rules()/Rule.Method
   ├─ system prompt / 规则组 prompts
   ├─ PlanAuditSubchecks（字段/日期/等级/资产/模板子项）
   │    └─ localAuditPlan → localAuditPromptChecks / pendingAuditChecks
   ├─ Evaluate（本地确定性求值：object_number、unit_information、classification_date、…）
   ├─ reviewDocuments（独立/分组/窗口/视觉）
   ├─ followupDocuments（跨材料比较）
   ├─ summarizeReviews（确定性复用 + 语义终审）
   └─ AuditCoverage → AuditIssues → 终审发布门禁
```

## 4. 注册表草图

```go
type ruleEntry struct {
    Rule        Rule
    Group       string
    Keywords    []string
    Materials   []string // form/report
    Local       func(*evaluation, auditInput) // nil = 仅模型
    Checkpoints []checkpointSpec
    Terminal    terminalStrategy
}

var ruleRegistry = []ruleEntry{ /* 12 条，一条一行组 */ }
```

约束：Rule 的 JSON/指纹保持不变；registry 只做既有行为的集中声明，不改变规则文本与提示词；每迁移一条规则，旧函数保留到该规则测试全绿后再删。

## 5. 迁移顺序（按耦合从低到高）

1. unit_information：本地为主、已有严格剪枝门槛；先做 registry 条目 + evaluator 指针，行为不变。
2. object_number：格式/数量/14-15 核对，局部规则清晰。
3. classification_date：日期子项与终审日期复用。
4. responsible_person / responsible_entity：角色与证据锚点较多，需逐条保留测试。
5. assets / carried_data / business_description / filing_certificate / seals / protection_level：跨材料与图像，最后迁移。

## 6. 首个原型验收

- 注册表含 unit_information 与 object_number 两条；
- `Evaluate` 对这两条通过 registry 分派，结果与旧实现逐项一致（现有测试 + 对照用例）；
- `auditRuleGroups` 仍由注册表生成同一分组；
- 全量 Go/竞态/Python 全绿，原测试零修改；
- 记录 LOC 变化与回退方法（删 registry 条目、恢复旧 switch 分支）。

## 7. 风险

- 规则文本/提示词与指纹耦合：registry 不改变文本序列化；
- 终审/发布策略差异大，D1 第一阶段只收拢 evaluator/group，不碰终审；
- 任何结果差异按“审核规则准确性优先”立即回退。

## D1 更新（第 2 轮目标）

- 12 条规则已全部进入 ruleRegistry；evaluate.go 仅保留空 map 占位并由 init 注入。
- 后续 D1 第二阶段：子项计划与终审/归并策略入表，再开始逐条删除旧分支。
