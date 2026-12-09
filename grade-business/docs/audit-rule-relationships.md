# 备案材料预审 12 条规则关系

本文描述 12 条正式审核规则之间的**概念关系**，用于审核设计、调度和问题归属，不是一次模型调用图，也不是数据库依赖图。

关系分为四类：

- **前提**：没有前一步，后一步无法可靠判断；
- **适用性**：前一个事实决定后一个检查是否适用；
- **交叉核对**：两边事实需要互相印证；
- **问题归类**：只决定问题发布到哪个规则，不表示数据依赖。

## 1. 规则目录

| 规则 | 标题 | 主要核对内容 |
|---|---|---|
| `object_number` | 定级对象编号 | 表二 02 编号、表一 14/15 对象数量及分项合计 |
| `system_information` | 系统信息 | 备案表、报告标题、正文、结论表中的对象名称 |
| `unit_information` | 单位信息 | 同角色单位、名录、信用代码、表一单位字段 |
| `classification_date` | 定级时间 | 定级、填表、专家评审、报告落款、投入运行日期 |
| `responsible_person` | 主管人员 | 表一 06/08/10 联系人及 R05 主管人员、职责 |
| `responsible_entity` | 责任主体合规性 | 建设、运维、安全主管、定级责任及安全保护义务主体 |
| `business_description` | 业务描述准确性 | 业务功能、系统规模、服务范围、互联、R03-06 调用 |
| `protection_level` | 安全保护等级 | 业务信息、系统服务、最终等级、两张矩阵 |
| `assets` | 被测对象资产 | R02、拓扑、表二 03、表四技术采用 |
| `carried_data` | 承载数据准确性 | 表六、R04/R06、数据分类、存储、流转 |
| `seals` | 报告用章 | 适用章位及对应印章图像 |
| `filing_certificate` | 备案证明 | 云/大数据证明及与适用对象的关系 |

## 2. 修改后的关系图

```mermaid
flowchart LR
    root["AI 备案材料预审<br/>12 条正式规则"]

    root --- identity["对象与责任"]
    identity --- number["定级对象编号<br/>表二 02、表一 14/15"]
    identity --- system["系统信息<br/>表二 01、报告标题/正文/结论表"]
    identity --- unit["单位信息<br/>同角色单位、名录、信用代码"]
    identity --- date["定级时间<br/>定级、填表、投入运行"]
    identity --- person["主管人员<br/>表一 06/08/10 与 R05"]
    identity --- entity["责任主体<br/>建设、运维、定级、安全保护责任"]

    root --- businessGroup["业务描述"]
    businessGroup --- business["业务描述准确性<br/>功能、服务范围、互联、调用"]

    root --- gradeGroup["等级核对"]
    gradeGroup --- grade["安全保护等级<br/>业务信息、系统服务、最终等级、矩阵"]

    root --- assetGroup["资产与数据"]
    assetGroup --- asset["被测对象资产<br/>R02、拓扑、表四技术采用"]
    assetGroup --- data["承载数据<br/>表六、R04/R06、分类、存储、流转"]

    root --- proofGroup["用章与备案证明"]
    proofGroup --- seal["报告用章<br/>适用章位及图像"]
    proofGroup --- proof["备案证明<br/>云/大数据证明及对象归属"]

    %% 对象配对：编号和名称互补
    number <--> system
    number -. "编号可读时优先" .-> objectMatch["同一对象配对"]
    system -. "编号缺失/多对象时按名称" .-> objectMatch

    objectMatch -.-> date
    objectMatch -.-> person
    objectMatch -.-> grade
    objectMatch -.-> unit
    objectMatch -.-> entity
    objectMatch -.-> business
    objectMatch -.-> asset
    objectMatch -.-> data
    objectMatch -.-> proof

    %% 等级适用范围
    grade -. "等级决定用章要求" .-> seal
    grade -. "第二级及以上适用表六" .-> data
    grade -. "第三级及以上适用表五材料清单" .-> proofGroup

    %% 编号与等级互核
    number <--> grade

    %% 交叉核对/佐证
    unit -. "表一 01 与 R01 同角色对照（参考）" .-> entity
    entity -. "问题归属：单位名称" .-> unit
    entity -. "问题归属：日期" .-> date

    asset -. "拓扑可佐证互联" .-> business
    asset -. "表四采用决定证明适用" .-> proof
    business -. "R03-06 调用与 R04 流转对照" .-> data
```

## 3. 关系说明

### 3.1 对象配对是共同前提

`object_number` 和 `system_information` 都提供对象标识：

- 表二 02 编号可读且唯一时，优先用于配对；
- 编号缺失、重复或不可读时，用表二 01、报告标题、正文和结论表名称配对；
- 多对象材料不能直接按“第一份备案表对第一份报告”配对。

因此图里用 `number <-> system` 和 `objectMatch` 表示，而不是单向 `number -> system`。

对象配对之后，日期、人员、等级、单位、责任主体、资产、数据和证明才有可靠的同对象口径。

### 3.2 表五和表六的适用范围

- **表五**：第三级及以上适用，内容是“定级对象提交材料情况/清单”，归用章与备案证明组（`filing_materials`），不是资产规则；
- **表六**：第二级及以上适用，归承载数据规则；
- **资产规则**：只负责 R02、拓扑、表二 03、表四技术采用和 R02-08，不负责表五清单。

所以：

```text
grade -> proofGroup（表五，第三级及以上）
grade -> data（表六，第二级及以上）
```

而不是：

```text
grade -> asset
```

### 3.3 编号与等级是互核

`object_number` 规则规定：表一 14 总数为 1 时，记录填 1 的级别，并与同对象定级报告的 R14 最终等级核对。

因此方向是：

```text
number <-> grade
```

不是 `grade -> number`。

### 3.4 删除“数据级别推断等级”

`carried_data` 核对数据分类、级别、存储和流转；数据级别可以作为等级矩阵的说明材料，但**不能直接推断具体安全保护等级**。

因此图中不再画 `data -> grade` 的强依赖。需要保留时只能标成“口径参考”，不能用于自动定级。

### 3.5 问题归类不是数据依赖

`responsible_entity` 规则明确：单位名称和日期字段本身的矛盾分别归 `unit_information` 和 `classification_date`。

所以：

```text
entity -> unit   问题归类
entity -> date   问题归类
```

这两条虚线只决定问题挂在哪个规则下，不表示责任主体规则需要先读单位或日期才能执行。

### 3.6 其余交叉核对

| 边 | 类型 | 说明 |
|---|---|---|
| `asset -> business` | 佐证 | 同对象、同范围的拓扑可佐证互联情况 |
| `asset -> proof` | 前提/适用性 | 表四技术采用情况决定备案证明是否适用 |
| `business -> data` | 交叉核对 | R03-06 调用关系与 R04 流转对照 |
| `unit -> entity` | 参考 | 表一 01 与 R01 同角色单位可辅助判断责任主体，不是强依赖 |

## 4. 对审核调度的含义

1. **单件阶段只提取本材料事实**：缺另一份材料时返回 needs/【待比对】，不发布“缺另一份材料”问题。
2. **跨材料阶段必须先配对**：编号/名称确认同一对象后，才比较日期、人员、等级、单位和责任主体。
3. **窗口按目标表位过滤**：保护等级目标表三不在表五/表六窗口时，不在这类窗口重问。
4. **表五归材料清单、表六归数据**：表五不在资产规则发布问题，表六不在证明规则发布问题。
5. **终审按 checkKey 合并**：已证实的 fail 不被 manual/pass 覆盖；confirmed 不丢失。

## 5. 代码依据

- 12 条规则口径：`internal/filingaudit/rules.go`
- 规则分组：`internal/filingaudit/deepseek_groups.go`
- 表五/表六适用性：`internal/filingaudit/filing_form_prompt.go`、`internal/filingaudit/filing_table_coverage.go`
- 单件/跨材料提示词：`internal/filingaudit/deepseek_batch.go`
- 检查点与调度：`internal/filingaudit/deepseek_pending_checks.go`
- 终审合并：`internal/filingaudit/deepseek_batch.go`
- 归属归一与表五/表六适用性过滤：`internal/filingaudit/issue_attribution.go`
- 归属越界的自动校验：`internal/precheck/verify.go`（`issue_rule_scope_mismatch`）

本文是概念关系说明；真正的执行顺序、窗口切分和模型调度以代码和当前配置为准。
