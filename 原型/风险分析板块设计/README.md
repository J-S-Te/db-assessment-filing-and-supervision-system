# 风险分析板块 · 设计稿（隔离演示）

驾驶舱「风险分析」分区的高保真设计稿，与 `原型/驾驶舱3D沙盘/` 同一套视觉语言与 **同一套 Three.js 3D 地图**（区县立体块、扫描环、经纬网格地台、指北针、真实比例尺），**不改动 grade-business 任何业务代码**。

## 启动

```sh
cd 原型/风险分析板块设计
python3 serve.py          # 或 python3 -m http.server 8422
```

打开 <http://127.0.0.1:8422/>。数据为脱敏演示数据，口径与线上接口一致。

## 板块与真实数据字段的对应关系

| 设计稿板块 | 真实接口 / 字段 | 跳转 |
|---|---|---|
| 结论条 | `snapshot.duty`（待办汇总、最高区县） | — |
| 综合风险指数（仪表 + 三项贡献拆解 + 环比同比） | `snapshot.risk`（index/level/weights）+ `comparison.riskIndex` | — |
| 未销项风险构成（堆叠总条 + 高/中/低三行） | `statistics.openHazards`（high/medium/low） | `/hazards?risk=…` |
| 风险趋势（触发预警/隐患销项/新增备案，7/14/30） | `statistics.trend` + `comparison` | — |
| 区县风险热力（**Three.js 3D 沙盘**，隆起高度=风险指数，排名/热力页签，图例 66-100/34-65/1-33） | `district-response` 汇总（items[].high/medium/low/overdue/pendingRetest） | 点区县飞近下钻 |
| 区县详情浮层（指数、三项构成、重点隐患、最新预警、处置建议） | `district-response` 详情 | 进入区县台账/预警 |
| 高风险隐患系统（无缝轮播） | `statistics.highRiskSystems`（systemName/organizationName/count） | `/hazards` |
| 实时预警（无缝轮播，高/中/低标签） | 预警列表接口 | `/alerts` |
| 风险待办四行 | `duty`（overdue/pendingReview/pendingAlerts/pendingPlanReview） | 各自处置列表 |
| 预警处置分布环形图 | `alertCounts`（pending/processing/closed） | `/alerts?status=…` |
| 高风险行业 TOP | `/dashboard/analytics` industries（按未销项计数） | — |
| 高频共性问题 | `/dashboard/analytics` commonIssues | — |
| 底部指标条 | 真实 `footerFigures` 六项 | 各自统计位 |

## 已验证的交互

- **点选区县全页联动**：点击地图或排行中的区县后，结论条、综合风险指数仪表（指数/分级/三项贡献/环比）、
  未销项风险构成、风险趋势（按区县系统数占比缩放）、风险待办四行、预警处置分布、高风险行业 TOP、
  高频共性问题、底部「高风险隐患系统 / 实时预警」轮播（按区县过滤，无数据显示空态）、
  右上统计盒、顶栏范围与详情浮层——全部切换为该区县口径；点「全域」/✕/Esc 整页复位回全域
- 3D 地图：拖动 360° 旋转、滚轮缩放（上下限随画布自适应）、点击区县相机飞近下钻
- 排名 / 热力页签切换；全域排行按指数降序、首位红色序号
- 风险趋势 7/14/30 切换；高风险系统/最新预警悬停暂停的无缝轮播（无滚动条）
- 悬停区县显示提示牌（区划代码、指数、在册系统、隐患/预警数）
- 比例尺随视角缩放换算真实地面距离；经纬装饰网格、扫描环、指北针随视角旋转
- 响应式：≤1280px 隐藏左栏，≤1000px 再隐藏右栏；矮屏压缩卡片内边距

## 与线上实现的差异说明

- 3D 场景模块 `js/scene.js` 与 `原型/驾驶舱3D沙盘/` 同源，接入真实系统时按该沙盘
  的接入方式迁移（Three.js 走 CDN importmap，文字标签全部走 DOM 投影，不进 3D 子树）。
- 所有「跳转」在设计稿中以 toast 提示演示；真实实现换成 `RouterLink` 即可。
- 演示数值与 `原型/驾驶舱3D沙盘/` 保持同一套（柯城 74 / 衢江 48 / 常山 37 / 龙游 18 / 开化 12 / 江山 8）。
