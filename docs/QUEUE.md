# QUEUE · 任务队列

> 最后更新：2026-12-13
> 本文件只放未完成任务与未排期想法。任务完成后，概览行和简报块一并删除，记录写入 CHANGELOG。
> AI 按概览表从上到下执行，一次只做一个，做完停止，等人工验收。批次范围由人工指定，见 WORKFLOW「批次模式」。
> 未排期的想法写文末「想法池」，确认要做时移入概览并从想法池删除。

## 概览（按执行顺序，从上到下）

| ID | 任务 | 类别 | 难度 | 依赖 |
|---|---|---|---|---|
| T-95 | 连接预算修复（数据健康页卡死/掉登录） | 基础设施 | 中 | — |
| T-91 | 分钟快照轮询与 1 分钟聚合 | 数据源 | 高 | — |
| T-92 | 采集前置校验、强制重采 diff、台账自愈与健康页一致 | 数据源 | 中 | — |
| T-93 | 股票池区间/事件存储与历史属性 | 数据源 | 中 | — |
| T-94 | 日线分区与近 2 年热存 + Parquet 冷归档 | 数据源 | 中 | — |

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

### T-95 连接预算修复（数据健康页卡死/掉登录）

- **背景**：数据健康页经常加载缓慢或显示「服务未连接」，并发稍高还会被踢回登录页。排查结论：数据库连接被打爆 + 连接池自锁。
- **根因**：
  1. `timescale/timescaledb-ha:pg16` 的 initdb 把 `max_connections` 写成 25（旧 `postgres:16` 是 100），T-90 换镜像后连接预算骤降。
  2. 每个已认证请求由 `WithUserSchema` 借一条连接、持有到请求结束；`DatasourceRepository` 又全部直接用 `r.db` 再借一条，一个请求吃两条。
  3. 连接池此前无上限；加了上限后「每条请求两条连接」会让池在并发达到上限时互相等待：持有连接者等第二条连接，永远等不到 → 整个 API 卡死到重启。
  4. 超连接时 `loadUser` 把任何错误都当 `errUnauthorized`，返回 401，前端据此清会话，表现为「莫名掉登录」。
  5. 数据源服务每次操作新建一条连接且不设上限，与主应用抢 25 个名额。
- **改动**：
  1. compose 显式 `-c max_connections=100`。
  2. 主应用连接池 `MaxOpenConns(40)` / `MaxIdleConns(10)` / 空闲 5 分钟回收。
  3. `DatasourceRepository` 全部改用 `q(ctx, r.db)`，让每个请求只占一条连接（顺带消除 `SearchStocks` 里参数 `q` 与辅助函数重名）。
  4. 认证：`sql.ErrNoRows` 才算未登录（401），其它错误 503 `database_unavailable`，不清会话。
  5. 数据源服务 `db.connect` 加 8 路并发上限（按线程可重入计数，嵌套调用不会自锁）。
- **验收标准**：
  - 并发 80 个 `/api/datasource/coverage` 全部 200，无超时、无 401。
  - 停掉数据库时 `/api/me` 返回 503 `database_unavailable`（不是 401）。
  - 数据健康页加载正常、速度回到几十毫秒；日志无 `too many clients`。
  - SPEC 记录连接预算与「每请求一条连接」约定。

### T-91 分钟快照轮询与 1 分钟聚合

- **目标**：在数据源服务内新增后台采集循环：交易时段按自适应间隔拉全市场快照，原始快照先落本地 spool，再聚合成 `minute_bars`（1 分钟）；收盘后对账补缺。同步改 SPEC「运行形态」「数据源服务 API」与 DATASETS `minute_bars` 上游映射。
- **范围边界**：
  - 允许修改：`services/datasource/app/**`（新增采集循环、spool 写入、聚合、config、health/routing 暴露）；`services/datasource/requirements.txt`；`docs/SPEC.md`；`docs/DATASETS.md`；`docs/archive/datasets/`。
  - 禁止修改：`daily_bars` / `securities` 等既有字段语义；主应用 Go 计算逻辑；前端页面。
  - 禁止操作：盘中轮询与历史回填同时压同一上游；把原始快照长期全量写入 PostgreSQL。
- **关键约束**：
  1. 采集循环在 datasource 进程内独立线程运行；交易时段（含 9:25 开盘集合竞价、14:57–15:00 收盘集合竞价）轮询，非交易时段停止。
  2. 起步间隔 15 秒；按成功率自适应：连续成功且无 429 才降到 10 秒；出现限流立即退避到 30 秒并切源；当前间隔、最近成功/失败、熔断/限流状态经 `/healthz` 或 `/routing` 可查。
  3. 全市场快照优先东财 `stock_zh_a_spot_em`，失败切 Sina / 腾讯；复用 `SourceRouter` 的熔断、限速、退避；与回填共用上游预算，交易时段回填让路。
  4. 原始快照先写本地 spool（按天目录、压缩），保留 30 天；聚合失败可离线重算；spool 不进 PostgreSQL。
  5. 聚合规则：以分钟开始时间标记；`open`=首样本最新价、`high`/`low`=样本极值、`close`=末样本、`volume`/`amount` 按相邻样本累计值差分；停牌/无成交跳过；1 分钟 bar 幂等 upsert。
  6. 盘后对账：按 `date+code` 比较应有/实际分钟数，缺口用源分钟 K 线（保留窗口内）补；补不到记入健康指标，不伪造数据。
- **验收标准**：
  - 交易时段内（或模拟时段）`minute_bars` 行数随时间增长；收盘后当日覆盖 ≥ 活跃票数 × 0.9。
  - `/routing` 或 `/healthz` 可见当前采样间隔、最近成功/失败、熔断/限流状态。
  - 人为制造上游失败时：退避生效、切源、不产生请求风暴；spool 文件存在且可离线重算。
  - 人为删除某只股票某几分钟后，盘后对账能在窗口内补回。
  - 重复聚合不产生重复行；`dataset_days` 行数与该日实际行数一致。
  - 非交易时段不产生轮询请求（日志/计数可验证）。

### T-92 采集前置校验、强制重采 diff、台账自愈与健康页一致

- **目标**：修复「数据库已有数据仍显示缺失/失败、已补齐或休市日期仍被重复采集、旧错误长期残留」。采集前先查库；强制重采做新旧 diff 且新数据完整才覆盖；台账以 canonical 表实际数据自愈；健康页以数据库实际行数为准。同步改 SPEC 的采集/覆盖契约。
- **范围边界**：
  - 允许修改：`internal/service/{scheduler.go,datasource.go,auto_backfill.go}`；`internal/repository/datasource.go`；`internal/handler/datasource.go`；`internal/model/model.go`；`internal/db/schema.sql`；`services/datasource/app/ingestion.py`；`frontend/src/{api/datasource.ts,pages/Datasource.tsx,components/dataset-health.tsx}`；`docs/SPEC.md`。
  - 禁止修改：`daily_bars` 字段语义；选股、回测计算逻辑。
  - 禁止操作：自动删除有数据的 canonical 行；用不完整新数据覆盖旧数据。
- **关键约束**：
  1. 采集前置校验：按数据集/日期查 canonical 实际数据；已齐则跳过并记 `skipped / already complete`，不请求上游；手动/重试默认遵守，另有显式「强制重采」。
  2. 强制重采：先读旧数据 → 拉新 → 完整性校验 → 新增/修改/删除 diff；仅当新数据通过完整性校验时才删除旧行；不完整保留旧数据并记失败；diff 统计写入采集记录。
  3. 休市日期不写/删除 `dataset_days` 行，保留 `fetch_runs` 审计。
  4. 失败保留窗口改为 15 个自然日：窗口外且无数据的失败删除台账行；有数据的修成 `success` 并清空 `last_error_code` 与确认字段。
  5. 台账自愈：canonical 有数据但台账缺失/失败时按实际行数修成 `success`；启动、回填成功、健康页读取前各触发一次轻量对账。
  6. 健康页：近 7 个交易日以 canonical 实际行数覆盖台账；有数据显示成功，真正无数据且失败才显示失败/缺失；休市日不计缺失。
- **验收标准**：
  - 构造「canonical 有数据、台账 failed」的日期，健康页显示有数据，台账被修正为 `success`。
  - 重复点击采集/重试时，已齐数据集不再请求上游（日志与 `fetch_runs` 无新记录）。
  - 强制重采返回新增/更新/删除计数；人为让上游返回不完整数据时旧数据保留、记录失败。
  - 休市日期不再生成台账行；`fetch_runs` 保留审计。
  - 超过 15 个自然日且无数据的失败台账被删除；有数据的被修正。
  - `go test ./...`、`go vet ./...`、`gofmt`、前端构建通过。

### T-93 股票池区间/事件存储与历史属性

- **目标**：把股票池从「当前一行」升级为「有效期区间 + 历史属性」，支持任意历史日期的股票池与名称/板块/ST/上市日回溯；`securities` 保留为最新维度。先做本地库诊断，再迁移。同步改 SPEC 与 DATASETS。
- **范围边界**：
  - 允许修改：`services/datasource/app/{schema.sql,ingestion.py,catalog.py,contract.py}`；`internal/repository/datasource.go`；`internal/service/{selection.go,backtest.go}`（仅在需要 as-of 股票池时读取区间表）；`internal/db/schema.sql`；`docs/{SPEC.md,DATASETS.md}`。
  - 禁止修改：既有 `daily_bars` 字段语义；前端页面（本任务不做区间浏览 UI）。
  - 禁止操作：直接删除 `securities` 或旧数据；未备份就迁移。
- **关键约束**：
  1. 新增 `securities_memberships(code, valid_from, valid_to, name, board, list_date, is_st, schema_version, fetched_at)`，PK `(code, valid_from)`；`valid_to` 为 NULL 表示仍有效；查询 `valid_from <= d AND (valid_to IS NULL OR valid_to > d)`。
  2. 每日快照做 diff：新增开区间、退出关区间、属性变化关旧开新、无变化不写；同一代码多次进出产生多个区间。
  3. 迁移：先用现有 `first_seen_date` / `last_seen_date` / `retired_date` 生成初始区间；诊断重复 code / 旧按日副本并输出报告；迁移脚本幂等，迁移前备份。
  4. `securities` 仍维护当前维度；搜索/选股默认用活跃票，历史 as-of 查询用区间表。
  5. 不改变 `securities` 现有字段与活跃口径。
- **验收标准**：
  - 迁移后 `securities_memberships` 行数、区间边界与 `securities` 生命周期一致（抽样核对）。
  - 任意历史日期查询股票池，结果与按 `first_seen/last_seen/retired` 推导一致。
  - 构造新增/退出/改名/ST 变化，次日快照后正确开/关区间；无变化不新增行。
  - 重复执行迁移幂等，不产生重复区间。
  - 迁移前备份存在；诊断报告列出重复 code / 旧副本（若有）。
  - `go test ./...`、`gofmt`、datasource 镜像构建通过。

### T-94 日线分区与近 2 年热存 + Parquet 冷归档

- **目标**：把 `daily_bars` 改为按年分区；保留当前年 + 前 2 个自然年热存，更早分区导出 Parquet 并可随时取回；建立归档清单。同步改 SPEC。
- **范围边界**：
  - 允许修改：`services/datasource/app/schema.sql`；新增归档/恢复脚本或服务入口；`internal/**`（仅归档状态与读取路径最小适配）；`docker-compose.yml`（备份/归档目录）；`docs/SPEC.md`。
  - 禁止修改：`daily_bars` 字段语义；选股、回测计算逻辑。
  - 禁止操作：未校验就删除分区；把归档文件排除在备份之外。
- **关键约束**：
  1. `daily_bars` 改为 `PARTITION BY RANGE (date)`（按年），主键含分区键；旧表迁移为分区表，数据不丢。
  2. 归档：导出超过 2 年的年份到 `./archive/daily_bars/year=YYYY.parquet`，校验行数/日期范围/校验和后 detach 删除分区；manifest 表记录 `dataset/period/path/rows/min/max/checksum/created_at`。
  3. 取回：提供按年把 Parquet 重新导入临时表或经 DuckDB 查询的路径；取回不覆盖热数据。
  4. 归档目录纳入备份；不删除任何归档文件。
  5. 分区与查询路径保持兼容：现有按日期/代码查询不变。
- **验收标准**：
  - `daily_bars` 为分区表，按年分区存在；数据行数与迁移前一致。
  - 构造 3 年数据，归档最老年份后 PG 只剩当前年 + 前 2 年；Parquet 文件存在且行数一致。
  - manifest 记录完整；按年取回后数据与归档前一致。
  - 现有 `GET /api/stocks/{code}/bars`、回测查询不受影响。
  - `go test ./...`、`gofmt`、datasource 镜像构建通过。

## 想法池（未排期）

优先级：P0 最近就要 ｜ P1 中期 ｜ P2 长期 ｜ P3 视情况。确认要做时移入上方概览并从本池删除。

### 数据与自动化
- [P1] 北交所分钟线补采：东财 push2 限流缓解后用 `python -m app.rescue_minute --bse` 补 8xx/4xx/92x 代码
- [P2] 分钟线长期体积治理：压缩/分区之外的冷归档与按需回算（与 T-94 日线归档分开评估）
- [P1] 通达信数据接入：下载/导入日线、涨停池等基础数据，落地为本地交易数据库
- [P2] 数据备份与恢复：PostgreSQL 定时备份、导出（T-19 已排期基础导出）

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
