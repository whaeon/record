# QUEUE · 任务队列

> 最后更新：2026-12-12
> 本文件只放未完成任务与未排期想法。任务完成后，概览行和简报块一并删除，记录写入 CHANGELOG。
> AI 按概览表从上到下执行，一次只做一个，做完停止，等人工验收。批次范围由人工指定，见 WORKFLOW「批次模式」。
> 未排期的想法写文末「想法池」，确认要做时移入概览并从想法池删除。

## 概览（按执行顺序，从上到下）

| ID | 任务 | 类别 | 难度 | 依赖 |
|---|---|---|---|---|
| T-67 | dataset_days 与覆盖度接口 | 数据源 | 中 | — |
| T-68 | limit_pool 增加跌停池 | 数据源 | 中 | T-67 |
| T-69 | free_float 改为股本变更时点模型 | 数据源/后端 | 高 | T-67 |
| T-70 | 后台回填作业框架 | 后端 | 高 | T-67 |
| T-71 | daily_bars 区间分批回填 | 数据源/后端 | 中 | T-70 |
| T-72 | limit_pool/suspension/free_float 历史补齐 | 数据源/后端 | 中 | T-70, T-68, T-69 |
| T-73 | 数据健康总览 | 前端 | 高 | T-67, T-70 |
| T-74 | 采集记录统一与错误归一化 | 前端/后端 | 中 | T-67, T-70 |
| T-75 | 数据集详情与数据浏览整合 | 前端 | 中 | T-73, T-74 |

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

**T-67 dataset_days 与覆盖度接口**
- **目标**：新增 `datasource.dataset_days` 每日数据集状态表与主应用 `GET /api/datasource/coverage`，为调度、健康页、补齐提供准确覆盖数据；改 SPEC 数据模型与接口契约。
- **范围边界**：允许修改 `services/datasource/app/{schema.sql,ingestion.py,api_datasets.py,catalog.py}`、`internal/{repository/datasource.go,service/datasource.go,handler/datasource.go,model/model.go}`、`docs/SPEC.md`；禁止修改 provider 字段映射与选股逻辑。
- **关键约束**：每次 fetch 结束按 `dataset + 日期` upsert 一行，成功空结果也写 `success, rows=0`；快照类（`securities`、切模型后的 `free_float`）用文档约定的哨兵日期；coverage 返回每数据集 `latest_date/earliest_date/days/recent_missing/last_success_at/last_error_code`，近 N 天缺口按内置交易日历算；查询走索引。
- **验收标准**：成功、失败、空结果三种情况都留痕；`suspension` 空结果在 coverage 中为 success 且 rows=0，不显示缺口；数据源服务不可达时 coverage 返回 503 且不影响主应用其它功能。
- **完成后**：停止等待验收。

**T-68 limit_pool 增加跌停池**
- **目标**：扩展 `limit_pool` 支持 `status='limit_down'`，把涨停、炸板、跌停收进同一数据集；改 SPEC 的 `limit_pool` 表与「大盘全景」口径、DATASETS 映射。
- **范围边界**：允许修改 `services/datasource/app/{schema.sql,provider/akshare_provider.py,catalog.py,ingestion.py}`、`internal/{repository/datasource.go,service/datasource.go,handler/{datasource.go,market.go},model/model.go}`、`frontend/src/{lib/datasets.ts,components/market-overview.tsx,pages/DatasourceData.tsx}`、`docs/{SPEC.md,DATASETS.md,archive/datasets/*}`；禁止修改选股十条件语义（`limit_down` 不参与 `is_limit_up`/`is_failed_limit`）。
- **关键约束**：schema CHECK 改为 `('limit_up','failed','limit_down')` 且旧库幂等迁移；跌停池取东财 `stock_zt_pool_dtgc_em(date)`，`close=最新价`、`limit_price=close`、`pct=涨跌幅`、`consecutive_count=连续跌停`；三路上游任一失败不吞其余两路，`meta.partial_errors` 留痕，全空才 `out_of_range`；`limit_pool` 升 schema_version 并补上游样本。
- **验收标准**：上游覆盖内某交易日 `status=limit_down` 返回非空；涨停/炸板/跌停并存且主键不冲突；选股两计数不变；大盘全景跌停家数与跌停池一致（无池数据日才回退价格反推并说明）。
- **完成后**：停止等待验收。

**T-69 free_float 改为股本变更时点模型**
- **目标**：把自由流通从「每日市值快照」改为「股本变更时点」模型，市值与自由流通换手率按当日收盘/成交量派生；改 SPEC 数据模型、DATASETS 映射、选股与个股接口读取口径。
- **范围边界**：允许修改 `services/datasource/app/{schema.sql,catalog.py,provider/{eastmoney_freefloat.py,csv_freefloat.py},ingestion.py,store.py}`、`internal/{repository/datasource.go,service/{selection.go,service.go,datasource.go},handler/{stocks.go,datasource.go},model/model.go}`、`frontend/src/{api/stocks.ts,lib/{stock-format.ts,datasets.ts},components/{stock-detail-card.tsx,stock-search-panel.tsx}}`、`docs/{SPEC.md,DATASETS.md,archive/datasets/*}`；禁止新增选股条件、改十条件公式；禁止保留旧每日表与新模型混读。
- **关键约束**：存储 grain 为 `(code, effective_date)` 且只存 `free_float_shares`，`free_float_mktcap` 不落库；按 `effective_date <= 目标日` 取每 code 最新一条；市值 = shares × 当日 close，自由流通换手 = volume / shares × 100；选股条件 7 结果口径与旧模型一致；个股详情/搜索新增 `free_float_turnover` 并保留行情 `turnover` 区分命名；CSV 兜底同步为股本变更点语义；「无变更」以成功 0 行记录；schema_version 递增，旧数据不迁移（可重采）并写清处理方式。
- **验收标准**：无历史每日快照时选股仍能按变更点算市值；个股详情同时返回流通口径与自由流通口径换手；`/api/datasource/data/free_float` 可按 code/日期读到变更点；SPEC/DATASETS 同步。
- **完成后**：停止等待验收。

**T-70 后台回填作业框架**
- **目标**：新增可持久化、可取消、可断点续跑的后台回填作业，替代同步阻塞的逐日回填；改 SPEC 的回填接口与数据模型。
- **范围边界**：允许修改 `internal/{db/schema.sql,model/model.go,repository/*,service/{datasource.go,scheduler.go},handler/datasource.go}`、`frontend/src/api/datasource.ts`、`docs/SPEC.md`；禁止修改采集 provider；作业表放用户 schema，不写 `datasource` schema。
- **关键约束**：状态 `pending/running/success/partial/failed/cancelled`，记录 from/to、dataset、params、总量/已完成、rows、当前单元、错误、时间；同一时刻只跑一个作业，不与自动采集并发压上游；每完成一个单元持久化进度；重启后按文档恢复（续跑或标记中断）；取消在单元边界生效，已写数据保留；旧 `POST /api/datasource/backfill` 同任务内删除。
- **验收标准**：创建后立即返回 id 且轮询可见进度；运行中取消后状态正确且已写行保留；重启后不产生重复行；数据源不可达时作业 failed 不卡 running。
- **完成后**：停止等待验收。

**T-71 daily_bars 区间分批回填**
- **目标**：用回填作业按「区间 + 代码批」拉历史日线，每批控制在代理超时内，覆盖近几个月到上游可覆盖范围。
- **范围边界**：允许修改 `internal/service/datasource.go`（作业执行器）、`services/datasource/app/provider/akshare_provider.py`（仅区间分批所需边界修正）、`docs/SPEC.md`；禁止修改日线字段语义与单位、当日快照路径。
- **关键约束**：每批 60–80 只（以实测 <120s 为准），`params={start,end,codes}`，批间走现有节流；区间首日 `pre_close` 保留现有回看；每批独立事务、幂等 upsert，失败批次可单独重试不拖垮整作业；进度按批记录。
- **验收标准**：100 只 × 近 3 个月跑通，抽查 `pre_close/pct_chg` 一致；全市场近 3 个月可后台完成、进度可见、失败批次可重试；重复运行不产生重复行。
- **完成后**：停止等待验收。

**T-72 limit_pool/suspension/free_float 历史补齐**
- **目标**：在回填作业框架内补齐其余核心数据集的历史，实际范围以上游可覆盖为准（涨停/跌停池可能只有近 1 个月）。
- **范围边界**：允许修改 `internal/service/datasource.go`、`services/datasource/app/{provider/*,ingestion.py}`、`docs/{SPEC.md,DATASETS.md}`（仅范围限制）；禁止修改字段语义。
- **关键约束**：`limit_pool`/`suspension` 按交易日历逐日拉取，上游 `out_of_range` 记为「该日无数据」而非整体失败；切模型后的 `free_float` 按股本变更点一次性拉取，不按日；逐日请求受现有节流；覆盖结果写 `dataset_days`。
- **验收标准**：选一个上游可覆盖区间，三类均能补齐并在 coverage 体现；超范围日标记无数据且不写脏行、不判作业失败；重复运行幂等。
- **完成后**：停止等待验收。

**T-73 数据健康总览**
- **目标**：用 `GET /api/datasource/coverage` 重做数据页，默认一眼看出「哪块缺、为什么、点什么」，替代前端用 runs 推算与分散入口。
- **范围边界**：允许修改 `frontend/src/{pages/*,components/*,api/{datasource,schedule}.ts,lib/datasets.ts,App.tsx}`、`docs/SPEC.md`（仅必要接口调整）；禁止修改后端采集逻辑。
- **关键约束**：每数据集一行展示最新日期、近 7 天覆盖、今日状态、最近成功、最近错误摘要；问题行置顶且主按钮唯一（重试今天/补齐历史/查看原因）；限流/熔断降为提示行；状态全部来自后端 coverage，不在前端推算；被替代的 `data-status-bar.tsx` 同任务删除。
- **验收标准**：正常、缺失、采集中、需关注四态可区分；「补齐历史」能发起 T-70 作业并看到进度；数据源不可用时降级提示不白屏。
- **完成后**：停止等待验收。

**T-74 采集记录统一与错误归一化**
- **目标**：把「定时调度」与「运行记录」合并为一条可下钻采集记录（会话→轮次→数据集步骤→fetch_run），并统一错误摘要。
- **范围边界**：允许修改 `frontend/src/{pages/{Scheduler,DatasourceRuns}.tsx,pages/*,components/*,api/*}`、`internal/handler/*`（仅必要聚合）、`docs/SPEC.md`；禁止修改采集与调度语义。
- **关键约束**：默认只展示失败/需关注，成功可展开；错误给中文摘要类别 + 建议动作，原始错误/回退链/raw 折叠可复制；步骤可展开到对应 fetch_run；合并后删除旧页面与导航项，不留死代码。
- **验收标准**：一次失败执行两步内定位到具体数据集与上游原因；重复入口消失；数据集/状态/日期筛选可用。
- **完成后**：停止等待验收。

**T-75 数据集详情与数据浏览整合**
- **目标**：把能力矩阵、测试连接、数据浏览、补齐入口收进「数据集详情」，导航从四个数据页收敛。
- **范围边界**：允许修改 `frontend/src/{pages/*,components/*,api/*,lib/datasets.ts,App.tsx}`、`docs/SPEC.md`；禁止修改后端契约（除 T-73/74 已定）。
- **关键约束**：详情展示用途、覆盖范围、源优先级（高级折叠）、最近运行；动作含采集今天、补齐历史、浏览数据（预筛选）；测试连接仅高级/调试可见；删除独立「数据源管理」页；前端标签优先取服务端契约，缺翻译时显示原名并提示。
- **验收标准**：从健康页任一数据集两次点击内完成看数据/补历史/重试；能力矩阵与测试连接仍可用但不在默认视野；无重复导航与残留页面。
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
