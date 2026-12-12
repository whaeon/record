# DATASETS · 数据字典与上游映射

> 最后更新：2026-12-12
> 本文件是数据源规范数据集「字段语义、上游来源、转换规则、范围限制、schema_version」的唯一来源；表结构以 `docs/SPEC.md` 为准。
> 变更留痕规则见 `docs/WORKFLOW.md`「数据字典与映射变更约定」。变更记录只增不改。
> 上游具体字段以各适配任务的实测响应为准：T-46 akshare 证券/日线（已完成，见 `docs/archive/datasets/`），T-47 涨停池（已完成），T-48 自由流通（T-69 改为股本变更点），T-62 停复牌。

## 约定

- 数据集名：`securities` / `daily_bars` / `limit_pool` / `free_float` / `suspension`。
- 每个数据集 `schema_version` 独立编号，从 1 起整数递增。
- 时间一律 ISO8601 TEXT：日期 `YYYY-MM-DD`，时间戳带时区。
- 金额单位：元；比率单位：百分数（如涨跌幅 5.23 表示 5.23%）。
- 上游源名不得进入表结构；上游字段只在「上游来源」列出现。
- 变更类型枚举：新增字段 / 字段改名 / 语义变更 / 类型或单位变更 / 上游字段变更 / 范围限制变更 / 废弃字段 / 文档澄清。

## 采集契约（机器可读）

数据源服务 `services/datasource/app/contract.py` 是「有哪些数据集、哪些自动采集、齐全怎么判」的唯一来源，通过 `GET /contract` 暴露（详见 SPEC「数据源服务」）。数值型阈值不在本文件重复登记，避免再次漂移；新增数据集必须同时补齐 `contract.py` 与本文件的字段字典，否则服务启动断言失败。

| 字段 | 含义 |
|---|---|
| `default_scheduled` | 是否纳入盘后自动采集；`SCHEDULE_DATASETS` 仅作显式覆盖 |
| `min_rows` | 当日齐全的绝对行数下限 |
| `coverage_of` / `coverage_ratio` | 相对覆盖要求：行数还须达到被引用数据集行数的指定比例 |
| `empty_ok` | 空结果是否合法；仅表示「允许空」，仍要求当日有成功采集记录 |
| `supports_range` | fetch 是否支持 `start` / `end` 区间 |
| `backfillable` | 是否允许历史补齐 |
| `snapshot` | 是否为无 date 列的全局快照（如 `securities`） |

- `empty_ok` 数据集必须同时令 `min_rows=0`；「从未采集」永远不算齐全。
- 契约在服务启动时断言与 `DATASETS` / `READ_SPECS` / `WRITE_SPECS` 一致，缺元数据直接失败。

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

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-10 | 4 | 上游字段变更 | 全部 | 新增腾讯批量（`qt.gtimg.cn`）与新浪批量（`hq.sinajs.cn`）两个当日收盘快照源，作为盘后当日优先源；字段语义与单位不变，schema_version 由 3 升为 4 且三源共用 | 实测腾讯批量 `qt.gtimg.cn/q=sh600000`（盘后返回当日收盘、昨收、开高低、成交量/额、涨跌幅、换手率、时间戳；科创板成交量按股）；新浪批量文档字段（名称/今开/昨收/当前价/最高/最低/成交量/成交额/日期），本环境被 WAF 403，字段以官方返回结构登记；样本 `docs/archive/datasets/daily_bars-2026-12-10.json` | T-64 |
| 2026-12-10 | 3 | 上游字段变更 | 全部 | 新增当日全市场快照源 `stock_zh_a_spot_em`（一次请求覆盖全市场，字段语义不变）；历史/补齐仍走新浪（主）/东财（备） | akshare 实测（`stock_zh_a_spot_em` 返回 今开/最高/最低/最新价/昨收/涨跌幅/成交量/成交额/换手率） | T-58 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 新浪日线（主）/ 东财（备）；pre_close/pct_chg 派生规则明确；volume/turnover 单位换算明确 | akshare 实测（`docs/archive/datasets/daily_bars-2026-12-02.json`） | T-46 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## limit_pool · 涨停 / 炸板 / 跌停池

**用途**：提供涨停、炸板、跌停、连板数，供连板<3 与封板统计使用；跌停池用于大盘全景的跌停家数。
**更新频率**：每交易日盘后。
**范围限制**：上游仅覆盖近期交易日（实测 2026-12 正常，2020/2026-01 返回空）；空结果按 `out_of_range` 处理，不当作有效空数据。三路上游（涨停/炸板/跌停）任一失败不吞其余两路，失败信息写入 `meta.partial_errors`；三路全空才 `out_of_range`。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| date | TEXT | 交易日 | —— | 请求参数（非上游列） | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | 三池 `代码` | 6 位去前后缀 |
| status | TEXT | 状态 | —— | 派生（来源接口） | 涨停池→limit_up；炸板池→failed；跌停池→limit_down；同代码多池并存时取 `limit_down > limit_up > failed` |
| limit_price | DOUBLE | 涨停价 / 跌停价 | 元 | 炸板池 `涨停价`；涨停池无此列；跌停池无此列 | 炸板池直取；涨停池按 `limit_price(pre_close, board)` 由涨跌幅反推前收计算；跌停池取 `最新价`（即收盘价） |
| close | DOUBLE | 收盘价 | 元 | 三池 `最新价` | 原样 |
| pct | DOUBLE | 涨跌幅 | % | 三池 `涨跌幅` | 原样 |
| consecutive_count | INTEGER | 连板数 / 连续跌停数 | 板 | 涨停池 `连板数`；跌停池 `连续跌停` | 对应池直取；炸板池无此列，留空 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-12 | 3 | 新增字段/语义变更 | status、limit_price、consecutive_count | 新增 `status='limit_down'`（东财跌停池）；跌停行 `limit_price=close`、`consecutive_count=连续跌停`；同代码多池并存按 `limit_down > limit_up > failed` 取最终状态 | akshare 实测 `stock_zt_pool_dtgc_em(date='20261211')` 返回 6 行，列含 `连续跌停`；样本 `docs/archive/datasets/limit_pool-2026-12-11.json` | T-68 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 东财涨停池/炸板池；涨停池缺涨停价（由涨跌幅反推）、炸板池缺连板数（留空） | akshare 实测（`docs/archive/datasets/limit_pool-2026-12-02.json`） | T-47 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## free_float · 自由流通股本变更点

**用途**：提供「自由流通市值 20–100 亿」条件所需自由流通股本；市值与自由流通换手按目标交易日派生。
**更新频率**：每日盘后按截至日刷新（无变更时成功写入 0 行）；历史补齐按区间一次性拉取。
**范围限制**：akshare 不覆盖；采用独立源，HTTP 优先（东财 F10），CSV/手工导入兜底。
**口径要求**：`free_float_shares` 指自由流通口径，禁止用普通流通/总股本冒充；`free_float_mktcap`、`free_float_turnover` 不落库。

**存储模型**
- grain 为 `(code, effective_date)`，只存自由流通股本变更点；`effective_date` 为上游股本记录的生效日（`END_DATE`）。
- 读取某目标日时，按 `effective_date <= 目标日` 取每 code 最新一条：
  - 自由流通市值 = `free_float_shares × 当日 close`（元，四舍五入 2 位）
  - 自由流通换手率 = `当日 volume / free_float_shares × 100`（%）
- 与行情换手率 `daily_bars.turnover`（流通口径）分别命名，不混用。

**两种来源的口径差异**
- HTTP（东财 F10，`eastmoney_ff`）：`RPT_F10_EH_EQUITY`，`IS_USE=1`，每行取 `END_DATE` 作为 `effective_date`、`FREELIQCI_SHARES` 作为 `free_float_shares`。`date` 参数为截至快照（每 code 最新一条）；`start` / `end` 或空参数为区间/全历史模式，返回窗口内全部变更点。
- CSV（`csv_free_float`）：列 `effective_date,code,free_float_shares`（兼容旧表头 `date` 作为变更日）；同样支持 `date` 截至快照与 `start/end` 区间。只提供股本，不产出市值/换手。

| 字段 | 类型 | 含义 | 单位 | 上游来源 | 转换规则 |
|---|---|---|---|---|---|
| effective_date | TEXT | 股本变更生效日 | —— | HTTP `END_DATE`；CSV `effective_date` / 旧 `date` | 归一 YYYY-MM-DD |
| code | TEXT | 证券代码 | —— | `SECURITY_CODE` / CSV `code` | 6 位去前后缀 |
| free_float_shares | BIGINT | 自由流通股本 | 股 | HTTP `FREELIQCI_SHARES`；CSV `free_float_shares` | 原样；单位统一为股；空/≤0 丢弃 |
| schema_version | INTEGER | 字典版本 | —— | 派生 | 当前版本 |
| fetched_at | TEXT | 采集时间 | —— | 派生 | ISO8601 |

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-12 | 3 | 语义变更 | 全部 | 每日市值快照 `(date, code)` → 股本变更点 `(code, effective_date)`；`free_float_mktcap` 不再落库，改由读取时 `shares × 当日 close` 派生；新增自由流通换手派生口径；CSV 同步为变更点语义；旧每日数据不迁移（可重采），启动检测旧 `date` 列整表重建 | 实测 `RPT_F10_EH_EQUITY` 的 `END_DATE` 为逐次股本变更生效日（600000 多条记录），样本 `docs/archive/datasets/free_float-2026-12-12.json` | T-69 |
| 2026-12-02 | 2 | 上游字段变更 | 全部 | 上游来源由「待定稿」→ 东财 F10 自由流通股本（HTTP）+ CSV 股本导入（兜底）；明确 free_float_mktcap=shares×close，CSV 不产出市值 | 实测见 `docs/archive/datasets/free_float-2026-12-02.json`（600000 自由流通 12.44B vs 总股本 33.3B） | T-48 |
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |

---

## suspension · 停复牌信息

**用途**：提供「当日是否停牌」的真实状态，供个股详情卡片展示停牌标记。停牌判定直接取上游停复牌信息，不从日线推断。
**更新频率**：每交易日盘后（与其它数据集同批次）。
**范围限制**：上游仅覆盖近期交易日；「当日无停牌」是合法状态，返回空结果按成功处理（区别于 limit_pool 的空结果即 out_of_range）。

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
| 2026-12-10 | 1 | 初始定义 | 全部 | —— | akshare `stock_tfp_em`（东财停复牌信息）实测 | T-62 |

---

## fetch_runs 说明

`fetch_runs` 不属规范行情数据集，无独立字段字典；其字段语义见 SPEC「datasource schema / fetch_runs」。字段定义变更时同步 SPEC，并在此登记一条「文档澄清」或相应变更类型记录以保持可追溯。

**变更记录**

| 日期 | schema_version | 变更类型 | 涉及字段 | 变更前后 | 上游依据 | 关联任务 |
|---|---|---|---|---|---|---|
| 2026-12-02 | 1 | 初始定义 | 全部 | —— | 依据 T-44 定稿 | T-44 |
