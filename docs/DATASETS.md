# DATASETS · 数据字典与上游映射

> 最后更新：2026-12-02
> 本文件是数据源规范数据集「字段语义、上游来源、转换规则、范围限制、schema_version」的唯一来源；表结构以 `docs/SPEC.md` 为准。
> 变更留痕规则见 `docs/WORKFLOW.md`「数据字典与映射变更约定」。变更记录只增不改。
> 上游具体字段以各适配任务的实测响应为准：T-46 akshare 证券/日线（已完成，见 `docs/archive/datasets/`），T-47 涨停池（已完成），T-48 自由流通市值。

## 约定

- 数据集名：`securities` / `daily_bars` / `limit_pool` / `free_float`。
- 每个数据集 `schema_version` 独立编号，从 1 起整数递增。
- 时间一律 ISO8601 TEXT：日期 `YYYY-MM-DD`，时间戳带时区。
- 金额单位：元；比率单位：百分数（如涨跌幅 5.23 表示 5.23%）。
- 上游源名不得进入表结构；上游字段只在「上游来源」列出现。
- 变更类型枚举：新增字段 / 字段改名 / 语义变更 / 类型或单位变更 / 上游字段变更 / 范围限制变更 / 废弃字段 / 文档澄清。

---

## securities · 证券基础

**用途**：提供非 ST、非次新、主板等筛选所需的基础属性。
**更新频率**：每日一次或按需刷新。
**范围限制**：覆盖沪深京全部 A 股；实测约 5583 支。上交所按「主板A股 / 科创板」分接口，深交所「A股列表」，北交所单独接口。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| code | TEXT PK | 证券代码 | —— | `stock_info_sh_name_code` / `stock_info_sz_name_code` / `stock_info_bj_name_code` 的证券代码 | 6 位代码，去市场前后缀 |
| name | TEXT | 证券简称 | —— | 同上接口的证券简称/A股简称 | 原样 |
| board | TEXT | 板块 | —— | 深交所 `板块` 字段 + 代码前缀派生 | 深交所按「创业板」→gem 否则 main；沪市按接口（主板A股→main / 科创板→star）；北交所→bse；其余按代码前缀兜底 |
| list_date | TEXT | 上市日期 | —— | 各交易所接口的上市日期字段（沪：`上市日期`；深：`A股上市日期`；京：`上市日期`） | 归一为 YYYY-MM-DD |
| is_st | BOOLEAN | 是否 ST | —— | 名称派生 | 证券简称含 `ST`（忽略空格、大小写）判定 |
| schema_version | INTEGER | 该行适用字典版本 | —— | 派生 | 写入时取当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | 采集时刻 ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ akshare 交易所列表接口；反映实测响应 | akshare 实测（`docs/archive/datasets/securities-2026-12-02.json`） | T-46 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## daily_bars · 全市场日线

**用途**：提供振幅、最高价、涨幅、股价、涨停价判定所需的全市场日线。
**更新频率**：每交易日盘后。
**范围限制**：新浪日线历史深度大（实测可回溯多年）；东财备源受 push2 限流影响。请求范围无数据时返回 `out_of_range`，空响应不当作有效数据。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 新浪 `date`（主）/ 东财 `日期`（备） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | 派生（按代码补 sh/sz/bj 前缀请求后去前缀） | 6 位去前缀 |
| open | DOUBLE | 开盘价 | 元 | 新浪 `open` / 东财 `开盘` | 原样 |
| high | DOUBLE | 最高价 | 元 | 新浪 `high` / 东财 `最高` | 原样 |
| low | DOUBLE | 最低价 | 元 | 新浪 `low` / 东财 `最低` | 原样 |
| close | DOUBLE | 收盘价 | 元 | 新浪 `close` / 东财 `收盘` | 原样 |
| pre_close | DOUBLE | 昨收 | 元 | 派生 | 新浪无昨收列，按区间前一日 close 链式补；东财取 `昨收`（若有）否则前一日 close |
| pct_chg | DOUBLE | 涨跌幅 | % | 东财 `涨跌幅` / 派生 | 东财直取；新浪按 (close-pre_close)/pre_close*100 计算，保留 4 位 |
| volume | DOUBLE | 成交量 | 股 | 新浪 `volume`（股）/ 东财 `成交量`（手） | 东财手×100 统一为股；新浪原样 |
| amount | DOUBLE | 成交额 | 元 | 新浪 `amount` / 东财 `成交额` | 原样 |
| turnover | DOUBLE | 换手率 | % | 新浪 `turnover`（小数）/ 东财 `换手率`（百分数） | 新浪×100 转为百分数；东财原样；可空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 新浪日线（主）/ 东财（备）；pre_close/pct_chg 派生规则明确；volume/turnover 单位换算明确 | akshare 实测（`docs/archive/datasets/daily_bars-2026-12-02.json`） | T-46 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## limit_pool · 涨停 / 炸板池

**用途**：提供涨停、炸板、连板数，供连板<3 与封板统计使用。
**更新频率**：每交易日盘后。
**范围限制**：上游仅覆盖近期交易日（实测 2026-12 正常，2020/2026-01 返回空）；空结果按 `out_of_range` 处理，不当作有效空数据。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 请求参数（非上游列） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | 涨停池/炸板池 `代码` | 6 位去前后缀 |
| status | TEXT | 状态 | —— | 派生（来源接口） | 涨停池→limit_up；炸板池→failed |
| limit_price | DOUBLE | 涨停价 | 元 | 炸板池 `涨停价`；涨停池无此列 | 炸板池直取；涨停池按 `limit_price(pre_close, board)` 由涨跌幅反推前收计算 |
| close | DOUBLE | 收盘价 | 元 | `最新价` | 原样 |
| pct | DOUBLE | 涨跌幅 | % | `涨跌幅` | 原样 |
| consecutive_count | INTEGER | 连板数 | 板 | 涨停池 `连板数` | 直取；炸板池无此列，留空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 东财涨停池/炸板池；涨停池缺涨停价（由涨跌幅反推）、炸板池缺连板数（留空） | akshare 实测（`docs/archive/datasets/limit_pool-2026-12-02.json`） | T-47 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## free_float · 自由流通股本 / 市值

**用途**：提供「自由流通市值 20–100 亿」条件所需字段。
**更新频率**：每日或按需刷新。
**范围限制**：akshare 不覆盖；采用独立源，HTTP 优先（东财 F10），CSV/手工导入兜底。
**口径要求**：`free_float_*` 指自由流通口径，禁止用普通流通市值冒充。

**两种来源的口径差异**
- HTTP（东财 F10，`eastmoney_ff`）：单交易日快照。自由流通股本取 `FREELIQCI_SHARES`（东财 F10 自由流通股本口径，`IS_USE=1`，取 `END_DATE<=date` 的最新一条）；自由流通市值 = 自由流通股本 × 当日收盘价（`RPT_VALUEANALYSIS_DET` 的 `CLOSE_PRICE`）。只覆盖当日有收盘价的可交易标的。
- CSV（`csv_free_float`）：区间导入，列 `date,code,free_float_shares`。只提供自由流通股本，`free_float_mktcap` 留空（无收盘价即不臆造市值）。适合源不可用时补齐股本。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 请求参数（非上游列） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | `SECURITY_CODE` / CSV `code` | 6 位去前后缀 |
| free_float_shares | BIGINT | 自由流通股本 | 股 | HTTP `FREELIQCI_SHARES`；CSV `free_float_shares` | 原样；单位统一为股 |
| free_float_mktcap | DOUBLE | 自由流通市值 | 元 | HTTP 派生；CSV 留空 | `free_float_shares × 当日 close`，四舍五入 2 位 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 东财 F10 自由流通股本（HTTP）+ CSV 股本导入（兜底）；明确 free_float_mktcap=shares×close，CSV 不产出市值 | 实测见 `docs/archive/datasets/free_float-2026-12-02.json`（600000 自由流通 12.44B vs 总股本 33.3B） | T-48 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## fetch_runs 说明

`fetch_runs` 不属规范行情数据集，无独立字段字典；其字段语义见 SPEC「datasource schema / fetch_runs」。字段定义变更时同步 SPEC，并在此登记一条「文档澄清」或相应变更类型记录以保持可追溯。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |
