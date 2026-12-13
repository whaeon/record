# QUEUE · 任务队列

> 最后更新：2026-12-13
> 本文件只放未完成任务与未排期想法。任务完成后，概览行和简报块一并删除，记录写入 CHANGELOG。
> AI 按概览表从上到下执行，一次只做一个，做完停止，等人工验收。批次范围由人工指定，见 WORKFLOW「批次模式」。
> 未排期的想法写文末「想法池」，确认要做时移入概览并从想法池删除。

## 概览（按执行顺序，从上到下）

| ID | 任务 | 类别 | 难度 | 依赖 |
|---|---|---|---|---|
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
- [P2] 历史强制重采优化：历史日无全市场快照，逐股重采很慢（实测 6 分钟），评估限制范围或改用区间 K 线
- [P2] 快照节奏验证：东财恢复后确认盘中 10 秒节奏与全市场覆盖率，评估新浪慢快照下的降级体验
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
