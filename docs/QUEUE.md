# QUEUE · 任务队列

> 最后更新：2026-12-12
> 本文件只放未完成任务与未排期想法。任务完成后，概览行和简报块一并删除，记录写入 CHANGELOG。
> AI 按概览表从上到下执行，一次只做一个，做完停止，等人工验收。批次范围由人工指定，见 WORKFLOW「批次模式」。
> 未排期的想法写文末「想法池」，确认要做时移入概览并从想法池删除。

## 概览（按执行顺序，从上到下）

| ID | 任务 | 类别 | 难度 | 依赖 |
|---|---|---|---|---|
| T-76 | 采集失败确认与过期降级 | 数据源/后端/前端 | 中 | — |
| T-77 | 快照数据集按日台账与退市识别 | 数据源/后端/前端 | 中 | T-76 |

## 数据源服务架构约定（长期遵守）

- 独立服务：`services/datasource/`，Python + FastAPI + akshare，独立进程与端口；不并入 Go 主应用。
- 数据隔离：服务独占写入 PostgreSQL `datasource` schema（全市场公共数据，不按用户分）；Go 主应用只读该 schema。两侧通过规范表结构对接，服务不可用不影响主应用查图与录入。
- 对外契约按「数据集」而非按「数据源」命名。消费方永远只认 `securities` / `daily_bars` / `limit_pool` / `free_float` 等规范数据集，不出现 `eastmoney` / `tushare` / `ths` 等源名。
- 源差异只活在 `Provider` 适配层内部：统一端口 `Capabilities()` + `Fetch(dataset, params)`，新增或替换源只加一个 adapter，不改主应用、不改其它源。
- 选源是服务内部行为：能力矩阵 + 优先级 + 回退链。仅调试入口允许临时钉源，正式读取不得指定源。
- 稳定性兜底（服务内实现）：超时、限速、重试、熔断；空/全零/条数骤降判 invalid 不写脏数据；原始响应归档可回放；规范数据集带 `schema_version`，适配层负责升级映射；每次采集写运行记录。
- 自由流通市值（条件 7）不在 akshare 覆盖内，由独立数据源适配提供（T-48 已实现：HTTP 东财 F10 优先，CSV/手工导入兜底；T-69 起改为股本变更时点模型）。
- 优先复用 akshare 现成接口，不做重复的筛选/推断：多数参数与需求 akshare 已有明确接口（如停复牌用 `stock_tfp_em`，返回代码/名称/停牌时间/停牌原因/预计复牌时间等），能直接取到的数据不自行从日线推断或二次筛选，确无接口时才自建适配。新增此类需求先查 akshare 文档再定实现。
- 数据字典与映射的唯一来源是 `docs/DATASETS.md`。字段语义、上游来源、转换规则、范围限制与 `schema_version` 都以它为准；表结构以 SPEC 为准。任何字段或映射改动必须按 WORKFLOW「数据字典与映射变更约定」升版本并追加变更记录，禁止就地抹改。

## 任务简报

**T-76 采集失败确认与过期降级**
- **目标**：给采集失败一条「后续处理」出口：按「数据集+日期」或整数据集人工确认、失败被后续成功自动清除、旧失败过期降级；健康页与详情页只显示未解决错误且带失败日期。本任务会改 `datasource.dataset_days` 表结构与 `GET /api/datasource/coverage` 契约，需同步 SPEC。
- **范围边界**：允许修改 `services/datasource/app/{schema.sql,ingestion.py}`（仅台账确认状态与重置）、`internal/{model/model.go,repository/datasource.go,service/datasource.go,handler/datasource.go}`、`frontend/src/{pages/*,components/*,api/*}`、`docs/SPEC.md`；禁止修改采集选源/回退、回填单元规划与调度判定语义。
- **关键约束**：`dataset_days` 增加 `acknowledged_at`、`ack_note`（幂等迁移，缺省 NULL/空）；同一 `dataset+date` 再次失败必须清空确认并重新激活；成功/无数据仍按现有优先级升级并清空错误码。`coverage` 增加 `last_error_date` 与已确认计数，`last_error_code` 只取「未确认失败」中最近一条；未确认失败超过 30 个交易日仍未成功即视为历史，不计入需关注、不置顶。接口 `POST /api/datasource/coverage/{dataset}/ack`（body `{date?, note?}`，省略 date 表示确认该数据集当前全部未解决失败）与 `DELETE /api/datasource/coverage/{dataset}/ack/{date}`（撤销）；非法数据集/日期 400，重复确认与撤销幂等。前端：健康行显示「失败日期 + 中文类别」并给「标记已处理」；详情页新增「失败处理」区，分「未解决 / 已确认」两段，支持逐日确认、全部确认、撤销与备注；确认仅影响判定与展示，不自动删数据行，旧记录清理另行排期。
- **验收标准**：造一条历史失败 → 健康页显示失败日期与类别；逐日确认与全部确认后不再计入需关注，详情页可见并列出已确认项；对该日期再次失败会重新激活；该日期后续成功自动清除；超过 30 个交易日的未确认失败不再置顶；重复确认/撤销幂等。
- **完成后**：停止等待验收。

**T-77 快照数据集按日台账与退市识别**
- **目标**：让快照数据集（`securities`）能回答「某日有多少票、当天新增/退市了哪些」，并把快照从「按日缺口」判定里彻底剥离。现状：`securities` 只做 `ON CONFLICT(code) DO UPDATE`，退市票永不消失且无标记；快照台账用哨兵日 `1970-01-01` 覆盖写，没有按日历史；健康页仍用「快照/不按日/待采集」这类日频话术展示。本任务会改 `datasource.securities` 表结构与 `coverage` 的快照语义，需同步 SPEC/DATASETS。
- **范围边界**：允许修改 `services/datasource/app/{schema.sql,ingestion.py,catalog.py}`（仅快照写入与台账）、`internal/{model/model.go,repository/datasource.go,service/datasource.go,handler/datasource.go}`、`frontend/src/{pages/*,components/*,api/*,lib/datasets.ts}`、`docs/{SPEC.md,DATASETS.md}`；禁止修改采集选源/回退与日频数据集（daily_bars/limit_pool/free_float/suspension）语义。
- **关键约束**：`securities` 增加 `first_seen_at`、`last_seen_at`、`retired_at`；全量快照通过现有校验（行数下限、无骤降）后：命中票更新 `last_seen_at`、清空 `retired_at`（重新出现即恢复），未命中且原本活跃的票写 `retired_at`（保留行，不物理删除），新增票写 `first_seen_at`；校验不通过时不打退市标记。快照改为写按日台账（`date`=采集日，`rows`=当日活跃票数；失败写 `failed`），删除/迁移哨兵行 `1970-01-01`，使快照也能走 T-76 的失败确认。`coverage` 对快照不再计算天数/缺口，改为返回 `snapshot_date`、`snapshot_rows`、`snapshot_added`、`snapshot_retired`、`last_snapshot_at`，`status` 只区分正常/需更新/失败/采集中；`daily_bars` 覆盖率分母与选股 universe 一律改用活跃票（`retired_at IS NULL`）。前端：健康行快照态显示「最近快照 日期 时间 · N 只（+A / -R）」，去掉近 7 日色块与「待采集」；详情页给快照卡与当日新增/退市列表（代码/名称），补齐历史仍禁用；`securities` `schema_version` 升版并记录。
- **验收标准**：采集一次快照后台账当日 `rows` 等于活跃票数，健康页显示快照日期、票数与新增/退市数，状态为正常；人为从上游响应中移除 N 只后重采，这 N 只 `retired_at` 有值、活跃数下降且详情页列出；再次出现时 `retired_at` 清空；每日台账与活跃数一致；快照失败写 `failed` 日行并可确认；`daily_bars` 覆盖率分母改为活跃票；不再产生哨兵日台账。
- **完成后**：停止等待验收。

## 想法池（未排期）

优先级：P0 最近就要 ｜ P1 中期 ｜ P2 长期 ｜ P3 视情况。确认要做时移入上方概览并从本池删除。

### 数据与自动化
- [P1] 通达信数据接入：下载/导入日线、涨停池等基础数据，落地为本地交易数据库
- [P2] 数据备份与恢复：PostgreSQL 定时备份、导出（T-19 已排期基础导出）

### 策略引擎
- [P1] 策略选股次日涨跌幅追踪：选股时逐票落库（当日命中票清单），次日收盘后自动回填这些票的涨跌幅，按策略聚合展示「当日选出 N 票、次日平均涨跌幅、胜率、样本数」。前置：SelectionService 目前只写聚合指标，需新增 selection_picks 明细表持久化命中票；回填挂在调度器「当日数据齐了」之后；样本不足需标记。T+1 收盘对收盘口径，胜率=正收益票数占比
- [P2] 策略参数版本化：参数变更也进入版本记录
- [P2] 策略历史统计：按策略维度聚合胜率、封板率均值、样本数
- [P3] 策略回测/对比视图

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
