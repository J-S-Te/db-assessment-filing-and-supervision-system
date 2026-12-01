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

## 必传材料单独验收

必传缺件来自预审批次的 `findings`，逐条内容审核接口的 `issuePages` 范围是材料内容及覆盖缺口。验收必传缺件可复用原来的扁平 `automated`、`final` 输入。对确实不存在的附件采用固定虚拟定位。例如将规则 `classification_report.missing` 编码为 `ruleId`，以 `classification_report` 为 `field`，用 `@missing` 和 `必传材料清单` 作为 `attachmentId` 与 `location`，`subject` 使用样本相同的脱敏对象名。按同一口径转换标注和已确认结果，并将这个分项的指标单独报告。

## 可执行的合成样本

在仓库根目录运行以下命令。它验证分页、去重、人工补录、未闭合复核、归档定位与分层指标。

```bash
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s tests -p test_filing_audit_eval.py
```
