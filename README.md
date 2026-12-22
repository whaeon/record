# 观澜 · Guanlan

> 策略研究与交易系统构建平台

观澜是一套**自托管、开源**的 A 股策略研究平台：把策略文字变成可执行条件，用同一套引擎做每日选股、命中追踪、四组条件回测与复盘记录，让研究沉淀成一套能执行、能验证的交易系统。复盘是其中一环；数据采集、调度与数据健康是支撑它的基础设施。

- **策略回顾**：大盘全景、个股搜索、策略指标图表、手动/自动指标、策略管理。
- **策略追踪**：按交易日查看命中票快照、逐条件漏斗、涨停/炸板统计。
- **复盘记录**：按日期写 Markdown，编辑与预览同屏，可从指标直接跳到复盘。
- **数据平台**：独立的 Python 数据源服务，覆盖台账、盘后自动采集、历史自动补齐、采集记录与失败重试。
- **个股详情**：搜索结果、策略命中票、涨跌停清单统一打开详情弹窗，带日 K 线；悬停查看当日数据，涨停/跌停/炸板用金/蓝/紫标记。
- **策略解析**：独立 parser 服务把策略文字解析为可执行条件树；未识别片段自动记录样本、不阻断保存，维护者在「解析维护」可视化编辑并热发布语法版本。
- **策略回测**：四组买卖条件（建仓/加仓/减仓/清仓）按优先级执行，支持打板/半路/低吸、逐笔仓位、T+1、日线或分钟级撮合；查看资金曲线、胜率、成交明细（可点开 K 线并标注 B/S/T）。结果独立存储，不混入手动/自动指标。
- **定时调度**：交易日收盘后自动采集全市场数据并运行选股，非交易日直接跳过。

数据落在本地 PostgreSQL，自托管、无第三方 SaaS 依赖。整体由 Docker Compose 编排，一条命令拉起 web / api / datasource / parser / db。

## 两条主线

### 构建交易系统

把相信的规则写成策略，解析为可执行条件；用同一套引擎做预览、盘后选股与历史快照，再用完整数据窗口回测买卖剧本，通过长期数据逐步迭代。对应页面：策略回顾、策略追踪、策略回测、数据健康、采集记录。

### 复盘与验证

记录每天真实发生的盘面、策略判断、执行结果与情绪。指标、命中票快照和复盘记录按日期留存，回看时不会因为后来修改策略而漂移。复盘是系统的一部分，不是全部。对应页面：复盘记录、策略回顾。

数据采集、自动补齐、指标留痕、K 线、定时调度不是并列的功能清单，而是支撑上述两件事的部件。

## 功能页面

页面按两条主线组织；单独的功能项是支撑部件，不是目标本身。

| 页面 | 路径 | 内容 |
|---|---|---|
| 官网首页 | `/`（未登录） | 产品定位、核心能力、工作流与架构说明、登录入口（SEO 可见） |
| 登录 | `/login` | 账号密码登录；预留注册、忘记密码与微信登录入口位 |
| 策略回顾 | `/`（已登录） | 大盘全景、个股搜索、策略指标图表、指标录入 |
| 策略追踪 | `/tracking` | 命中票快照、条件漏斗、历史快照日、重算当日 |
| 策略回测 | `/backtest` | 四组买卖条件、优先级、仓位与撮合级别、资金曲线、成交明细（B/S/T）、运行配置回溯 |
| 复盘记录 | `/notes` | 按日期 Markdown 编辑、预览、指标摘要 |
| 数据健康 | `/datasource` | 数据集覆盖、采集状态、自动补齐、历史回填 |
| 采集记录 | `/datasource/runs` | 调度会话、采集步骤、原始请求、失败重试 |
| 解析维护 | `/parse-admin` | 维护者入口：未识别工作台、语法版本草稿编辑、测试/命中预览、批量回归、发布/回滚 |

## 架构

| 服务 | 端口 | 技术栈 | 职责 |
|---|---|---|---|
| web | 80 | React 19 + Vite + nginx | 前端与 SPA 路由；`/api` 反代到 api |
| api | 8080 | Go | 策略/指标/复盘/选股/调度/回测接口 |
| datasource | 8090 | Python 3.14 + FastAPI + akshare | 数据采集，独占写 `datasource` schema |
| parser | 8091 | Python 3.14 + FastAPI | 策略正文解析、语法版本与未识别样本，独占写 `parser` schema |
| db | 5432 | TimescaleDB HA（PostgreSQL 16） | 业务数据与采集数据；`daily_bars` 分区、`minute_bars` hypertable；库名/用户/密码均为 `record` |

数据隔离：

- `datasource` schema 由数据源服务独占写，主应用只读；`parser` schema 由解析服务独占写。
- 业务表（`strategies`、`strategy_metrics`、`selection_picks`、`review_notes` 等）按用户 schema 隔离。
- 采集端升级或短暂不可用，不影响查看图表、写复盘、录入指标。

策略执行链：

```text
策略文字 → 确定性解析器 → 策略 IR（条件树）
                              ↓
全市场数据（日线 / 分钟线 / 涨停池 / 涨跌停原因 / 行业 / 自由流通 / 停复牌）
                              ↓
选股引擎 → strategy_metrics（manual / auto）+ 命中票快照 + 条件漏斗
                              ↓
回测引擎（四组条件）→ 日线或分钟撮合 → 订单 / 权益曲线
```

回测引擎的分组与顺序：

```text
建仓（打板 / 半路 / 低吸，均为条件）→ 加仓 → 减仓 → 清仓
组内按顺序首条命中；组间按上面的顺序；清仓后不再减仓/加仓
```

## 快速启动

需要 Docker 与 Compose v2。`INITIAL_PASSWORD` 必填；首次启动自动建库表与 schema。

```bash
export INITIAL_PASSWORD=change-me
docker compose up -d --build
```

打开 http://localhost，用 `INITIAL_USERNAME`（缺省 `admin`）和密码登录。

```bash
docker compose ps
docker compose logs -f
```

## 构建与更新

镜像采用分层缓存，依赖清单与源码分开复制，只有改动层会重建。

```bash
# 只改某个服务：只重建该服务
docker compose build api
docker compose up -d

# 依赖清单变化：重建对应依赖层
docker compose build datasource

# 仅重启，不重建镜像
docker compose up -d
```

不加 `--build` 的 `docker compose up` 复用现有镜像，不会触发编译。

### 网络与代理（构建/运行时）

**Docker 构建和容器都不继承宿主机的代理**，容器里的 `127.0.0.1` 也不是宿主机。国内网络下最常见的症状就是 `docker compose build datasource` 卡在 `pip install`（拉 pyarrow 等）。三种一次性解法，任选其一：

1. **仓库级（推荐，跟着项目走）**：复制 `.env.example` 为 `.env`。构建和运行是两套变量，因为容器看不到宿主机的 `127.0.0.1`：
   ```bash
   # 构建（build 用 host 网络，可以直接写宿主机 127.0.0.1）
   HTTP_PROXY=http://127.0.0.1:7897
   HTTPS_PROXY=http://127.0.0.1:7897

   # 运行（容器内，必须走 host.docker.internal 或局域网地址）
   RUNTIME_HTTP_PROXY=http://host.docker.internal:7897
   RUNTIME_HTTPS_PROXY=http://host.docker.internal:7897
   ```
   compose 已把 `RUNTIME_NO_PROXY` 默认设为包含 `db/api/datasource/web`，并且 api/datasource 都加了 `host.docker.internal` 映射。**不要**把宿主机的 `HTTP_PROXY` 直接透传给运行容器——容器里它是死地址，会把数据库和内部请求一起带进代理。
2. **机器级（所有项目生效）**：在 `~/.docker/config.json` 写
   ```json
   {"proxies":{"default":{"httpProxy":"http://172.17.0.1:7890","httpsProxy":"http://172.17.0.1:7890","noProxy":"localhost,127.0.0.1"}}}
   ```
   影响 `docker run` / `docker build` / `docker compose`。
3. **守护进程级（拉镜像也要走代理时）**：`/etc/systemd/system/docker.service.d/http-proxy.conf` 写 `[Service]` 下的 `Environment="HTTP_PROXY=..."`，然后 `systemctl daemon-reload && systemctl restart docker`。镜像拉取是 daemon 做的，只有这一层能覆盖。

构建阶段已默认使用 **host 网络**（`build.network: host`），所以宿主机上的 `127.0.0.1:7890` 代理在构建时也能直接用；运行阶段仍走 compose 网络。

构建慢的另一半原因常常是带宽而不是代理：实测到 `deb.debian.org` 的速率在几十 kB/s 到几 MB/s 之间大幅波动，而到清华镜像稳定在 ~19 MB/s。换源写进 `.env` 即可（这一步对构建速度的影响最直接）：

```
PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple
APT_MIRROR=http://mirrors.tuna.tsinghua.edu.cn
```

`build-essential` 只在装依赖时需要；如果 `.env` 里配了 `PIP_INDEX_URL` 且所有依赖都有预编译 wheel，构建会明显变快。

## 数据持久化

| 内容 | 位置 | 类型 |
|---|---|---|
| 业务数据与已采集数据 | `pgdata_ts` 命名卷（TimescaleDB HA） | named volume |
| 数据库备份（保留 1 份） | `./backups` | bind mount |
| 免费流通 CSV（手动导入） | `./services/datasource/data` | bind mount |
| 分钟线原始快照 spool（30 天） | `spool` 命名卷 | named volume |
| 日线冷归档 Parquet | `./archive` | bind mount（纳入备份） |

`docker compose down` 只删容器/网络，保留数据；`docker compose down -v` 会删除命名卷，请谨慎。

## 定时调度与自动补齐

定时调度在交易日收盘后运行，非交易日直接记录 `skipped`：

| 变量 | 缺省 | 说明 |
|---|---|---|
| `SCHEDULE_ENABLED` | `true` | 关闭后不自动触发，仍可手动执行 |
| `SCHEDULE_TIME` | `15:30` | 交易日北京时间到达后开始 |
| `SCHEDULE_DEADLINE` | `23:00` | 当晚截止；仍不齐标记需人工关注 |
| `SCHEDULE_RETRY_INTERVAL_SECONDS` | `900` | 每轮重试间隔 |
| `SCHEDULE_DATASETS` | 空（按契约 `default_scheduled`） | 显式覆盖采集集合 |

自动历史补齐在空闲窗口按覆盖缺口渐进回填：

| 变量 | 缺省 | 说明 |
|---|---|---|
| `AUTO_BACKFILL_ENABLED` | `true` | 是否启用 |
| `AUTO_BACKFILL_WINDOW` | `20:00-08:00` | 运行窗口（避开盘后采集时段） |
| `AUTO_BACKFILL_MAX_UNITS_PER_DAY` | `200` | 每日已处理单元配额 |
| `AUTO_BACKFILL_LOOKBACK_DAYS` | `365` | 回看上限 |
| `AUTO_BACKFILL_RANGE_DAYS` | `20` | 单次区间交易日数 |
| `AUTO_BACKFILL_MAX_ATTEMPTS` | `3` | 同一区间最多尝试次数 |
| `AUTO_BACKFILL_DATASETS` | 空（见 `/api/datasource/auto-backfill` 返回的 `datasets`） | 显式覆盖补齐集合，规划顺序即优先级 |

调度与补齐状态在「数据健康 / 采集记录」查看；失败单元可单独重试。

## 回测引擎

回测是可选功能，只由用户显式创建，结果存在独立的 `backtest_*` 表，不写指标与命中快照。

- **四组条件**：建仓、加仓、减仓、清仓，各自有序，组内首条命中生效；组间顺序为建仓 → 加仓 → 减仓 → 清仓。
- **打板/半路/低吸**：不设独立模式，统一由条件表达（`at_limit_up`、`pct_chg`、`price` 等），引擎按条件反解成交价；开盘价在可行区间内按开盘价成交，否则按最先触碰的边界。
- **成交假设**：`fill.mode=touch`（盘中触及涨停价即成交）；一字涨停不成交，一字跌停不成交，跌停开板后按跌停价成交。
- **撮合级别**：`daily` / `minute` / `auto`；分钟级按当日逐分钟路径判断触发顺序与封板，缺分钟数据自动回退日线并在汇总里标注降级。
- **仓位**：每条建仓/加仓规则可用权益比例或固定金额；受单票上限、总仓上限、现金与整手限制；建仓日加仓默认关闭。
- **T+1**：按买入批次计算可卖份额，当日买入的份额当天不可卖；减仓按 lot FIFO 扣成本。
- **费用与滑点**：佣金（最低 5 元）、过户费、印花税，滑点作用于成交价并以涨跌停/当日高低价封顶。
- **可追溯**：运行记录保存完整配置，详情页可展开「本次配置（可回溯）」；成交明细可点击打开该股当日 K 线，并标注 B/S/T。

## 环境变量

| 变量 | 适用 | 缺省 | 说明 |
|---|---|---|---|
| `INITIAL_PASSWORD` | api | 无（必填） | 首次建用户密码；已有密码后重启忽略 |
| `INITIAL_USERNAME` | api | `admin` | 首次建用户用户名 |
| `DEFAULT_USER_ID` | api | `1` | 首次建 schema 的归属用户 |
| `SESSION_SECRET` | api | compose 内固定值；二进制未设时随机 | 会话签名密钥，对外部署请显式设置 |
| `DATABASE_URL` | api / datasource / parser | compose 内配置 | PostgreSQL 连接串 |
| `DATASOURCE_URL` | api | `http://datasource:8090` | 数据源服务地址 |
| `PARSER_URL` | api | `http://parser:8091` | 解析服务地址；不可用时解析类操作返回 503 `parser_unavailable` |
| `BACKUP_DIR` | api | `/backups` | 备份输出目录 |
| `TZ` | api / datasource / parser | `Asia/Shanghai` | 容器时区 |
| `DATASOURCE_SCHEMA` | datasource | `datasource` | 写入 schema |
| `PARSER_SCHEMA` | parser | `parser` | 解析服务写入 schema |
| `PARSER_UNKNOWN_SAMPLE_MAX_CHARS` / `PARSER_UNKNOWN_SAMPLE_LIMIT` | parser | `500` / `20` | 未识别样本截断长度 / 每片段保留条数 |
| `FREE_FLOAT_CSV_DIR` | datasource | `/app/data/free_float` | 免费流通 CSV 目录 |
| `DATASOURCE_INTRADAY_ENABLED` | datasource | `true` | 是否启用盘中分钟线采集线程 |
| `DATASOURCE_INTRADAY_SPOOL_DIR` | datasource | `spool`（compose 为 `/app/spool`） | 原始快照 spool 目录（30 天保留，不进数据库） |
| `DATASOURCE_INTRADAY_POLL_SECONDS` / `_FAST_SECONDS` / `_BACKOFF_SECONDS` | datasource | `15` / `10` / `30` | 采样间隔：起步 / 连续成功后 / 限流退避 |

## 数据源服务

独立进程，按数据集契约暴露，不向前端暴露上游源名。数据集清单、用途、字段元数据与采集/补齐形状以 datasource 服务 `GET /contract` / `GET /metadata` 为准（主应用经 `/api/datasource/*` 代理）；字段字典与上游映射见 `docs/DATASETS.md`，边界与维护约定见 `docs/DATASOURCE.md`。

行业映射是独立的维度表 `securities_industry`（申万二级），一次性/按月同步：

```bash
docker compose exec datasource python -m app.sync_industry
```

日线、涨跌停池、涨跌停原因只在收盘后（15:05 之后）采集；未收盘或未来日期返回 `not_ready`，自动补齐也只规划已收盘的交易日，避免把上一交易日的数据写成当天。

对外健康检查：

```bash
curl -sS http://127.0.0.1:8090/healthz
```

免费流通首选东方财富 F10 HTTP；不可用时回退 CSV，把文件放进 `./services/datasource/data/free_float/`。

## 备份与恢复

api 每小时检查备份，当日尚无文件时执行一次，只保留最近 1 份（更早的自动删除），文件落在 `./backups/record-YYYY-MM-DD.sql`。

```bash
docker compose exec -T db psql -U record -d record < backups/record-2026-12-03.sql
```

## 本地开发（不走 Compose）

需要本机 PostgreSQL 16，库名/用户/密码均为 `record`。

```bash
export DATABASE_URL=postgres://record:record@127.0.0.1:5432/record?sslmode=disable
export DEFAULT_USER_ID=1
export INITIAL_USERNAME=admin
export INITIAL_PASSWORD=change-me
export DATASOURCE_URL=http://127.0.0.1:8090
go run .
```

```bash
cd frontend
npm install
npm run dev
```

```bash
cd services/datasource
uv venv --python 3.14 .venv
uv pip install --python .venv -r requirements.txt
DATABASE_URL=postgres://record:record@127.0.0.1:5432/record?sslmode=disable ./run.sh
```

## 官网与 SEO

- 官网首页由前端 SPA 在未登录访问 `/` 时渲染，登录入口为 `/login`；旧 `/intro`、`/intro.html` 入口重定向到 `/`。
- `robots.txt` 允许抓取官网与登录页，禁止搜索引擎抓取登录后的业务页面。
- `index.html` 维护官网 title / description / Open Graph / Twitter Card 等基础 meta；登录后的业务页面依赖鉴权，不对外暴露数据。

## 文档

- `AGENTS.md`：AI 协作入口
- `docs/SPEC.md`：技术栈、数据模型、API 契约
- `docs/WORKFLOW.md`：协作与验收流程
- `docs/QUEUE.md`：任务队列
- `docs/CHANGELOG.md`：迭代记录
- `docs/DATASETS.md`：数据集字段字典与上游映射
- `docs/DATASOURCE.md`：数据源服务与数据集边界约定
- `docs/PARSER.md`：解析服务、统一条件核心与词条维护约定

## 从旧 SQLite 迁移

若仍有旧的 `data.db` 快照：

```bash
./scripts/migrate-sqlite.sh
```

迁移前脚本会对 SQLite 做只读快照，放在 `backups/`（已 gitignore）。
