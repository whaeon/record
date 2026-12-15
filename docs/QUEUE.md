# QUEUE · 任务队列

> 最后更新：2026-12-15
> 本文件只放未完成任务与未排期想法。任务完成后，概览行和简报块一并删除，记录写入 CHANGELOG。
> AI 按概览表从上到下执行，一次只做一个，做完停止，等人工验收。批次范围由人工指定，见 WORKFLOW「批次模式」。
> 未排期的想法写文末「想法池」，确认要做时移入概览并从想法池删除。

## 概览（按执行顺序，从上到下）

| ID | 任务 | 类别 | 难度 | 依赖 |
|---|---|---|---|---|
| T-119 | 数据集元数据单一来源与展示去重 | 重构/清理 | 中 | — |
| T-120 | 契约驱动的调度、补齐与台账判定 | 重构 | 高 | T-119 |
| T-121 | 数据集边界一致性守卫与收尾验证 | 测试/文档 | 中 | T-120 |

> 数据源服务职责、数据集边界与维护约定见 `docs/DATASOURCE.md`。

## 任务简报

### T-119 数据集元数据单一来源与展示去重

- **目标**：按 `docs/DATASOURCE.md` 把数据集展示元数据（中文名/用途/字段中文名/诊断源名显示）收口到 datasource 数据集声明，经 Go 暴露给前端；删除前端本地字典、死常量与过期文档副本（同步修改 SPEC 数据源接口/元数据契约与 DATASETS/README 文档）。
- **范围边界**：允许修改 `services/datasource/app/{catalog.py,contract.py,api_datasets.py,provider/base.py,ingestion.py}`、`internal/{service/datasource.go,handler/datasource.go}`、`frontend/src/{lib/datasets.ts,api/datasource.ts,pages/{Datasource.tsx,DatasetDetail.tsx,CollectionRecords.tsx},components/{backfill-job-dialog.tsx,data-browser.tsx}}`、`docs/{SPEC.md,DATASETS.md,DATASOURCE.md,README.md}` 及对应测试；禁止修改采集/补齐/调度业务逻辑、上游映射与单位换算、表结构、解析与条件契约；禁止改 `docs/PARSER.md` 所属解析规则。
- **关键约束**：
  1. datasource 的数据集声明补齐展示元数据并与 contract / READ_SPECS / WRITE_SPECS 同源校验；通过统一元数据接口返回全部 7 个数据集的中文名、用途、字段中文名与诊断源名显示（上游源名仍不得进入数据集契约本身，仅用于运行记录/路由诊断展示）。
  2. 删除 `frontend/src/lib/datasets.ts` 的 `DATASET_META` / `FIELD_LABELS` / `SOURCE_LABELS` 本地事实来源；前端只保留接口类型、加载逻辑与未知项原始标识兜底；确保新源 `ths_limit`、`sina_minute`、`tencent_minute` 等都有中文显示。
  3. 删除 `services/datasource/app/catalog.py` 中已无使用的 `SNAPSHOT_DATE` 及 `ingestion.py` 的 import；不保留 deprecated 副本。
  4. 修正过期文档副本：`SPEC.md` 调度章节的旧「当前契约值」、旧 `AUTO_BACKFILL_DATASETS` 缺省列表与旧 `daily_bars rows>=500` 表述改为引用 `/contract`；`DATASETS.md` 顶部数据集枚举补全 `limit_reason` 且不再复制契约字段表/阈值（引用 SPEC/DATASOURCE）；`README.md` 同步当前校验与备份保留说明（保留最近 1 份）。
- **验收标准**：数据源页、数据集详情、采集记录、导入等页面所有 7 个数据集与全部内部源名均中文显示，未知项安全兜底；接口元数据与 datasource 声明一致，新增展示字段只改声明即可生效；前端无本地数据集/字段/源展示字典；`SNAPSHOT_DATE` 无残留；Go/Python 测试与前端 `tsc -b && vite build` 通过；文档无与 `/contract` 冲突的当前值/缺省列表副本。
- **完成后**：自检通过后停止等待验收；清理只在人工「T-119 验收通过」后按 WORKFLOW 执行。

### T-120 契约驱动的调度、补齐与台账判定

- **目标**：按 `docs/DATASOURCE.md` 消除 Go 与 datasource 内部按数据集名硬编码的调度、自动补齐、台账自愈和健康判定规则，改为由数据集声明与 `/contract` 驱动（同步修改 SPEC 数据源服务契约/调度接口说明与 DATASETS 契约说明）。
- **范围边界**：允许修改 `services/datasource/app/{contract.py,catalog.py,ingestion.py,routing.py,api_datasets.py,store.py}`、`internal/service/{scheduler.go,auto_backfill.go,auto_backfill_test.go,datasource.go}`、`internal/repository/datasource.go`、`internal/handler/{scheduler.go,datasource.go}`、`frontend/src/api/datasource.ts`（仅同步契约类型字段）、`docs/{SPEC.md,DATASETS.md,DATASOURCE.md,README.md}` 及对应测试；禁止修改 Provider 上游字段映射/单位换算、数据库表结构、选股/回测业务算法；不得改变 7 个数据集既有采集语义与齐全判据（仅修复 `limit_reason` 台账漏项）。
- **关键约束**：
  1. datasource 数据集声明补齐类型化采集形状：收盘校验、上游 `out_of_range` 记 `no_data` 规则、补齐单元形状（自然日 / 交易日 / 代码批 / 整段变更点等）、按日台账自愈来源与日期口径（含快照、变更点、无逐行 `fetched_at` 等）；删除 `ingestion.py` 的 `NO_DATA_DATASETS` / `CLOSE_CHECK_DATASETS` 等平行常量，改为从同一声明派生并启动断言完整。
  2. Go 调度器/自动补齐删除硬编码清单与按名称的规则分支：`autoDatasets` 缺省集合改由契约 `backfillable` 与规范顺序派生（`AUTO_BACKFILL_DATASETS` 仍可显式覆盖）；`backfillUnitsForRange` / `buildBackfillUnits` / `CreateBackfillJob` 的单元形状（`daily_bars` 代码批、`free_float` 整段、`limit_pool/limit_reason/suspension` 仅交易日等）改由契约声明驱动；`scheduler.go` / `auto_backfill.go` 不再按数据集名硬编码齐全/规划特判。
  3. 修复 `internal/repository/datasource.go` 的 `ledgerSources` 漏 `limit_reason` 的缺陷，并改为从 datasource 声明/契约派生台账表与日期列（快照/变更点按声明排除）；`DatasetVersion` 等日期语义与 `marketCoverage` 中的 `0.9` 覆盖阈值、`limit_pool` schema 版本门槛（`>=3`）不得在 Go 重复硬编码，由 datasource 契约/接口提供。
  4. 环境变量与覆盖校验：`SCHEDULE_DATASETS` / `AUTO_BACKFILL_DATASETS` 的未知数据集或非法值必须在启动日志与生效配置接口明确告警或报错，禁止静默忽略；保留现有包含覆盖及 `excluded_datasets` / `unknown_override` 可见语义。
- **验收标准**：Go 调度/补齐/台账/健康判定无硬编码数据集清单、阈值或按名称规则 switch（领域执行器声明所需输入数据集除外）；`/contract` 驱动单元规划与齐全判定，新增数据集声明无需改 Go 调度/补齐代码；`ledgerSources` 覆盖 `limit_reason` 并有真实 PostgreSQL 回归测试；交易日/自然日/代码批/变更点单元规划与台账自愈测试通过；未知覆盖项有显式告警测试；Go/Python 全部测试、`go vet`、前端构建通过；文档同步且无重复阈值/缺省列表。
- **完成后**：自检通过后停止等待验收；清理只在人工「T-120 验收通过」后按 WORKFLOW 执行。

### T-121 数据集边界一致性守卫与收尾验证

- **目标**：为 `docs/DATASOURCE.md` 的单一事实来源规则补上自动化回归守卫，完成跨层冗余、死代码与过期文档的最终清理及端到端验证，防止新增数据集或元数据时 Go/前端/datasource 再次分叉。
- **范围边界**：允许修改 `services/datasource/tests/**`、`services/datasource/app/**`（仅清理残留与补充声明断言）、`internal/**`（仅测试与清理残留，不改业务语义）、`frontend/src/**`（仅清理残留与构建验证）、`docs/{SPEC.md,DATASETS.md,DATASOURCE.md,WORKFLOW.md,AGENTS.md,README.md}` 及测试；禁止新增业务功能、改变接口语义、改表结构或改解析/回测逻辑。
- **关键约束**：
  1. 数据集声明完整性断言：每个规范数据集必须同时具备身份/展示元数据、读写规格、契约齐全判据、采集形状、补齐/台账属性；缺项在测试/启动失败；`/contract`、`/datasets` 与元数据接口响应和声明一致。
  2. 跨层一致性测试：Go 侧解析 `/contract` 与元数据响应并覆盖全部字段（httptest 或契约夹具）；调度/补齐/台账派生用契约驱动用例覆盖全部 7 个数据集；前端类型与构建通过，未知项有兜底。
  3. 最终审计清理：全仓搜索并删除剩余的数据集清单副本、硬编码阈值、展示字典、死常量与过期注释；`docs/` 中同一事实只保留一处来源，引用 `/contract` 而不复制当前值与缺省列表；确认无 deprecated 副本残留。
  4. 全量验证：Go/Python 全部测试、`go vet`、前端 `tsc -b && vite build`；按需起真实 PostgreSQL + datasource + api 验证 `/contract`、健康页、调度配置、自动补齐与 `limit_reason` 台账自愈；汇报变更文件与 grep 审计结果。
- **验收标准**：通过测试夹具验证新增一个数据集声明无需修改 Go/前端清单即可被契约、元数据、调度/补齐判定逻辑识别；全量测试与构建通过；代码与文档无重复数据集字典/阈值/过期副本；`docs/DATASOURCE.md` 约定与实际实现一致。
- **完成后**：自检通过后停止等待验收；清理只在人工「T-121 验收通过」后按 WORKFLOW 执行。

## 想法池（未排期）

优先级：P0 最近就要 ｜ P1 中期 ｜ P2 长期 ｜ P3 视情况。确认要做时移入上方概览并从本池删除。

### 数据与自动化
- [P3] 股票池区间浏览 UI：按日期查看当时名单与属性（T-93 只做了存储与回测消费）
- [P2] 历史强制重采优化：历史日无全市场快照，逐股重采很慢（实测 6 分钟），评估限制范围或改用区间 K 线
- [P2] 快照节奏验证：东财恢复后确认盘中 10 秒节奏与全市场覆盖率，评估新浪慢快照下的降级体验
- [P2] 分钟线长期体积治理：压缩/分区之外的冷归档与按需回算（与 T-94 日线归档分开评估）
- [P2] 数据备份与恢复：PostgreSQL 定时备份、导出（T-19 已排期基础导出）
- [P2] 上传补齐后回写 `dataset_days` 台账：TDX 导入的日期在健康页仍按采集台账显示缺口
- [P3] 指数行情数据集：上证/深证指数日线与分钟线（当前 `securities`/`daily_bars` 只有股票口径）

### 策略引擎
- [P1] 回测高级 JSON 配置、交易剧本保存与参数扫描
- [P2] 多策略回测对比、基准曲线与资金曲线叠加
- [P2] 策略参数版本化：参数变更也进入版本记录
- [P2] 策略历史统计：按策略维度聚合胜率、封板率均值、样本数

### 通知系统
- [P1] 通知事件模型与通知规则引擎
- [P1] 站内通知中心（导航栏右侧铃铛入口，列表 + 未读 + 标记已读）
- [P2] 异动检测规则（如某策略炸板率超阈值）
- [P2] 监管事件接入与提醒
- [P2] 推送渠道：Windows 桌面通知
- [P3] 推送渠道：邮件 / IM

### 复盘增强
- [P2] 复盘列表按日期范围过滤（全文搜索已落地）
- [P2] 复盘内容导出（Markdown / PDF）
- [P2] 周复盘 / 月复盘模板与汇总视图
- [P2] Markdown 编辑：回车续列表、今日模板、语法高亮
- [P3] 复盘标签与检索

### 界面与体验
- [P2] 暗色模式数据密度优化：表格行高与字号压缩，一屏更多日期
- [P2] 指标录入连续录入节奏优化：保留上下文、自动聚焦下一策略
- [P3] 图表拆成多策略叠加单图（当前为分组小图）
- [P2] 登录后修改密码（T-33 仅环境变量初始密码）

### 技术债与基础设施
- [PAUSED] Wails 桌面壳 + 开机自启
- [P2] 应用日志与错误上报（本地文件）
- [P3] 数据库结构变更的迁移机制（当前靠重建，未来数据多了需要迁移脚本）
