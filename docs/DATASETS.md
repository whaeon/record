# DATASETS · 数据字典与上游映射

> 最后更新：2026-12-24
> 本文件是数据源规范数据集「字段语义、上游来源、转换规则、范围限制、schema_version」的唯一来源；表结构以 `docs/SPEC.md` 为准。
> 服务边界、数据集声明与跨层引用规则见 `docs/DATASOURCE.md`；变更留痕规则见 `docs/WORKFLOW.md`「数据字典与映射变更约定」。变更记录只增不改。
> 上游具体字段以各适配任务的实测响应为准：T-46 akshare 证券/日线（已完成，见 `docs/archive/datasets/`），T-47 涨停池（已完成），T-48 自由流通（T-69 改为股本变更点），T-62 停复牌。

## 约定

- 数据集名：`securities` / `daily_bars` / `corporate_actions` / `minute_bars` / `limit_pool` / `limit_reason` / `free_float` / `suspension` / `indices` / `index_daily_bars` / `index_minute_bars` / `index_quotes`。`securities_memberships` 是 `securities` 的派生历史表（非独立上游数据集），见下文。
- 每个数据集 `schema_version` 独立编号，从 1 起整数递增。
- 时间一律 ISO8601 TEXT：日期 `YYYY-MM-DD`，时间戳带时区。唯一例外是 `minute_bars.ts`：`TIMESTAMPTZ`（分钟开始时间，`Asia/Shanghai`），用于 TimescaleDB 分块与压缩；见 SPEC「SQL 方言」。
- 金额单位：元；比率单位：百分数（如涨跌幅 5.23 表示 5.23%）。
- 上游源名不得进入表结构；上游字段只在「上游来源」列出现。
- 变更类型枚举：新增字段 / 字段改名 / 语义变更 / 类型或单位变更 / 上游字段变更 / 范围限制变更 / 废弃字段 / 文档澄清。

## 采集契约

数据集清单、是否自动采集、齐全判据与展示元数据的唯一来源是 datasource 服务的数据集声明（`services/datasource/app/{catalog.py,contract.py}`，通过 `GET /contract` 与 `GET /metadata` 暴露）；字段含义与 API 契约见 `docs/SPEC.md`「数据源服务」，跨层边界与维护清单见 `docs/DATASOURCE.md`。本文件不复制契约字段表、数值阈值或当前缺省值；新增数据集必须同时补齐 datasource 数据集声明与本文件的字段字典，否则服务启动断言失败。

---

## securities · 证券基础

**用途**：提供非 ST、非次新、主板等筛选所需的基础属性。
**快照语义**：`securities` 无 date 列，每次采集是全量快照；服务按采集日写 `dataset_days`（`rows`=当日活跃票数），并通过快照差集维护 `first_seen_date` / `retired_date`。未出现在通过校验的快照中的活跃代码标记退市，保留行；默认查询、覆盖率分母与选股只用活跃票。
**更新频率**：每日一次或按需刷新。
**范围限制**：覆盖沪深京全部 A 股；实测约 5583 支。上交所按「主板A股 / 科创板」分接口，深交所「A股列表」，北交所单独接口。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| code | TEXT PK | 证券代码 | —— | `stock_info_sh_name_code` / `stock_info_sz_name_code` / `stock_info_bj_name_code` 的证券代码 | 6 位代码，去市场前后缀 |
| name | TEXT | 证券简称 | —— | 同上接口的证券简称/A股简称 | 原样 |
| board | TEXT | 板块 | —— | 深交所 `板块` 字段 + 代码前缀派生 | 深交所按「创业板」→gem 否则 main；沪市按接口（主板A股→main / 科创板→star）；北交所→bse；其余按代码前缀兜底 |
| list_date | TEXT | 上市日期 | —— | 各交易所接口的上市日期字段（沪：`上市日期`；深：`A股上市日期`；京：`上市日期`） | 归一为 YYYY-MM-DD |
| is_st | BOOLEAN | 是否 ST | —— | 名称派生 | 证券简称含 `ST`（忽略空格、大小写）判定 |
| first_seen_date | TEXT | 首次进入股票池日期 | —— | 派生（入库逻辑） | 该代码第一次出现在快照中的日期；之后不再变 |
| last_seen_date | TEXT | 最近出现在快照的日期 | —— | 派生（入库逻辑） | 每次快照命中即更新 |
| retired_date | TEXT | 退市/移出股票池日期 | —— | 派生（入库逻辑） | 通过校验的快照中未出现、且此前活跃的代码写入该日期；再次出现时清空 |
| schema_version | INTEGER | 该行适用字典版本 | —— | 派生 | 写入时取当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | 采集时刻 ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-12 | 3 | 新增字段 | first_seen_date / last_seen_date / retired_date | 新增股票池存活期字段，用于识别新增与退市；由入库逻辑维护，不来自上游 | 无需上游变更（本地快照差集） | T-77 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ akshare 交易所列表接口；反映实测响应 | akshare 实测（`docs/archive/datasets/securities-2026-12-02.json`） | T-46 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## securities_memberships · 股票池区间（T-93）

**用途**：回答「某历史日期的股票池是什么、当时叫什么名字/什么板块/是否 ST」。`securities` 只保留当前维度，本表保存有效期区间与区间内属性。
**来源**：不是独立上游数据集，由 `securities` 每日快照派生（diff 开/关区间），历史部分由一次性迁移按 `first_seen_date` / `list_date` / `retired_date` 生成。
**更新频率**：每次通过校验的 `securities` 快照之后。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| code | TEXT | 证券代码 | —— | 快照 `代码` | 6 位去前缀 |
| valid_from | TEXT | 区间起始日（含） | —— | 快照采集日 / 迁移时 `max(first_seen_date, list_date)` | YYYY-MM-DD |
| valid_to | TEXT，可空 | 区间结束日（不含） | —— | 退出（或属性变化）的快照采集日 / 迁移时 `retired_date` | NULL 表示仍在池内；必须大于 `valid_from` |
| name | TEXT | 区间内证券简称 | —— | 快照 `名称` | 原样；变化即开新区间 |
| board | TEXT | 板块 | —— | 快照 `板块` | `main` / `gem` / `star` / `bse` |
| list_date | TEXT，可空 | 上市日 | —— | 快照 `上市日期` | YYYY-MM-DD |
| is_st | BOOLEAN | 是否 ST | —— | 快照名称判定 | 原样 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前 1 |
| fetched_at | TEXT | 写入时间 | —— | 派生 | 区间开启日 |

**消费方**：`securities` 供搜索/回填规划/覆盖率；选股与回测按输入日期查本表 as-of（历史日还原当时属性、保留已退市代码）。
**区间规则**：新代码开区间；`name`/`board`/`list_date`/`is_st` 任一变化 → 旧区间在当日关闭、当日开新区间；代码从快照消失 → 当日关闭；无变化不写。同一天内开又关的区间会被删除，不留零长度区间。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-13 | 1 | 初始定义 | 全部 | 新增派生表：`code/valid_from/valid_to/name/board/list_date/is_st/schema_version/fetched_at`；PK `(code, valid_from)`；`valid_to` 为 NULL 表示有效 | 迁移实测：5,583 只全部生成初始区间；as-of 计数 2010-01-04=1,517 / 2015-06-01=2,503 / 2020-01-02=3,537 / 2026-12-11=5,583；同快照重复同步产生 0 条新行 | T-93 |

---

## daily_bars · 全市场日线

**用途**：提供振幅、最高价、涨幅、股价、涨停价判定所需的全市场日线。
**更新频率**：每交易日盘后。
**范围限制**：当日采集优先走腾讯批量（`qt.gtimg.cn`，约 20 只/批，盘后返回当日收盘快照）→ 新浪批量（`hq.sinajs.cn`，约 20 只/批，需带 Referer）→ 全市场快照（`stock_zh_a_spot_em`）兜底；历史区间/补齐走新浪日线（历史深度大，实测可回溯多年），东财备源受 push2 限流影响。腾讯/新浪批量仅覆盖「当前交易日快照」，请求历史区间或快照日期与请求日期不一致时返回 `out_of_range` 交给历史源；请求范围无数据时返回 `out_of_range`，空响应不当作有效数据。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 快照 `date` / 腾讯批量时间戳（当日）/ 新浪批量 `日期`（当日）/ 新浪日线 `date` / 东财 `日期` | 归一 YYYY-MM-DD；批量源日期须等于请求日期，否则整行丢弃 |
| code | TEXT | 证券代码 | —— | 快照 `代码` / 腾讯批量 `代码` / 新浪批量 symbol / 派生（按代码补 sh/sz/bj 前缀请求后去前缀） | 6 位去前缀 |
| open | DOUBLE | 开盘价 | 元 | 快照 `今开` / 腾讯批量 `今开` / 新浪批量 `今开` / 新浪日线 `open` / 东财 `开盘` | 原样 |
| high | DOUBLE | 最高价 | 元 | 快照 `最高` / 腾讯批量 `最高` / 新浪批量 `最高` / 新浪日线 `high` / 东财 `最高` | 原样 |
| low | DOUBLE | 最低价 | 元 | 快照 `最低` / 腾讯批量 `最低` / 新浪批量 `最低` / 新浪日线 `low` / 东财 `最低` | 原样 |
| close | DOUBLE | 收盘价 | 元 | 快照 `最新价` / 腾讯批量 `当前价` / 新浪批量 `当前价` / 新浪日线 `close` / 东财 `收盘` | 原样（盘后即当日收盘） |
| pre_close | DOUBLE | 昨收 | 元 | 快照 `昨收` / 腾讯批量 `昨收` / 新浪批量 `昨收` / 派生 | 快照与批量源直取；新浪日线无昨收列，按区间前一日 close 链式补；东财取 `昨收`（若有）否则前一日 close |
| pct_chg | DOUBLE | 涨跌幅 | % | 快照 `涨跌幅` / 腾讯批量 `涨跌幅` / 东财 `涨跌幅` / 派生 | 快照、腾讯、东财直取；新浪批量与新浪日线按 (close-pre_close)/pre_close*100 计算，保留 4 位 |
| volume | DOUBLE | 成交量 | 股 | 快照 `成交量`（手）/ 腾讯批量 `成交量`（沪深/创业板手，科创板股）/ 新浪批量 `成交量`（股）/ 新浪日线 `volume`（股）/ 东财 `成交量`（手） | 快照、东财手×100；腾讯批量沪深/创业板手×100、科创板（68xxxx）本身为股；新浪原样 |
| amount | DOUBLE | 成交额 | 元 | 快照 `成交额` / 腾讯批量成交额（元）/ 新浪批量 `成交额`（元）/ 新浪日线 `amount` / 东财 `成交额` | 原样（元） |
| turnover | DOUBLE | 换手率 | % | 快照 `换手率`（百分数）/ 腾讯批量 `换手率`（百分数）/ 东财 `换手率`（百分数）/ 新浪日线 `turnover`（小数） | 快照、腾讯、东财原样；新浪日线×100 转为百分数；新浪批量无换手率列，置空；可空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本，三源共用 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**复权**：本表只存不复权原始价；除权除息/分红送转事件见 `corporate_actions`，回测与选股读取时按所选口径按需计算，不写回复权价。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-10 | 4 | 上游字段变更 | 全部 | 新增腾讯批量（`qt.gtimg.cn`）与新浪批量（`hq.sinajs.cn`）两个当日收盘快照源，作为盘后当日优先源；字段语义与单位不变，schema_version 由 3 升为 4 且三源共用 | 实测腾讯批量 `qt.gtimg.cn/q=sh600000`（盘后返回当日收盘、昨收、开高低、成交量/额、涨跌幅、换手率、时间戳；科创板成交量按股）；新浪批量文档字段（名称/今开/昨收/当前价/最高/最低/成交量/成交额/日期），本环境被 WAF 403，字段以官方返回结构登记；样本 `docs/archive/datasets/daily_bars-2026-12-10.json` | T-64 |
| 2026-12-10 | 3 | 上游字段变更 | 全部 | 新增当日全市场快照源 `stock_zh_a_spot_em`（一次请求覆盖全市场，字段语义不变）；历史/补齐仍走新浪（主）/东财（备） | akshare 实测（`stock_zh_a_spot_em` 返回 今开/最高/最低/最新价/昨收/涨跌幅/成交量/成交额/换手率） | T-58 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 新浪日线（主）/ 东财（备）；pre_close/pct_chg 派生规则明确；volume/turnover 单位换算明确 | akshare 实测（`docs/archive/datasets/daily_bars-2026-12-02.json`） | T-46 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## corporate_actions · 分红送转/除权除息事件（T-151）

**用途**：提供分红、送股、转增的除权除息事件，供回测/选股按前复权或后复权口径调整价格、均线、区间与收益。
**更新频率**：低频事件；按需/回填按代码批拉取，不纳入每日自动采集（`default_scheduled=false`、`auto_backfill=false`），支持 `start`/`end` 区间过滤除权除息日。
**上游与范围限制**：akshare `stock_fhps_detail_em(symbol=code)`（东财数据中心-分红配股详情），返回单只股票全部报告期的分红送转历史。仅保留方案进度含「实施」、除权除息日有效且落在请求区间的记录；同一除权日多条实施记录按现金/送股/转增分别求和。上游缺失/范围外不推断、不伪造。
**单位换算**：上游现金分红比例、送股比例、转股比例均按每 10 股披露，入库统一除以 10 转为每股口径（元/股、股/股）。比例为空按 0 处理；三项均非正则不写入，避免生成无效复权事件。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT PK | 除权除息日 | —— | `除权除息日` | 归一 YYYY-MM-DD；为空/未实施/范围外丢弃 |
| code | TEXT PK | 证券代码 | —— | 请求参数 `code` | 6 位去前缀 |
| report_period | TEXT | 报告期 | —— | `报告期` | 归一 YYYY-MM-DD；同一事件合并时取最新报告期；可空 |
| cash_dividend | DOUBLE | 每股现金分红（税前） | 元/股 | `现金分红-现金分红比例` | `max(值,0)/10`，保留 6 位；空值 0 |
| bonus_shares | DOUBLE | 每股送股 | 股/股 | `送转股份-送股比例` | `max(值,0)/10`，保留 6 位；空值 0 |
| transfer_shares | DOUBLE | 每股转增 | 股/股 | `送转股份-转股比例` | `max(值,0)/10`，保留 6 位；空值 0 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前 1 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**复权语义**：事件比率 `r = (前收 - cash_dividend) / (前收 × (1 + bonus_shares + transfer_shares))`，其中前收取该除权除息日前一交易日不复权收盘价；前收缺失、比率非正或参数非法的事件跳过，不生成虚假复权。前复权以运行结束日为锚点，对除权日之前的日期乘以后续事件比率；后复权对除权日及之后乘以前述比率的倒数；`none` 保持原始价。详细计算与消费见 `docs/SPEC.md`。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-24 | 1 | 初始定义 | 全部 | 新增数据集 `corporate_actions`：`date/code/report_period/cash_dividend/bonus_shares/transfer_shares/schema_version/fetched_at`；按代码批回填、除权日范围过滤、实施记录每 10 股转每股 | akshare 1.20.73 `stock_fhps_detail_em(symbol='600000')` 返回列 `报告期/业绩披露日期/送转股份-送转总比例/送转股份-送股比例/送转股份-转股比例/现金分红-现金分红比例/现金分红-现金分红比例描述/.../方案进度/.../除权除息日`；实测 `2025-12-31` 行 `现金分红-现金分红比例=4.20`、`方案进度=实施分配`、`除权除息日=2026-07-16`（即 10 派 4.20 元）；样本 `docs/archive/datasets/corporate_actions-2026-12-24.json` | T-151 |

---

---

## minute_bars · 全市场 1 分钟 K 线（T-90 / T-91）

**用途**：分钟级回看与回测；后续 5/15/30/60 分钟周期由 1 分钟聚合派生。日线仍以上游日线为权威，不用分钟反推。
**更新频率**：盘中由数据源服务后台线程轮询全市场快照（09:15–11:32、12:58–15:02），按分钟聚合并即时入库（T-91）；收盘后按 `date+code` 对账补缺。上游分钟 K 线历史（腾讯 mkline / 东财 1 分钟，仅保留数个交易日）只用于对账与一次性抢救（T-90）。
**范围限制**：新浪 `quotes.sina.cn/cn/api/json_v2.php/CN_MarketDataService.getKLineData?symbol=sh600000&scale=1&datalen=1023` 每股返回最近 1023 个分钟点（约 4 个交易日），有真实 OHLCV **和逐分钟成交额**，**覆盖北交所**（`bj` 前缀）；实测 `datalen` 超过 1023 返回 null。腾讯 `ifzq.gtimg.cn/appstock/app/kline/mkline?param=sh600000,m1,,800` 约 800 点（约 3 个交易日），有 OHLCV 但**没有逐分钟成交额**；不覆盖北交所。东财 `stock_zh_a_hist_min_em(period="1")` 约 5 个交易日，有成交额但分钟 `开盘` 恒为 0。三源都只覆盖数日，窗口外日期无数据 → `out_of_range`，不伪造。东财 push2 限流严重，因此抢救顺序为 **新浪 → 腾讯 → 东财**。本服务要求调用方显式提供 `codes` 批次，禁止无代码的全市场单次请求；一次 `fetch` 覆盖一个日期区间 × 一批代码，已入库的 `(code, ts)` 幂等覆盖。
**存储**：TimescaleDB hypertable，按 `ts` 每天分块，按 `code` 分段压缩；行内不存 `fetched_at`（采集时间记在 `fetch_runs` 与原始快照 spool）。
**抢救入口**：数据源容器内运行 `python -m app.rescue_minute --days 3 --batch-size 30 --interval 0.2`。脚本按 `daily_bars` 当日实际交易代码找缺口（`minute_bars` 该日不足 200 根视为缺口），按批补 SH/SZ 与北交所（新浪覆盖 `bj`），可重跑、已齐代码自动跳过；`--bse` 才把北交所纳入；`--codes` 可只补指定代码，`--min-bars 1000` 可强制重写已有代码。窗口外更早的交易日（2026-12-03/04/07）上游已无数据或只剩尾盘（12-07 仅 13:48 之后），按整日口径不采用，健康页如实显示缺失，不做补造。2026-12-08 已用新浪分钟 K 线整日补回（5,579 只、平均 229 根、5,180 只 ≥200 根；单只成交量/成交额与当日日线完全一致）。
**盘中聚合**：一次轮询取一只票的最新价与「当日累计」成交量/成交额。`open`/`close` 取该分钟首/末样本最新价，`high`/`low` 取样本极值（10–15 秒采样，是真实分钟区间的近似，不放大也不平滑）；`volume`/`amount` = 本分钟末累计值 − 上一分钟末累计值，当日首分钟以 0 起算（含开盘集合竞价量）；无成交量的分钟不写行；跨分钟缺口后的一根以自身首样本为基线（宁可少记，不重复计缺口）。
**快照源**：东财 `stock_zh_a_spot_em`（主，1 请求）→ 新浪 `stock_zh_a_spot_sina` → 腾讯 `qt.gtimg.cn`（按活跃票 800 一批）。三源共用熔断与限流预算；`volume` 统一折算为股（东财/腾讯为手，科创板腾讯本身就是股；新浪为股），`amount` 为元。
**抢救源**：新浪分钟 K 线（`sina_minute`，覆盖北交所、带成交额）→ 腾讯 mkline（快、无成交额、不覆盖北交所）→ 东财（限流）。北交所补采因此不再依赖东财 push2。
**对账**：收盘后比较当日实际 bar 数与期望值（当日 95 分位 bar 数，下限 200，容忍 2 根），缺口按批用上游分钟 K 线补；补不到的缺口如实保留，不伪造。`dataset_days.rows` 与当日实际行数一致。
**复权**：只存不复权原始价；复权因子独立维护，回测时按需复权。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 东财 `时间` 前 10 位 / 腾讯 `time` 前 8 位 | 归一 YYYY-MM-DD；与 `ts` 的上海日期一致 |
| ts | TIMESTAMPTZ | 分钟开始时间 | —— | 东财 `时间`（`YYYY-MM-DD HH:MM:SS`）/ 腾讯 `YYYYMMDDHHMM` | 原样保留分钟边界，标记 `Asia/Shanghai`；不向前/向后平移 |
| code | TEXT | 证券代码 | —— | 请求参数 `codes` | 6 位去前缀 |
| open | DOUBLE | 该分钟开盘价 | 元 | 盘中：该分钟首个快照最新价；抢救：腾讯 `open`（第 2 列）或东财 `开盘` | 盘中取首样本；腾讯原样；东财无真实分钟开盘，缺失/为 0 时取前一分钟 `收盘`，首分钟取当分钟 `收盘` |
| high | DOUBLE | 该分钟最高价 | 元 | 盘中：该分钟样本最大值；抢救：东财 `最高` / 腾讯 `high`（第 4 列） | 盘中取样本极值；抢救原样，缺失/为 0 时退化为 `close` |
| low | DOUBLE | 该分钟最低价 | 元 | 盘中：该分钟样本最小值；抢救：东财 `最低` / 腾讯 `low`（第 5 列） | 盘中取样本极值；抢救原样，缺失/为 0 时退化为 `close` |
| close | DOUBLE | 该分钟收盘价 | 元 | 盘中：该分钟末个快照最新价；抢救：东财 `收盘` / 腾讯 `close`（第 3 列） | 盘中取末样本；抢救原样，非正数行丢弃 |
| volume | DOUBLE | 该分钟成交量 | 股 | 盘中：当日累计成交量差分（东财/新浪/腾讯快照）；抢救：新浪 `volume`（股）/ 东财 `成交量`（手）/ 腾讯 mkline `volume`（沪深/创业板手，科创板股） | 盘中统一折算为股后差分；抢救：新浪原样，东财、腾讯沪深/创业板 ×100，腾讯科创板（68xxxx）原样 |
| amount | DOUBLE，可空 | 该分钟成交额 | 元 | 盘中：当日累计成交额差分；抢救：新浪 `amount` / 东财 `成交额`；腾讯 mkline 无此列 | 盘中按差分；新浪、东财原样；腾讯源为 NULL，不估算、不插值 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-13 | 1 | 初始定义 | 全部 | 新增数据集：`date/ts/code/open/high/low/close/volume/amount/schema_version`；PK `(code, ts)`；`ts` 为 TIMESTAMPTZ 显式例外；行内无 `fetched_at`；`amount` 可空（腾讯分钟线无成交额） | 东财实测 `stock_zh_a_hist_min_em(symbol='000001', period='1', adjust='')` 约 1205 点、覆盖 2026-12-07~2026-12-11，列 `时间/开盘/收盘/最高/最低/成交量/成交额/均价`；腾讯实测 `ifzq.gtimg.cn/appstock/app/kline/mkline?param=sz000001,m1,,800` 返回 800 点（2026-12-08 13:44~2026-12-11 15:00），列 `time/open/close/high/low/volume/{}/turnover`，无 amount；样本 `docs/archive/datasets/minute_bars-2026-12-11.json` | T-90 |
| 2026-12-13 | 1 | 范围限制变更 | 全部 | 补回 2026-12-08 整日（新浪窗口约 1023 根 ≈ 4 个交易日）；剩余缺失仅 12-03/04/07，12-07 上游只有 13:48 之后，按整日口径不采用 | 实测 12-08：5,579 只、1,279,271 行、平均 229 根/只、5,180 只 ≥200 根；000001 分钟量/额与日线完全一致（140,808,508 股 / 1,720,923,539 元）；无重复行 | T-96 |
| 2026-12-13 | 1 | 上游字段变更 | 全部（新增源） | 新增抢救源 `sina_minute`（`quotes.sina.cn` 1 分钟 K 线，1023 根、覆盖北交所、带成交额），抢救顺序改为 新浪 → 腾讯 → 东财；字段语义不变 | 实测 `bj920001` 返回 148 根 2026-12-11 的分钟线（含 amount），`sh600000`/`sz000001` 各 1023 根覆盖 12-07~12-11；`datalen=2000` 返回 null | T-96 |
| 2026-12-13 | 1 | 上游字段变更 | open/high/low/close/volume/amount | 新增盘中聚合路径：由全市场快照（东财 spot_em / 新浪 spot_sina / 腾讯 qt.gtimg.cn）的「最新价 + 当日累计成交量/成交额」按分钟聚合；字段语义与单位不变，`amount` 在腾讯快照缺失时为差分不可用而留空 | 东财限流时新浪可取 5,579 只；2026-12-11 收盘快照的累计成交量与 `daily_bars` 逐只一致（000001 175,003,913 股、600000 66,600,903 股、688981 64,200,428 股） | T-91 |
| 2026-12-13 | 1 | 文档澄清 | volume | 明确腾讯 `volume` 单位随板块不同：科创部（68xxxx）已是股，沪深/创业板为手；规范化时沪深/创业板 ×100、科创部原样 | 腾讯 mkline 实测 2026-12-11：`688981` 原始合计 64,200,428 = 日线成交量（股）；`600000` 原始合计 666,009 ×100 = 日线成交量；与日线 `volume` 对照确定 | T-90 |

---

## limit_pool · 涨停 / 炸板 / 跌停池

**用途**：提供涨停、炸板、跌停、连板数，供连板<3 与封板统计使用；大盘全景优先使用本数据集的涨停池/跌停池，跌停池缺失的日期才按板块比率推算。主应用选股统计对没有 `failed` 行的历史日期（如同花顺回退源）会用日线 OHLC 按涨停价口径补算炸板，不写回本数据集；有上游 `failed` 行的日期仍以本数据集为准。
**更新频率**：每交易日盘后。
**范围限制**：东财三池仅覆盖近期交易日（实测 2026-12 正常，2020/2026-01 返回空）；空结果按 `out_of_range` 处理，不当作有效空数据。三路上游（涨停/炸板/跌停）任一失败不吞其余两路，失败信息写入 `meta.partial_errors`；三路全空才 `out_of_range`。同花顺数据中心 `limit_up_pool` / `lower_limit_pool` 作为历史回退源（优先级 `akshare → ths_limit`）：东财 `out_of_range` 时回退，可回补 2025-12-15 起的历史交易日，只写涨停/跌停（`failed` 与 `industry` 留空，不推断），分页取全；超出同花顺覆盖范围仍记 `no_data`（不写行、不判作业失败）。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 请求参数（非上游列） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | 三池 `代码` / 同花顺池 `code` | 6 位去前后缀 |
| status | TEXT | 状态 | —— | 派生（来源接口） | 涨停池→limit_up；炸板池→failed；跌停池→limit_down；同代码多池并存时取 `limit_down > limit_up > failed`；同花顺回退只有 limit_up / limit_down |
| limit_price | DOUBLE | 涨停价 / 跌停价 | 元 | 炸板池 `涨停价`；涨停池无此列；跌停池无此列；同花顺 `latest` | 炸板池直取；涨停池按 `limit_price(pre_close, board)` 由涨跌幅反推前收计算；跌停池取 `最新价`（即收盘价）；同花顺涨停/跌停池均取 `latest` |
| close | DOUBLE | 收盘价 | 元 | 三池 `最新价` / 同花顺 `latest` | 原样 |
| pct | DOUBLE | 涨跌幅 | % | 三池 `涨跌幅` / 同花顺 `change_rate` | 原样 |
| consecutive_count | INTEGER | 连板数 / 连续跌停数 | 板 | 涨停池 `连板数`；跌停池 `连续跌停`；同花顺 `high_days` | 对应池直取；炸板池无此列，留空；同花顺由 `首板`/`N天M板` 解析 M，跌停留空 |
| industry | TEXT，可空 | 所属行业 | —— | 三个池的 `所属行业` | 原样；上游无「涨跌停原因」字段，不编造；同花顺历史回退行留空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-15 | 6 | 范围限制变更 | 全部 | 历史日期增加同花顺回退源（`akshare → ths_limit`，分页取全）；同花顺行 `limit_price=latest`、`close/pct` 取 `latest/change_rate`、`consecutive_count` 解析 `high_days`、`failed/industry` 留空；schema_version 5→6；已有东财行保持 5，字段语义一致可混读 | 实测同花顺 `limit_up_pool` / `lower_limit_pool` 2026-11-04 返回 116 / 10 行；样本 `docs/archive/datasets/limit_pool-ths-2026-11-04.json` | —（同花顺历史回退） |
| 2026-12-12 | 4 | 范围限制变更 | 全部 | 范围限制补充：历史按交易日逐日请求；超出上游窗口的 `out_of_range` 由采集编排记 `dataset_days.status=no_data`（不写行、不判作业失败）；字段语义与映射不变 | 实测 `2024-01-02`/`2024-01-03` 三池均空、记 `no_data` 且写入 0 行；`2026-12-04`/`2026-12-07` 正常返回 121/116 行 | T-72 |
| 2026-12-13 | 5 | 新增字段 | industry | 新增 `industry`（所属行业），来自三个池的 `所属行业`；schema_version 4→5；历史行未回填为 NULL | akshare 实测 `stock_zt_pool_em`/`stock_zt_pool_zbgc_em`/`stock_zt_pool_dtgc_em` 均含 `所属行业` 列 | T-101c |
| 2026-12-12 | 3 | 新增字段/语义变更 | status、limit_price、consecutive_count | 新增 `status='limit_down'`（东财跌停池）；跌停行 `limit_price=close`、`consecutive_count=连续跌停`；同代码多池并存按 `limit_down > limit_up > failed` 取最终状态 | akshare 实测 `stock_zt_pool_dtgc_em(date='20261211')` 返回 6 行，列含 `连续跌停`；样本 `docs/archive/datasets/limit_pool-2026-12-11.json` | T-68 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 东财涨停池/炸板池；涨停池缺涨停价（由涨跌幅反推）、炸板池缺连板数（留空） | akshare 实测（`docs/archive/datasets/limit_pool-2026-12-02.json`） | T-47 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## limit_reason · 涨跌停原因（T-102）

**用途**：为涨停/跌停清单提供原因与涨停类型；东财三个池没有该字段，故单独成表。
**更新频率**：每交易日盘后（随 `limit_pool` 调度）。
**范围限制**：同花顺数据中心按日期查询，历史可回补（实测 2026-11-20 起均有数据）；未收盘/未发布返回 total=0，按合法空结果处理（`empty_ok=true`，只写运行记录）。跌停池上游没有原因字段，`reason` 留空，不做推断。
**数据源调研结论（T-102）**：东财三个池（涨停/炸板/跌停）只有「涨停统计/连板数/封板时间」，无原因；交易所公告与龙虎榜没有结构化的「涨停原因」字段，需逐条解析公告文本，不可靠。同花顺数据中心 `limit_up_pool` 的 `reason_type` 是唯一可直接取到的结构化原因，故采用它；同一接口的 `limit_type`（换手板/一字板）顺带入库。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 请求参数（非上游列） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | 涨停池/跌停池 `code` | 6 位去前后缀 |
| status | TEXT | 状态 | —— | 派生（来源接口） | 涨停池→limit_up；跌停池→limit_down |
| reason | TEXT，可空 | 涨跌停原因 | —— | 涨停池 `reason_type` | 原样（「+」分隔的题材/事件串）；跌停池无此字段，留空 |
| limit_type | TEXT，可空 | 涨停类型 | —— | 涨停池 `limit_up_type` | 原样（换手板/一字板等）；跌停池无此字段，留空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前 1 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-14 | 1 | 初始定义 | 全部 | 新增数据集 `limit_reason`（同花顺），一行一只票一天，主键 `(date, code)` | 实测 `limit_up_pool?date=20261211` 返回 57 行含 `reason_type`/`limit_up_type`；`lower_limit_pool` 返回 6 行无原因字段 | T-102 |

---

## securities_industry · 行业映射（T-102）

**用途**：为个股详情、搜索结果、涨跌停清单提供「所属行业」；`securities` 只有交易所板块，没有行业。
**维护方式**：`python -m app.sync_industry`（`--dry-run` 只打印统计）。拉申万《个股行业分类变动历史》与巨潮《申万行业分类标准》，按 code 覆盖更新；两份文件都成功才写库，重复执行幂等；按月刷新即可。
**覆盖**：实测 5,583 只活跃票全部有行业（131 个二级行业）。
**说明**：本表是维度表，不是行情数据集，不参与 `dataset_days` 缺口判定，也没有 `schema_version`（字段稳定）。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| code | TEXT | 证券代码（主键） | —— | 申万文件 `symbol` | 6 位补零 |
| industry | TEXT | 行业名称 | —— | 申万行业分类树 `类目名称` | 取二级（`分级=2`）名称，去掉重名后缀 Ⅰ/Ⅱ/Ⅲ |
| source | TEXT | 来源标记 | —— | 派生 | 固定 `sw_2021` |
| fetched_at | TEXT | 同步时间 | —— | 派生 | ISO8601（UTC） |

**变更记录**

| 日期 | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|
| 2026-12-14 | 初始定义 | 全部 | 新增维度表 `securities_industry` | 申万分类文件 5,946 只票、巨潮分类树 512 个类目；活跃票覆盖 100% | T-102 |

---

## 通达信导入 · 日线与分钟线（T-107）

**用途**：从 Windows 通达信客户端导出 `vipdoc/<market>/lday/<market><code>.day`、`vipdoc/<market>/minline/<market><code>.lc1|.lc5`，上传后写入 `daily_bars` / `minute_bars`，用于补齐自动采集缺失的历史。
**上传**：`POST /uploads`（Go 代理 `/api/datasource/uploads`），支持多文件与 ZIP；只识别 `.day` / `.lc1` / `.lc5`，文件名必须是 `sh|sz|bj` + 6 位代码，且代码区间须与该市场一致（`sh0000xx` 等指数代码、放错目录的文件一律拒绝并记 `market mismatch`）。
**写入策略**：日线默认只补缺（已有 `(date, code)` 不覆盖），可选覆盖；分钟线按 `(code, ts)` 覆盖。

**日线 `.day` 记录（32 字节，小端）**

| 偏移 | 类型 | 字段 | 转换 |
|---|---|---|---|
| 0 | uint32 | 日期 | YYYYMMDD → `YYYY-MM-DD` |
| 4/8/12/16 | uint32 | 开/高/低/收 | ÷100（元） |
| 20 | float32 | 成交额 | 元 |
| 24 | uint32 | 成交量 | 股 |
| 28 | uint32 | 保留 | 忽略 |

**分钟 `.lc1` / `.lc5` 记录（32 字节，小端）**

| 偏移 | 类型 | 字段 | 转换 |
|---|---|---|---|
| 0 | uint16 | 日期 | 年=`值//2048+2004`，月=`(值%2048)//100`，日=`(值%2048)%100` |
| 2 | uint16 | 时间 | 时=`值//60`，分=`值%60`（Asia/Shanghai） |
| 4/8/12/16 | float32 | 开/高/低/收 | 元 |
| 20 | float32 | 成交额 | 元 |
| 24 | uint32 | 成交量 | 股（已对账，见下） |
| 28 | uint32 | 保留 | 忽略 |

**前收与涨跌幅**：日线不存前收；解析时取文件内上一行收盘，首行查库内前一交易日收盘，查不到则跳过该行（记 `no_prev_close`），不写 0 或猜测值。`pct_chg = (close - pre_close) / pre_close × 100`。`turnover` 留空。
**版本**：行内 `schema_version` 取该数据集当前字典版本（`daily_bars`=4、`minute_bars`=1），表示该行已按当前口径入库；TDX 二进制映射自身的版本（当前 1）记在 `import_jobs.detail.mapping_version`，不占用字典版本号。
**校验**：价格 > 0、`low ≤ open/close ≤ high`（容差 1 分）、日期合法、分钟时间在 09:15–15:05；非法行跳过并计数，不写半张表。
**单位对账（已完成）**：用真实样本 `sh600222.day` + `sh600222.lc1`（2026-09-07~10-23，29 个交易日）逐日对比，分钟成交量求和 / 日线成交量 = **1.000**，确认通达信分钟成交量单位为「股」，按原值写入，不乘 100。样本与对账明细见 `docs/archive/datasets/tdx-upload-2026-12-14.json`。
**分区**：日线写入前按年份确保 `daily_bars` 分区存在（与自动采集同一逻辑），历史文件可以回填到已有分区之前的年份。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-14 | daily_bars 4 / minute_bars 1 | 上游字段变更 | 全部 | 新增通达信上传映射（`.day` / `.lc1` / `.lc5`），写入 `daily_bars` / `minute_bars`；字段语义与版本不变，仅新增一个上游来源 | 通达信公开二进制格式 | T-107 |
| 2026-12-14 | daily_bars 4 / minute_bars 1 | 文档澄清 | volume | 分钟成交量单位由「待确认」明确为「股」；实测 `sh600222` 29 个交易日分钟量求和与日线量比值为 1.000 | 真实样本 `sh600222.day` + `sh600222.lc1`，明细 `docs/archive/datasets/tdx-upload-2026-12-14.json` | T-107 |

---

## free_float · 自由流通股本变更点

**用途**：提供自由流通股本与总股本变更点，支持自由流通市值/换手与总市值条件；市值与自由流通换手按目标交易日派生。
**更新频率**：每日盘后按截至日刷新（无变更时成功写入 0 行）；历史补齐按区间一次性拉取。
**范围限制**：akshare 不覆盖；采用独立源，HTTP 优先（东财 F10），CSV/手工导入兜底。有界区间（同时给 `start` 与 `end`）允许 0 个变更点，按成功 0 行处理；只给单边或无参数时仍要求覆盖市场（≥500 行），否则 `out_of_range`。区间补齐按一次请求拉取整段变更点，并给区间内每个自然日（截至今天）写一条 `dataset_days.success`，`rows` 为该日生效的变更点数。
**口径要求**：`free_float_shares` 指自由流通口径，`total_shares` 指总股本，两者分列存储，禁止互相冒充或用自由流通股本推算总股本；`free_float_mktcap`、`total_mktcap`、`free_float_turnover` 不落库。

**存储模型**
- grain 为 `(code, effective_date)`，存自由流通股本与总股本变更点；`effective_date` 为上游股本记录的生效日（`END_DATE`）。
- 读取某目标日时，按 `effective_date <= 目标日` 取每 code 最新一条：
  - 自由流通市值 = `free_float_shares × 当日 close`（元，四舍五入 2 位）
  - 总市值 = `total_shares × 当日 close`（元，四舍五入 2 位，读取时换算为亿元）
  - 自由流通换手率 = `当日 volume / free_float_shares × 100`（%）
- 与行情换手率 `daily_bars.turnover`（流通口径）分别命名，不混用。

**两种来源的口径差异**
- HTTP（东财 F10，`eastmoney_ff`）：`RPT_F10_EH_EQUITY`，`IS_USE=1`，每行取 `END_DATE` 作为 `effective_date`、`FREELIQCI_SHARES` 作为 `free_float_shares`、`TOTAL_SHARES` 作为 `total_shares`。`date` 参数为截至快照（每 code 最新一条）；`start` / `end` 或空参数为区间/全历史模式，返回窗口内全部变更点。
- CSV（`csv_free_float`）：列 `effective_date,code,free_float_shares`（兼容旧表头 `date` 作为变更日；可选 `total_shares` 列）；同样支持 `date` 截至快照与 `start/end` 区间。只提供股本，不产出市值/换手。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| effective_date | TEXT | 股本变更生效日 | —— | HTTP `END_DATE`；CSV `effective_date` / 旧 `date` | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | `SECURITY_CODE` / CSV `code` | 6 位去前后缀 |
| free_float_shares | BIGINT | 自由流通股本 | 股 | HTTP `FREELIQCI_SHARES`；CSV `free_float_shares` | 原样；单位统一为股；空/≤0 丢弃 |
| total_shares | BIGINT，可空 | 总股本 | 股 | HTTP `TOTAL_SHARES`；CSV 可选 `total_shares` | 原样；≤0 或缺失置空（不用自由流通股本补） |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-18 | 5 | 新增字段 | total_shares | 新增总股本字段（可空），与自由流通股本同表分列；用于派生总市值 `total_shares × close`，不用自由流通股本推算 | 东财 F10 `RPT_F10_EH_EQUITY` 同响应返回 `TOTAL_SHARES`（实测 688781=1,000,000,000、688727=452,219,600）；样本 `docs/archive/datasets/free_float-2026-12-18.json` | 本次 |
| 2026-12-12 | 4 | 范围限制变更 | 全部 | 有界区间（`start`+`end`）原要求至少 1 行、空结果抛 `out_of_range` → 允许 0 行并按成功 0 行处理；字段语义与映射不变 | 股本变更点稀疏，短窗口可能确实无变更；上游 `result=null` 表示窗口内无股本记录 | T-72 |
| 2026-12-12 | 3 | 语义变更 | 全部 | 每日市值快照 `(date, code)` → 股本变更点 `(code, effective_date)`；`free_float_mktcap` 不再落库，改由读取时 `shares × 当日 close` 派生；新增自由流通换手派生口径；CSV 同步为变更点语义；旧每日数据不迁移（可重采），启动检测旧 `date` 列整表重建 | 实测 `RPT_F10_EH_EQUITY` 的 `END_DATE` 为逐次股本变更生效日（600000 多条记录），样本 `docs/archive/datasets/free_float-2026-12-12.json` | T-69 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 东财 F10 自由流通股本（HTTP）+ CSV 股本导入（兜底）；明确 free_float_mktcap=shares×close，CSV 不产出市值 | 实测见 `docs/archive/datasets/free_float-2026-12-02.json`（600000 自由流通 12.44B vs 总股本 33.3B） | T-48 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## suspension · 停复牌信息

**用途**：提供「当日是否停牌」的真实状态，供个股详情卡片展示停牌标记。停牌判定直接取上游停复牌信息，不从日线推断。
**更新频率**：每交易日盘后（与其它数据集同批次）。
**范围限制**：上游按请求日期返回该日期前后仍在停牌中的公告（实测 2023-01-05 返回 1167 条、最早开始 2022-12-26；2010 年请求最早开始 2012-02-22；请求 2024-01-02 可正确取到 2023-12 停牌、2024-01 复牌的个股），不是只返回当前列表，因此历史可按日回填。「当日无停牌」是合法状态，返回空结果按成功处理（区别于 limit_pool 的空结果即 out_of_range）。适配层以响应中最早的 `停牌时间` 为可回答窗口起点：请求日早于该起点抛 `out_of_range`，由采集编排记 `dataset_days.status=no_data`（不写行、不判失败）；窗口内无匹配记录按成功 0 行处理。历史结果受上游保留窗口限制，不保证与当日实时快照完全一致。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 请求参数（非上游列） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | `代码` | 6 位去前后缀 |
| name | TEXT | 证券名称 | —— | `名称` | 原样 |
| suspend_start | TEXT | 停牌开始日 | —— | `停牌时间` | 归一 YYYY-MM-DD |
| suspend_end | TEXT | 停牌截止日 | —— | `停牌截止时间` | 归一 YYYY-MM-DD，可空 |
| suspend_duration | TEXT | 停牌期限 | —— | `停牌期限` | 原样（如「停牌一天」「连续停牌」） |
| reason | TEXT | 停牌原因 | —— | `停牌原因` | 原样 |
| market | TEXT | 所属市场 | —— | `所属市场` | 原样（如「上交所主板」） |
| resume_date | TEXT | 预计复牌日 | —— | `预计复牌时间` | 归一 YYYY-MM-DD，可空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**口径**：仅保留「当日处于停牌中」的记录（`suspend_start <= date` 且 `suspend_end` 为空或不早于 `date`）。上游返回的其它记录（未来开始、已结束）丢弃，使表成为按日的干净停牌快照。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-12 | 2 | 范围限制变更 | 全部 | 范围限制补充：上游按日期返回历史公告，历史可按日回填；以响应内最早 `停牌时间` 为窗口起点，请求日早于起点抛 `out_of_range`（记 `no_data`），窗口内无停牌按成功 0 行；字段语义与映射不变 | 实测 `stock_tfp_em(date=20230105)` 返回 1167 条、最早开始 2022-12-26；`20100104` 最早开始 2012-02-22；`20240102` 取到 2023-12-21 停牌、2024-01-04 复牌的 000801 | T-72 |
| 2026-12-10 | 1 | 初始定义 | 全部 | —— | akshare `stock_tfp_em`（东财停复牌信息）实测 | T-62 |

---

## indices · 核心宽基指数清单（T-139）

**用途**：登记核心宽基指数清单，使用带市场前缀的 `symbol`（`sh/sz/bj`）与股票代码隔离。
**更新频率**：每日或按需；清单为内置核心列表（非上游接口）。
**范围限制**：首批 9 个核心宽基：`sh000001` 上证指数、`sz399001` 深证成指、`sz399006` 创业板指、`sh000300` 沪深300、`sh000905` 中证500、`sh000852` 中证1000、`sh000688` 科创50、`bj899050` 北证50、`sh000016` 上证50。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 采集日期 | —— | 请求参数/北京日期 | YYYY-MM-DD |
| symbol | TEXT | 带市场前缀指数代码 | —— | 内置核心清单 | `sh/sz/bj` + 6 位代码；不与股票表混用 |
| name | TEXT | 指数名称 | —— | 内置核心清单 | 原样 |
| market | TEXT | 市场前缀 | —— | `symbol` 前缀 | `sh` / `sz` / `bj` |
| sort_order | INTEGER | 展示排序 | —— | 内置核心清单 | 10/20/…/90 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 1 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-23 | 1 | 初始定义 | 全部 | 新增核心指数清单数据集（带市场前缀 symbol，独立于股票清单） | 内置核心指数清单；实测 9 个 symbol 均可取到日线/分钟/报价 | T-139 |

---

## index_daily_bars · 核心指数日线（T-139）

**用途**：核心宽基指数历史日线。
**更新频率**：每日盘后；支持区间/全历史回填。
**范围限制**：akshare `index_zh_daily_sina` 返回各指数全部历史日线，但盘后更新存在指数间延迟（实测 2026-12-24 17:34 时 `sz399001`/`sz399006` 仍停在 12-23，其余 7 个已到 12-24）；单日/近期缺失日改用同源新浪指数分钟线（`scale=1` 最近 1023 根，至少 200 根完整当日分钟）聚合当日开高低收/成交量兜底，不足 200 根或窗口外不聚合、不伪造；`amount` 上游不提供，固定留空 `NULL`；`pre_close`/`pct_chg` 由按日期排序后的前一根 close 派生（首行 pct_chg=0）；实测 9 个指数合并历史 44,262 行（1990-12-19 起至最新）。单日请求要求该日应有数据的核心指数全部返回（已上市且未在源端缺失），缺任一指数整体 `out_of_range` 失败等待重试，避免部分成功写库后不再补采。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | `date` | YYYY-MM-DD |
| symbol | TEXT | 带市场前缀指数代码 | —— | 目标指数 | `sh/sz/bj` + code |
| open/high/low/close | DOUBLE PRECISION | 开高低收 | 点 | `open/high/low/close` | 原样 |
| pre_close | DOUBLE PRECISION | 前收盘 | 点 | 上游前一行 `close` 派生 | 首行等于 close |
| pct_chg | DOUBLE PRECISION | 涨跌幅 | % | 派生 | `(close-pre_close)/pre_close*100`，首行 0 |
| volume | DOUBLE PRECISION | 成交量 | 股 | `volume` | 原样 |
| amount | DOUBLE PRECISION，可空 | 成交额 | 元 | 上游未提供 | 固定 `NULL`，不估算 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 2 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-24 | 2 | 范围限制变更 | 全部 | 新增盘后延迟兜底：单日/近期缺失日用完整新浪指数分钟线（≥200 根）聚合当日 OHLCV；单日请求要求该日应有核心指数全部返回，缺任一整体失败重试；字段语义不变 | 实测 2026-12-24 17:34 `index_zh_daily_sina` 仅 7/9 个指数含当日，`sz399001`/`sz399006` 停在 12-23；同日新浪分钟线每指数 239 根（09:31–15:00）且成交量与日线一致；此前 2026-12-23 采集成功仅存 7/9 行并被跳过 | —（T-139 修复） |
| 2026-12-23 | 1 | 初始定义 | 全部 | 新增独立指数日线数据集；按 symbol 建键，避免与股票 daily_bars 代码冲突 | 实测 `akshare.index_zh_daily_sina('sh000300')` 返回 date/open/high/low/close/volume；样本 `docs/archive/datasets/indices-2026-12-23.json` | T-139 |

---

## index_minute_bars · 核心指数 1 分钟线（T-139）

**用途**：核心宽基指数 1 分钟 OHLCV 与成交额，用于指数分时/后续展示与计算。
**更新频率**：每日盘后调度采集；窗口内可回填，窗口外记 `no_data`。
**范围限制**：新浪 `CN_MarketDataService.getKLineData`（`scale=1`，`datalen=1023`）每指数约最近 1023 根 1 分钟线（约 4 个交易日）；超出窗口无数据 `out_of_range`；`ts` 为 Asia/Shanghai 分钟开始时间。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | `day` 日期部分 | YYYY-MM-DD |
| ts | TIMESTAMPTZ | 分钟开始时间 | —— | `day` | 解析 `YYYY-MM-DD HH:MM:SS`，Asia/Shanghai |
| symbol | TEXT | 带市场前缀指数代码 | —— | 目标指数 | `sh/sz/bj` + code |
| open/high/low/close | DOUBLE PRECISION | 开高低收 | 点 | `open/high/low/close` | 原样 |
| volume | DOUBLE PRECISION | 成交量 | 股 | `volume` | 原样 |
| amount | DOUBLE PRECISION，可空 | 成交额 | 元 | `amount` | 缺失留空，不估算 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 1 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-23 | 1 | 初始定义 | 全部 | 新增独立指数分钟线数据集（symbol + ts 主键，不写股票 minute_bars） | 实测新浪指数分钟接口返回约 1023 根（含 amount）；样本 `docs/archive/datasets/indices-2026-12-23.json` | T-139 |

---

## index_quotes · 核心指数最新报价快照（T-139）

**用途**：提供核心指数盘中/最新点位、涨跌幅、成交量额与行情时间，供小程序首页核心指数展示。
**更新频率**：每日调度/按需刷新；不做历史回填。
**范围限制**：腾讯批量报价 `qt.gtimg.cn`，按内置 9 个指数 symbol 一次批量请求；快照只代表请求时点最新行情；请求日期与报价日期不一致时 `out_of_range`；字段 30 为 `YYYYMMDDHHMMSS`，成交量字段 6 为手（×100 转股），成交额字段 37 为万元（×10000 转元）。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 快照日期 | —— | 字段 30 日期 / 请求日期 | YYYY-MM-DD |
| symbol | TEXT | 带市场前缀指数代码 | —— | 响应 key `v_<symbol>` | `sh/sz/bj` + code |
| name | TEXT | 指数名称 | —— | 字段 1 | 原样 |
| price / pre_close / open / high / low | DOUBLE PRECISION | 最新点位/昨收/开/高/低 | 点 | 字段 3/4/5/33/34 | 原样 |
| pct_chg | DOUBLE PRECISION | 涨跌幅 | % | 字段 32 | 原样 |
| volume | DOUBLE PRECISION | 成交量 | 股 | 字段 6 | ×100 |
| amount | DOUBLE PRECISION | 成交额 | 元 | 字段 37 | ×10000 |
| quote_time | TEXT | 行情时间 | —— | 字段 30 | Asia/Shanghai ISO8601 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 1 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-23 | 1 | 初始定义 | 全部 | 新增指数最新快照数据集（独立于股票 quote，不进入股票表） | 实测腾讯 `qt.gtimg.cn` 9 个指数返回 87-88 字段；样本 `docs/archive/datasets/indices-2026-12-23.json` | T-139 |

---

## fetch_runs 说明

`fetch_runs` 不属规范行情数据集，无独立字段字典；其字段语义见 SPEC「datasource schema / fetch_runs」。字段定义变更时同步 SPEC，并在此登记一条「文档澄清」或相应变更类型记录以保持可追溯。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |
