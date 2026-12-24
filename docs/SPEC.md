# SPEC · 产品规格

> 最后更新：2026-12-24
> 本文件是技术栈、数据模型、API 契约的唯一来源。变更必须同步本文件并在 CHANGELOG 记录。
> 字段标注：［已确认］当前生效 ｜［待实现］已定义、尚未落地
> 接口标注：［已实现］当前生效 ｜［待实现］已定义、尚未落地

## 运行形态
多用户（管理员/普通用户）、公网可部署。Docker Compose 多容器 Web 形态：db / api / web 三容器承载主应用，另有独立的 datasource 数据源服务与 parser 解析服务容器。浏览器访问 web；未登录访问 `/` 展示官网，`/login` 展示登录页，未登录访问其他路径跳转 `/login?next=<原路径>`，登录成功后回到原路径；已登录访问 `/login` 重定向 `/`。改数据必须登录；默认关闭自助注册，由管理员创建/邀请普通用户；管理员可在用户管理页开启开放自助注册；Web 登录页不展示注册入口与开放注册说明（个人自用），注册接口/管理开关保留，微信小程序一键登录注册保留。默认管理员由启动环境变量引导：`INITIAL_USERNAME`（缺省 `admin`）+ `INITIAL_PASSWORD`（必填，空则 api 拒绝启动）；`DEFAULT_USER_ID`（缺省 1）仅用于默认管理员行与 `user_<id>` schema，不再作为鉴权旁路。每个用户数据存放在独立 `user_<id>` schema；管理员拥有公共数据采集/导入/调度、解析维护与用户管理能力，普通用户仅可访问个人策略、指标、追踪、回测、复盘与导出能力。未来可选 Wails 打包为桌面应用（PAUSED）。

### 数据源服务（datasource）［已确认］
- 独立进程，Python + FastAPI，与 Go 主应用分离部署；缺省端口 `8090`。不并入主应用进程。
- 连接同一 PostgreSQL，独占写入 `datasource` schema（全市场公共数据，不按用户分）；主应用只读该 schema。服务不可用不影响主应用查图与录入。
- 对外契约按「数据集」命名（`securities` / `daily_bars` / `limit_pool` / `free_float` 等），不暴露上游源名。上游源差异封装在 Provider 适配层。
- 分钟线采集形态（T-91）：服务内独立后台线程在交易时段（09:15–11:32、12:58–15:02，含开盘/收盘集合竞价）轮询全市场快照，写入本地 spool 后聚合成 `minute_bars`；非交易时段不发起任何上游请求。收盘后（`15:05` 起）对当日按 `date+code` 对账，用上游分钟 K 线补缺，补不到的缺口如实留空。详见 SPEC「分钟线采集」。
- 服务边界、数据集契约与跨层维护约定见 `docs/DATASOURCE.md`；字段字典与上游映射见 `docs/DATASETS.md`。

### 解析服务（parser）［已实现·T-115］
- 独立进程，Python + FastAPI，与 Go 主应用分离部署；缺省端口 `8091`（环境变量 `PARSER_PORT`），主应用侧 `PARSER_URL` 缺省 `http://parser:8091`。
- 连接同一 PostgreSQL，独占写入 `parser` schema；职责是策略正文 → 统一条件 AST、版本化语法/词条、未识别统计与截断样本收集；不访问行情数据、不执行选股/回测、不持有持仓状态。
- 词条/语法以不可变版本发布并热加载：更新词条/模板只发布语法版本，不重编主应用、不重启业务服务；支持回滚。
- 解析服务不可用不影响已有策略查看、追踪/筛选/回测与历史回放；新增/修改策略正文或解析预览返回明确错误，不写半成品数据。
- 架构与维护约定见 `docs/PARSER.md`；正式数据模型与 API 契约见下文「解析与条件体系」「API 契约」。

## 技术栈登记

登记制：代码与本表必须一致。任务更换技术栈时，同一任务内改「活跃 / 已弃用」，并在 CHANGELOG 说明。

### 活跃
- 后端：Go 1.25 + Gin
- 数据库：PostgreSQL 16 + TimescaleDB 扩展（`timescale/timescaledb-ha:pg16`，启动以 `shared_preload_libraries=timescaledb` 预载）；驱动 `github.com/jackc/pgx/v5/stdlib`（database/sql，禁止 ORM）
- 连接：环境变量 `DATABASE_URL`；缺省 `postgres://record:record@127.0.0.1:5432/record?sslmode=disable`
- 默认用户 id：环境变量 `DEFAULT_USER_ID`；缺省 `1`。仅用于首次创建默认管理员 `public.users` 行与 `user_<id>` schema；启动时遍历全部用户 schema 执行幂等建表/迁移。
- 初始账号：`INITIAL_USERNAME`（缺省 `admin`）、`INITIAL_PASSWORD`（必填）。仅当该用户 `password_hash` 仍为空时写入，已有密码则忽略环境变量；默认管理员 `role='admin'`、`status='active'`。旧单用户库升级时已有用户迁移为 `admin`。
- 会话与令牌：Web 使用 Cookie 名 `sid`，HttpOnly、SameSite=Lax、Path=/；API 同时支持 `Authorization: Bearer <token>`（登录响应 `token` 字段），Bearer 优先于 Cookie。令牌为 HMAC-SHA256 签名，payload 含用户 id、过期时间与 `token_version`（有效期 30 天）；签名密钥 `SESSION_SECRET`（缺省每次启动随机，重启后需重新登录）。`password_changed_at` 与 `token_version` 用于改密后失效旧凭证；禁用用户立即拒绝。数据库故障 ≠ 未登录：只有 `sql.ErrNoRows`（会话指向的用户不存在）或凭证失效返回 401，其它查询错误返回 503 `database_unavailable`，不得清除会话或跳登录页
- 密码哈希：bcrypt（`golang.org/x/crypto/bcrypt`）
- 备份：启动时与每小时检查；当日尚无文件则 `pg_dump` 到 `BACKUP_DIR`（缺省 `backups/`），文件名 `record-YYYY-MM-DD.sql`，只保留最近 1 份（更早的自动删除）；失败只记日志，不阻塞启动。`pg_dump` 主版本须与服务器一致（Compose api 镜像安装 `postgresql-client-16`）
- TimescaleDB 恢复（T-90 已演练）：备份为整库 `pg_dump`（含 `CREATE EXTENSION timescaledb` 与 `_timescaledb_catalog`）。恢复到新库顺序：① `CREATE EXTENSION IF NOT EXISTS timescaledb`；② `SELECT timescaledb_pre_restore()`；③ 导入备份（`psql -f` 或 `pg_restore`）；④ `SELECT timescaledb_post_restore()`。完成后核对 `timescaledb_information.hypertables` 含 `minute_bars`、压缩策略仍在、各表行数一致
- 镜像与排序规则：必须用 glibc 构建的 `timescale/timescaledb-ha:pg16`；Alpine 版（`timescale/timescaledb:latest-pg16`）无法报告 collation 版本，会导致 `CREATE DATABASE`（从 `template1`）与 `ALTER DATABASE ... REFRESH COLLATION VERSION` 失败。集群统一 `LANG/LC_ALL=C.UTF-8`：`C.UTF-8` 在 glibc 各版本间排序稳定，基础镜像升级不会让文本索引失效；HA 镜像 `PGDATA=/home/postgres/pgdata/data`，卷挂在 `/home/postgres/pgdata`
- 备份体积：`minute_bars` 入库后整库 `pg_dump` 显著变大（约 270 MB/日，随分钟行数线性增长），因此只保留最近 1 份；更长期的历史保障靠归档（T-94）而非备份文件堆积
- 编排：Docker Compose（db healthcheck `pg_isready`；api `depends_on: condition: service_healthy`；api 连库 5 次退避重试后退出，不得 panic）
- 连接预算（T-95）：数据库 `max_connections=100`（HA 镜像默认 25 过紧，已在 compose 显式覆盖）；主应用连接池 `SetMaxOpenConns(40)`/`SetMaxIdleConns(10)`、空闲 5 分钟回收；数据源服务单进程最多 8 条并发连接。**每个已认证请求只允许占用一条连接**：`WithUserSchema` 借出的连接即该请求的唯一连接，仓储层必须用 `repository.q(ctx, ...)` 取连接（请求上下文里有连接就用它），不得在请求内再向池里借第二条，否则并发达到池容量时会互相等待、整站卡死
- 前端：React 19 + TypeScript + Vite
- 小程序：Taro 4.3 + React 18 + TypeScript（独立跨端 `miniprogram/` 工程；目标平台 `weapp`（微信小程序）、`tt`（抖音小程序）、`h5`；平台差异集中在 `src/platform/*` 适配层；构建产物按目标输出到 `dist/<target>/`；`npm run build:weapp` / `build:tt` / `build:h5`、`npm run typecheck`；禁止引入与活跃技术栈不符的跨端框架或为单一平台复制页面代码）
- 样式：Tailwind CSS（dark mode 使用 class 策略）；设计 tokens 与界面视觉约定见 `docs/DESIGN.md`，Web tokens 实现在 `frontend/src/index.css`，小程序 tokens 映射在 `miniprogram/src/app.scss`（`--gl-*` 变量，浅/深跟随系统）
- UI 组件：shadcn/ui（通过 CLI 添加）
- 图表：优先 @tremor/react；双 Y 轴无法实现时回退 shadcn/ui chart（Recharts）
- K 线：lightweight-charts（T-79 引入，仅用于个股日 K 线）
- Markdown：react-markdown + remark-gfm + remark-breaks；预览区使用 @tailwindcss/typography 的 prose 类
- 图标：lucide-react
- WebSocket：`github.com/gorilla/websocket` v1.5.3（执行队列服务端主动推送）
- 桌面壳（PAUSED）：Wails v2

### 活跃（数据源服务）
- 运行环境：CPython 3.14（经 `uv` 管理，版本锁定在 `services/datasource/.python-version`）
- 框架：FastAPI + uvicorn（`services/datasource`）
- 数据访问：psycopg 3（参数化 SQL，禁止 ORM）
- 行情数据源：akshare（证券名单、日线历史、涨停池、停复牌、东财分钟）+ 腾讯/新浪 HTTP 适配（当日批量日线、腾讯分钟 mkline）
- 归档：`pyarrow`（日线冷归档 Parquet 读写，T-94）
- 依赖锁定：`services/datasource/requirements.txt`（实时版本：fastapi 0.165.0 / uvicorn 0.55.0 / pydantic 2.14.4 / psycopg 3.3.9 / akshare 1.20.73 / python-multipart 0.0.20）
- 端口：环境变量 `DATASOURCE_PORT`；缺省 `8090`
- schema：环境变量 `DATASOURCE_SCHEMA`；缺省 `datasource`
- 健康检查：`GET /healthz` 返回服务与数据库连通状态

### 活跃（解析服务）
- 运行环境：CPython 3.14（`services/parser/.python-version`）
- 框架：FastAPI + uvicorn（`services/parser`）
- 数据访问：psycopg 3（参数化 SQL，禁止 ORM）
- 解析方式：确定性、数据驱动的声明式模板/词典引擎（`app/grammar_v1.json` 为初始语法），运行时禁止外部 LLM 调用；种子语法内置价格区间（`股价在25元以下2元以上`）、总市值区间、均线比较/穿越/三均线链式比较（每个关系可独立使用大于/大于等于/小于/小于等于或符号，如 `MA20大于MA10小于MA5`）、均线相对昨日均线（如 `5日均线低于昨日5日均线`、`5日线高于昨日均线`）及窗口涨跌停事件（`前N个交易日的曾涨停` → `had_limit_up` + `offset=1`、`近N日曾涨停` → `had_limit_up` 默认含当日；`曾连板` → `had_consecutive_board`、`有跌停` → `had_limit_down`）、昨日跌停（`昨日跌停/上个交易日未跌停` → `prev_limit_down`）与当日跌停（`跌停/今日跌停` → `had_limit_down` + `window=1`）等模板；`前N` 不含当日，`近N`/`最近N` 含当日
- 依赖锁定：`services/parser/requirements.txt`（实时版本：fastapi 0.165.0 / uvicorn 0.55.0 / pydantic 2.14.4 / psycopg 3.3.9）
- 端口 / schema：环境变量 `PARSER_PORT`（缺省 `8091`）、`PARSER_SCHEMA`（缺省 `parser`）；主应用 `PARSER_URL`（缺省 `http://parser:8091`，T-116 已接入，超时/错误映射为 503 `parser_unavailable`）
- 健康检查：`GET /healthz`（数据库不可用返回 503）
- 管理界面：主应用前端 `/parse-admin`（已实现·T-117，经主应用 `/api/admin/parse/*` 代理）

### 活跃（Windows 执行 Agent）
- 位置：`tools/ths-agent/`，独立运行在用户 Windows 本机，不并入主应用/数据源/解析服务进程
- 运行环境：Python 3.11+（Windows）；依赖 `websockets`、`pynput`、`pyperclip`、`pywin32`（版本锁定见 `tools/ths-agent/requirements.txt`）
- 职责：通过 `GET /api/execution/ws` 长连接接收服务端主动推送的执行单；全局热键激活同花顺远航版，用快捷键 + 剪贴板填代码/价格/数量，停在最终提交前由人工确认；只回执状态，不连接券商、不保存券商账号密码、不自动提交委托
- 配置：`tools/ths-agent/config.json`（不提交仓库，模板见 `config.example.json`；`token` 可留空，启动时交互式登录获取）

### 已弃用
- SQLite（含 `modernc.org/sqlite`、`mattn/go-sqlite3`）
- 项目根目录 `data.db` / `%APPDATA%\TradeReview\data.db` 作为主库
- `PRAGMA foreign_keys = ON;` 作为连接初始化步骤

### 禁止引入
Echo / Ent / MongoDB / Ant Design / MUI / Chakra / 任何 WYSIWYG 富文本编辑器（TipTap / Lexical / Milkdown / ProseMirror）。

## 模块划分
1. 策略回顾：大盘全景 + 历史图表工作台；大盘全景标题行提供个股搜索（结果下拉，选中打开个股详情弹窗），指标录入与策略 CRUD 为页内弹窗，无独立策略页、无每日明细表；工具栏可切换「手动 / 自动」指标来源，至少保留一个指标（取消最后一个时回退默认「封板率」），历史存储中的空指标选择也按默认处理；自动模式下区间无数据时提示可在策略追踪页「历史 → 补齐历史」生成并提供跳转入口；窗口重新聚焦/页面恢复可见时自动刷新指标、指标日期与复盘日期，同浏览器其他标签页在追踪页完成补齐/重算时通过本地存储事件立即刷新；若当前处于「本月/近两月/全部」预设则同步扩展日期范围，补齐历史后无需手动刷新即可看到自动图表结果；nginx 对 index.html 返回 no-cache（入口哈希资源长缓存、缺失资源 404）避免部署后继续加载旧版前端
2. 复盘记录：按日期的 Markdown 编辑与预览，左侧记录列表
3. 全局：三主题切换（跟随系统/黑夜/白天，默认跟随系统）；导航按分组（复盘 / 数据）组织；未登录访问 `/` 展示官网（产品定位、核心能力、工作流、架构说明与登录入口），`/login` 为登录页并保留忘记密码、微信登录入口位，不展示注册入口与开放注册说明；未登录访问业务路径跳转 `/login?next=<原路径>`，登录后回到原路径；已登录访问 `/login` 重定向 `/`；业务页未登录不可用；导航提供退出
4. 数据源服务：独立进程，负责全市场行情数据的采集、规范化与写库（`datasource` schema）；对外按数据集提供通用 API，源差异封装在 Provider 适配层
5. 策略回测：独立页面 `/backtest`，可选运行交易剧本；结果存在独立 `backtest_*` 表，不加入定时调度。回测只读取策略每日命中池快照作为建仓候选；当前修订快照缺失/过期时复用筛选补齐链路自动补算对应日期（与追踪页「补齐历史」同语义，会写当前修订的 `selection_picks` / `selection_funnels` 与自动指标），历史旧修订回测按选定 IR 独立筛选且不覆盖追踪页快照
6. 数据导入：独立页面 `/import`（数据分组），上传通达信日线（`.day`）与分钟线（`.lc1`/`.lc5`）文件、ZIP 或选择文件夹（`webkitdirectory`，递归收集通达信文件），创建后台导入作业并轮询进度；结果按文件展示新增/更新/跳过与失败原因，可查看最近导入记录。日线默认只补缺、可切覆盖；分钟线始终按 `(code, ts)` 覆盖；上传阶段用 `XMLHttpRequest.upload.onprogress` 显示整体百分比与逐文件状态（等待/上传中/已上传，按提交顺序与累计字节估算），上传完成后切换为服务端解析进度
7. 解析服务（已实现·T-115/T-116）：独立进程 `services/parser`，负责策略正文 → 统一条件 AST、版本化语法/词条、未识别片段与截断样本收集、管理 API；不访问行情、不执行选股/回测；发布语法版本热加载，不重编主应用。主应用策略新增/修订与解析预览经 `PARSER_URL` 调用 `POST /parse`，保存时 `record=true`、预览时 `record=false`；普通用户只输入策略内容，不维护词条；未识别内容由维护者在 `/parse-admin`（已实现·T-117）管理界面查看并维护平台级语法版本。
8. 统一条件核心（已实现·T-113/T-114）：主应用维护字段注册表与共享条件 AST 校验/解释/求值；选股执行器与回测交易规则执行器分域复用；前端选股 IR 编辑器与回测交易规则编辑器的字段、操作符、值控件、板块与清算时点限制统一从 `GET /api/ir/schema` 动态渲染，不再手写字段/操作符清单。详见 `docs/PARSER.md`。
9. 执行队列与实时买卖（个人自用）：Web 页面 `/execution` 管理手动待执行单与盘中策略信号（代码、名称、方向/动作、数量、限价/手填价格、原因/备注、有效期），查看本地 Windows Agent 在线数、盘中引擎状态/数据新鲜度、实时持仓账本、成交流水/更正与扫描日志；可撤销未完成单、记录人工确认的实际成交价/累计成交数量/实际费用（支持分笔部分成交），可更正或冲正流水并重算账本，可手工出入金并留痕；页面轮询扫描日志对新信号/扫描异常弹站内 toast，并可选用浏览器桌面通知；服务端通过 WebSocket 主动推送执行单与状态变更，Agent 连接/重连时补发未完成清单，不做定时轮询；仅承载人工确认的半自动填单，不自动连接或提交券商委托。
10. 共享买卖引擎（`internal/trade`）：回测与实时执行共用同一层纯交易内核，包含涨跌停价/封板判断、交易条件上下文与规则求值、价格求解与分钟撮合、买卖数量/仓位上限/费用计算、FIFO 持仓批次/T+1 可用份额与成交校验记账。回测只负责历史数据、命中池、日期循环与持久化；实时执行只负责盘中数据组装、策略命中池、账户级风控/信号限额、生成执行单与回执入账。回测把完整历史 K 线传入内核并按计划立即应用成交；实时盘中只把截至当前时刻的当日部分行情/当前分钟快照传入同一内核，不读取未来数据；实际成交入账拒绝负现金与 T+1 超卖，按 `live_trades` 流水重放重算 FIFO/费用/持仓，支持分笔部分成交和更正/冲正。

## 后端分层
- 主应用：handler（路由与参数校验） / service（业务与计算） / repository（数据访问）
- 数据源服务：api（路由与参数校验） / provider（上游适配，按数据集归一化） / service（采集编排、校验、回退） / repository（`datasource` schema 参数化读写）
- 解析服务（已实现·T-115）：api（解析/guide/admin 路由） / engine（声明式模板校验、编译与匹配） / service（版本发布、热加载、未识别统计与样本） / db（`parser` schema 参数化读写）

## 前端目录
src/pages, src/components, src/api；设计 tokens 实现在 `src/index.css`，未登录官网在 `src/pages/Landing.tsx`，登录页在 `src/pages/Login.tsx`。

### 界面设计系统与官网［已实现·T-125/T-126/T-127］
- 界面设计系统、tokens、浅/深双主题、单色玻璃、视觉元素、组件约定、响应式与工作台迁移规则统一见 `docs/DESIGN.md`（唯一约定来源）；本文件不复制设计细节。登录后核心业务页（策略回顾/追踪/回测/复盘）由 T-126 迁移，数据与管理页（数据健康/采集记录/数据集详情/数据导入/解析维护）由 T-127 迁移到统一设计系统。
- 官网/登录页路由：未登录访问 `/` 渲染官网（产品定位、能力、工作流、架构、安全与入口），`/login` 为登录页并保留用户名密码流程及忘记密码/微信登录预留入口位（点击提示「即将开放」，不发起后端请求），不展示注册入口和官网开放注册说明；未登录访问业务路径跳转 `/login?next=<原路径>`，登录后回到原路径；已登录访问 `/login` 重定向 `/`。
- 旧静态介绍页 `/intro.html` 已删除，nginx 将 `/intro` 与 `/intro.html` 302 到 `/`；`robots.txt` 允许官网与登录页、禁止抓取登录后的业务路径。

## 小程序目录与开发约定［已实现·T-132/T-133］
- 目录与构建：`miniprogram/` 是 Taro 4.3 + React 18 + TypeScript 独立跨端前端；`src/` 含 `app.tsx/app.config.ts/app.scss`、`platform/`（请求无关的平台适配：登录、存储、设备与导航栏）、`services/`、`utils/`、`types/`、`components/`、`pages/`、`styles/`；`config/index.ts` 按目标平台输出 `dist/weapp`、`dist/tt`、`dist/h5`；`project.config.json` 的 `miniprogramRoot` 指向 `dist/weapp/`（保留本地 appid/projectname，不覆盖用户本地配置）；API 地址由构建期预设决定（`config/env.js`：`local=http://127.0.0.1:8080`、`lan=http://10.0.0.114:8080`、`prod=https://ceyan.ccwu.cc` 正式地址、`custom=API_BASE_URL`），构建脚本 `scripts/build.js` 支持 `build:weapp:local|lan|prod|custom` 与 `build:tt:*`；不在界面展示或提供运行时切换。
- 平台适配与跨端约定：页面不直接调用 `wx.*`；登录使用 `platform/auth` + `Taro.login` 并预留 `douyin` provider（当前仅启用微信 provider，抖音登录待服务端 provider 接入）；请求使用 `platform`/`utils/request`（`Taro.request`）；存储使用 `platform/storage`；设备信息与导航栏颜色使用 `platform/device`。一套页面代码同时编译到微信与抖音小程序目标。
- 请求与鉴权：`utils/request.ts` 统一基址 `API_BASE_URL`、GET 查询序列化、`Authorization: Bearer <token>`、统一 `ApiError`/`NetworkError` 与错误 Toast；受保护请求 401 时清除本地 `gl_token`/`gl_user` 并 `reLaunch` 到 `pages/login/index`（保留原路由 `redirect`）；`utils/session.ts` 管理会话与本地开发身份；`utils/authGuard.ts` 为受保护页面提供登录守卫与登录后回跳。所有接口均使用真实后端，用户数据隔离完全由 Bearer token 与后端 `user_<id>` schema 决定。
- 游客浏览：未登录可直接使用首页市场概览、个股搜索、个股详情与 K 线、盘面涨跌停/停牌名单；这些页面只调用公开接口（`/api/miniprogram/public/*`），不调用个人数据接口；个人指标、策略指标/追踪/管理、回测、复盘与密码设置需要登录。
- 首页大盘（T-140/T-141）：`pages/index/index` 顶部大盘卡片内放置交易日选择控件与“回到最新”；核心指数由公开 `GET /api/indices` 按返回顺序展示为单行横向滑动卡片（不做 2×2 多行网格），使用红涨绿跌与 `--gl-*` tokens；不再单列大号上涨占比，仅保留一行涨/平/跌数量与堆叠条，不展示日线覆盖率或“数据完整”等文字。搜索栏位于大盘卡片下方；涨跌停、停牌与连板股统一收进“连板天梯”卡片，分段为连板（按连板数分组）/ 涨停 / 跌停 / 停牌，均自动加载、可点进个股详情（游客与登录用户均可见）；首页不再展示策略指标卡片，指数请求失败不影响大盘/搜索/天梯其他模块。
- 登录与注册：登录页提供两种方式且不提供用户名密码注册入口：① 微信一键登录/注册，调用 `POST /api/miniprogram/auth/wechat/login`，首次登录自动创建 `role=user`、`status=active` 普通用户并初始化 `user_<id>` schema；`platform=wechat` 的 provider 绑定 `public.user_identities(provider='wechat')`；本地开发可由服务端 `WECHAT_DEV_LOGIN=true` 自动使用稳定 `dev_id` 模拟 openid（不展示任何开发/服务器 UI）；② 用户名密码登录，复用 `POST /api/login`，仅用于已有账号（含 Web 端已有账号或已设置密码的微信注册用户）。登录前必须勾选同意《用户协议》《隐私政策》《证券信息说明》。不再使用环境切换、base URL、服务器地址或开发身份界面。
- 版本检查：`config/version.ts` 登记小程序版本（当前 `0.2.0`，与 `package.json` 一致）；`app.tsx` 在启动与前台恢复（`useLaunch`/`useDidShow`）调用公开 `GET /api/version/check?app=miniprogram&platform=wechat&current_version=...`；低于最低兼容版本或需强制更新时弹窗阻断并可重新检查，可选更新展示发布说明（同一版本进程内只提示一次）；个人中心不再渲染版本信息卡片或检查更新入口，仅在页面底部显示当前版本号，不展示线上版本、最低兼容版本或服务器信息。
- 页面与导航：底部四个一级入口 `首页 / 策略 / 回测 / 我的`（`components/BottomDock` 使用本地位图图标与浮动玻璃胶囊，`Taro.reLaunch` 切换；未登录点击受保护 Tab 跳登录并携带 `redirect`）：`pages/index/index` 市场概览（盘面宽度、涨跌停/停牌名单、个股搜索、游客/登录双态指标区）、`pages/stock-detail/index` 个股详情与 30/60/120 日 K 线（保留所选日期）、`pages/metrics/index` 策略指标（来源/策略/日期筛选、Canvas 趋势、纵向列表明细、手动录入/修正及 409 覆盖）、`pages/tracking/index` 策略追踪（快照日期、条件漏斗、命中票分页 50 只/加载更多、卡片内联展开逐条件证据与后续表现、重算当前日、补齐历史任务轮询与取消）、`pages/strategy-manage/index` 策略管理（增删改/启停）、`pages/backtests/index` 回测工作台（页内“新建回测/回测记录”切换，新建配置与记录列表同页；旧 `pages/backtest-create/index` 仅重定向到 `pages/backtests/index?mode=create`）、`pages/backtest-detail/index` 回测详情（取消、收藏、删除、运行轮询）、`pages/profile/index` 独立用户中心（含会员与积分摘要卡）、`pages/profile-edit/index` 编辑个人资料（显示名）、`pages/membership/index` 会员中心（会员状态、额度、签到、积分流水、套餐权益对比）、`pages/contact/index` 联系我们反馈表单。登录页/文档/密码/复盘归档与详情为独立详情页。页面不渲染重复的大标题区块，使用系统导航栏标题 + 内容卡片；`PageShell` 仅提供页面布局、Dock、悬浮复盘入口与导航栏主题同步。
- 用户中心与平台文档：`pages/profile/index` 登录后提供个人资料（显示名）、我的数据摘要、账号与数据入口、平台文档、版本信息与退出登录；游客提供登录入口与平台文档。平台文档统一由公开后端接口提供结构化章节（`GET /api/legal/docs`、`GET /api/legal/docs/:key`），`pages/legal/index?key=` 渲染：`about`（关于观澜）、`user_agreement`（用户协议）、`privacy`（隐私政策）、`securities_disclosure`（证券信息说明）、`calculation_methods`（数据与计算口径说明）；文档包含运营主体/联系邮箱/注册地址/生效日期占位符，正式发布前需补齐并经合规审阅（未排期事项见 QUEUE 想法池）。
- 会员与积分（T-136）：`pages/profile/index` 登录后展示会员与积分卡片（当前会员/到期或基础版、积分余额、今日签到/连续天数摘要），点击进入 `pages/membership/index`；会员中心读取 `GET /api/membership/me`、`GET /api/membership/plans`、`GET /api/membership/points/ledger`，展示当前套餐、我的额度、免费/会员权益对比、每日签到（`POST /api/membership/checkin`）与积分流水，加载/空/错误态复用 `StatePanel`；未登录进入会员中心按既有登录守卫跳转。策略管理、新建回测、策略追踪等入口对 `quota_exceeded` / `membership_required` 给出统一中文额度提示并提供跳转会员中心的入口；本任务不展示购买、支付、兑换码或不可用购买按钮，不展示服务器/开发信息。
- 会员中心付费入口（T-138/T-141）：`pages/membership/index` 在登录后读取 `GET /api/membership/products` 与 `GET /api/membership/payment/config`，按平台（`Taro.getSystemInfoSync().platform` 与构建目标）展示会员权益与充值：会员权益区展示免费/专业版对比与会员方案单选（会员类商品），只有一个“立即开通”按钮；积分充值区独立成卡，积分包（积分类商品）与自定义金额分段切换，只有一个充值按钮；自定义金额为整数元、最低 1 元、内部上限 100000 元且不在界面展示，按 `points_per_yuan` 预览到账积分；下单调用 `POST /api/membership/orders`（自定义充值传 `custom_amount_yuan`）后用 `Taro.requestPayment` 调起微信支付（不使用小程序虚拟支付），支付成功回调后轮询 `GET /api/membership/orders/:id` 并在 `delivered` 时刷新会员/积分；取消或失败时查单必要后调用关闭接口并给出提示，重复点击禁用。iOS 默认不展示在线购买，只展示“暂不支持在线购买，请使用兑换码或联系客服”提示；支付开关关闭、商户未配置、H5/抖音构建不支持时同样只展示提示与客服入口。兑换码不在会员中心展示，移至个人中心入口进入 `pages/redeem/index`（输入兑换码调用 `POST /api/membership/redeem`，显示兑换结果与当前会员/积分摘要，并可联系客服）；“联系客服”跳转现有 `pages/contact/index`。支付错误统一中文提示，不展示服务器地址、开发信息或商户密钥。
- 登录与安全：登录后可在用户中心进入 `pages/password/index` 设置/修改登录密码；`POST /api/me/password` 对无密码的微信注册账号允许在已登录状态以空当前密码设置初始密码，已有密码账号必须校验当前密码；成功后 `token_version+1` 使旧 token 失效，小程序使用新密码自动重新登录以保持会话。修改成功后旧 Cookie/Bearer 立即 401。
- 复盘悬浮入口与归档：复盘从底部导航抽离为 `components/ReviewFab` 可拖动小型胶囊悬浮按钮（带笔图标），显示在首页、策略、回测及主要业务页，隐藏于“我的”、登录、文档、密码、复盘归档/详情页及纯表单页；支持触摸拖动、松手吸附屏幕左右边缘、避开底部导航与安全区并持久化位置；点击打开底部快速复盘弹层（默认当天、可改日期、编辑/预览、保存失败保留草稿、查看全部复盘）；未登录点击跳登录；归档页 `pages/notes/index` 与详情/编辑页 `pages/note-detail/index` 保留完整 Markdown 预览/原文切换。
- 日期控件与历史数据联动：新增 `components/DateSheetPicker` 底部选择弹层；首页交易日、指标筛选/录入日期、策略追踪补齐日期范围、新建回测日期范围均只从 `GET /api/miniprogram/public/dates`（或指标日期列表）返回的有历史数据交易日中选择，显示当日行情条数与覆盖较少提示；无历史数据时给出明确空态/不可提交提示，回测默认区间优先选择覆盖充足的交易日。
- 联系我们与反馈：用户中心平台文档区提供「联系我们」入口（游客与登录用户均可用），`pages/contact/index` 支持类型（功能建议/问题反馈/数据疑问/其他）、可选联系方式、反馈正文（5–2000 字）提交与成功态；后端存入 `public.contact_messages`。网页版管理端新增 `/contact-messages` 用户反馈管理页（状态筛选、搜索、查看详情、处理状态/管理员备注、删除）。
- 支付管理（T-137/T-138）：网页版管理员页面 `/payment`（导航「管理 → 支付管理」）提供在线支付总开关/iOS 在线支付开关/自定义充值积分比例（`points_per_yuan`）与商户配置状态、商品名称/价格/天数/积分/上下架编辑、订单列表与状态搜索/同步/关闭/退款、兑换码批量生成/筛选/复制/停用；普通用户不可见并受管理员路由守卫。
- 视觉约定：按 `docs/DESIGN.md` 的浅/深双主题单色 tokens 独立设计移动端玻璃界面：冷灰渐变画布、半透明玻璃卡片与柔和阴影、反色胶囊主操作、无边框数据瓦片、玻璃胶囊悬浮四栏 Dock（本地位图线性图标）、可拖动小型胶囊式复盘悬浮入口与底部玻璃复盘弹层、列表卡片替代桌面宽表、Canvas 2D 折线图 `components/LineChart`、底部交易日选择弹层；字体采用系统中文无衬线 + 等宽数字，避免负字距与过细字重；**行情涨跌色采用红涨绿跌**（`--up` 红、`--down` 绿，错误/危险使用独立 `--danger`）；不复用 Web 端、Web 手机端或旧版原生页面样式类，页面样式由 `app.scss` 的 `--gl-*` tokens 派生，不硬编码主题色。
- 界面与流程优化（T-141）：底部“策略”页合并策略指标与策略追踪，不再分两个子页面（旧 `pages/tracking/index` 仅重定向到策略页）；不展示指标筛选/命中趋势/近期指标区。顶部提供“一句话配置策略”输入（解析按钮与输入框留足间距），必须先“解析并预览命中”（展示已识别条件/未识别片段、命中/涨停/炸板统计及命中票样本，样本最多 50 只；预览卡可手动展开/收起），确认后再保存为新策略（自动生成唯一名称，可再编辑）。保留原首页横向「策略指标」概览卡片（最新自动指标日期与各策略命中/涨停/炸板/封板率/炸板率）到策略页，标题栏提供“策略管理”抽屉入口；交易策略不再单独成卡，改为追踪快照卡片内的下拉选择器，切换后加载对应策略追踪数据。策略管理为页内底部抽屉（列表、新建/编辑名称与条件、启停、删除；旧 `pages/strategy-manage/index` 仅重定向到策略页）；策略指标概览卡片来源标签简化为“自动/手动”，点击卡片进入 `pages/strategy-metrics/index?strategy_id=` 查看该策略的历史趋势（来源与日期筛选，命中/涨停/炸板/封板率/炸板率切换，LineChart 趋势图与历史指标列表）；命中明细改为固定高度内部滚动、触底自动续载（每批 10 只，不使用底部“加载更多”按钮）；策略页与常用控件高度/间距整体适度收紧；一句话输入框与策略管理输入框不再内嵌选股示例，仅保留简短占位提示；一句话卡片右上角改为轻量提示“查询条件不存在？联系我们尽快补充”，点击跳转 `pages/contact/index`；追踪快照取消日期快捷 chip，改为交易策略下拉框右侧的单一快照日期选择控件，历史快照弹层保留区间查看与补齐（历史快照弹层）、后续 1/2/3 日表现、可折叠“筛选依据”条件计数、命中票后续表现与可展开参数（板块/振幅/自由流通市值/连板/查看个股），移除逐票证据明细与条件漏斗进度条；历史快照弹层支持区间统计（当前版本/旧版本/未计算）、按日查看与一次补齐历史任务进度/取消。回测主页面 `pages/backtests/index` 采用页内“新建回测 / 回测记录”切换：记录列表不再是整个回测页，只是其中一个功能页签；新建回测配置直接嵌入回测主页面（不再跳转独立页面，旧 `pages/backtest-create/index` 仅兼容重定向到 `?mode=create`），切换页签保留已填表单。新建配置按网页版回测能力重构为完整可编辑配置：不预设也不自动选择策略，必须显式选择策略（不配置策略版本，默认使用该策略当前最新 IR），并展示区间（需 T/T+1/T+2 日线覆盖）；建仓/加仓/减仓/清仓四组买卖规则初始全部为空，不预填任何规则、条件、字段、操作符、值、周期、仓位、减仓比例或清仓时点（以类似“撮合级别”的分段小导航“建仓/加仓/减仓/清仓”切换当前组；条件字段/操作符/值/周期在单行内编辑，支持多条件且/或、规则顺序、动作仓位/减仓比例/清仓判断时点）。资金与仓位（初始资金、每次权益比例、同票最多买入、最大持仓数、最长持有日、单票/总仓上限）及撮合与费用（自动/分钟/日线撮合级别默认不选中，成交假设触板即成交为固定说明，完整度告警阈值、滑点、佣金率、最低佣金、印花税、过户费均默认留空）不预填任何默认值；“资金与仓位”与“撮合与费用”卡片可折叠/展开，折叠时显示关键配置摘要（未填显示待填/待配置）。不提供“建仓当天允许加仓”界面选项（配置固定为 `allow_add_on_entry_day=false`）；“日内打板熔断”开关与“允许打板成交笔数”（1~99，默认留空）放在资金与仓位卡片内。点击开始回测前先做完整检测：必须选择策略与有效日期、至少配置一条建仓规则、规则必须含有效触发条件/字段/操作符/值/周期/仓位或比例/时点，资金仓位、撮合与费用各字段必填且范围合法；检测不通过时按“基础设置/买卖规则/资金与仓位/撮合与费用”分组汇总（弹窗+页内错误列表）并自动展开对应卡片、切到出错规则组，不发起请求。所有参数由本页显式表单构建并提交 `POST /api/backtests`，不在后台静默使用默认交易剧本；字段来自 `GET /api/ir/schema`。策略、规则字段/操作符/值/逻辑/仓位/清仓时点等选择项使用页内直接展开的下拉菜单（`SelectDropdown`），不使用原生底部抽屉选择器；日期仍使用交易日弹层。多输入框行（资金仓位、费用网格与规则条件行）不得被输入框挤满整行：输入框设置紧凑最大宽度/留白并保留行内间距。网页版回测新建配置的买卖引擎同步采用网页分段小导航（建仓/加仓/减仓/清仓）切换当前组，仅展示当前组规则，样式与小程序分段小导航一致。回测详情页展示可读的本次配置（撮合/仓位/费用/风控/逐条规则条件）而非原始 JSON、收益/资金曲线切换、订单成交分钟/费用/实际换手率/整票收益率/可读触发原因。个人中心移除版本信息卡片，仅显示当前版本号；新增“兑换中心”入口进入独立 `pages/redeem/index`（兑换码输入、结果与当前会员/积分摘要），会员中心不再放置兑换码。会员中心重设计为：会员状态/积分/签到 Hero、会员权益对比 + 会员方案单选 + 单一“立即开通”按钮、独立“积分充值”卡片（积分包/自定义金额切换 + 单一充值按钮）、我的额度、积分流水；不再逐商品重复购买按钮。颜色约束：绿色仅用于下跌/跌停相关（`--down`、`gl-down`、`badge.fall`）；成功/启用/完成/会员生效等非下跌状态改为中性或信息色，不使用绿色文字/标签或浅绿背景。导航与安全区：原生导航栏背景与页面顶部背景一致（浅色 `#f8f9fc`、深色 `#0d0d10`），`syncNavigationBar()` 在页面显示时调用 `hideHomeButton` 隐藏原生返回首页按钮（底部 Dock 已提供首页导航）；沿用安全区、底部 Dock/FAB 避让、触控热区（主按钮 88rpx、小按钮 80rpx、chip 78rpx、日期控件 76rpx、分段项 72rpx、Sheet 关闭 72rpx、复盘 FAB 最小 68×40px）、长文本换行防溢出；`app.config.ts` 开启 `darkmode: true` 并以 `theme.json` 配置原生导航栏/窗口背景，页面样式仅用 `--gl-*` tokens；WXSS 不支持 `prefers-reduced-motion` 媒体查询，不写入全局 WXSS。细节约定见 `docs/DESIGN.md` 第 8 节。
- 业务接口范围：登录/注册 `GET /api/miniprogram/auth/config`、`POST /api/miniprogram/auth/wechat/login`、`POST /api/login`；公共游客 `GET /api/miniprogram/public/overview`、`GET /api/miniprogram/public/market`、`GET /api/miniprogram/public/stocks/search`、`GET /api/miniprogram/public/stocks/:code`、`GET /api/miniprogram/public/stocks/:code/bars`；登录后 `GET /api/me`、`PUT /api/me`、`POST /api/me/password`、`GET /api/miniprogram/overview`、策略 CRUD 与启停/删除、`GET /api/metrics/dates`、`GET/POST/PUT /api/metrics*`、`GET /api/strategies/:id/pick-days`、`GET /api/strategies/:id/picks`、`POST /api/strategies/:id/auto`、`POST/GET /api/screening/jobs*` 与取消、回测列表/详情/成交/逐日/创建/取消/收藏/删除、复盘列表/详情/保存、`GET /api/version/check`、`GET /api/legal/docs*`、`GET /api/membership/plans`、`GET /api/membership/products`、`GET /api/membership/payment/config`（公开）、`GET /api/membership/me`、`POST /api/membership/checkin`、`GET /api/membership/points/ledger`、`POST/GET /api/membership/orders*`（仅创建/查询/关闭本人订单）、`POST /api/membership/redeem`。不包含任何管理端入口或管理员 API 适配。
- 启动说明：`miniprogram/README.md` 记录 Taro 多端构建、本地微信 DevTools 导入 `dist/weapp/`、抖音产物 `dist/tt/`、登录双模式、游客与受保护页面、悬浮复盘、版本门禁、合法域名与 API 适配清单。

### 移动端布局约定［已实现·T-124］
- 断点：`<768px`（Tailwind `md` 以下）为手机端，验收基线 360×800 / 390×844 / 430×932；`md` 及以上保留桌面侧栏、固定高度与双栏交互。手机端按移动端交互重新组织，不是桌面版缩小：
  - 全局壳：紧凑顶栏显示「观澜 / 当前页面」；主内容区独立纵向滚动，底部五栏导航「回顾 / 追踪 / 回测 / 复盘 / 更多」作为独立占位栏位于滚动区之外（滚动条不覆盖导航），「更多」打开抽屉菜单（数据页面、导出、主题、退出）。全局滚动条使用细透明轨道 + 半透明滑块，手机端主滚动区滚动条在底部导航上方结束；`PageHeader` 在手机端不再重复展示标题与说明（仅保留必要操作按钮或隐藏）。
  - 移动端控件：Button 各尺寸、Select、Input、DatePicker、app-control 使用紧凑手机端高度（普通按钮/输入约 32–36px，次级与图标按钮约 28–32px），不再沿用桌面触摸大块尺寸；弹窗底部按钮按需纵向排列。
  - 弹窗与浮层：Dialog / AlertDialog / Sheet / Popover 宽度不超过视口减边距、高度受 `100dvh` 约束并内部滚动；手机端优先底部抽屉/全屏面板。
  - 策略回顾：大盘全景在手机端压缩为统计卡 + 可展开「查看涨跌分布」，搜索独立成行；主筛选收进「筛选与显示」底部抽屉（日期范围、交易策略、显示指标、阈值、指标来源、图表全览），主界面仅保留预设/日期范围与一行紧凑筛选摘要 + 策略管理/录入入口。
  - 策略追踪：隐藏桌面说明与大幅筛选依据（筛选依据可展开），手机端使用策略/日期一行、汇总与后续天数/历史/重算一行、快照日横向滚动的紧凑控制卡；命中票列表默认首 12 只 + 「加载更多」，每行默认仅展示代码/名称/状态/收盘/涨幅，点击行打开个股 K 线弹窗，点击行尾展开按钮查看板块/振幅/自由流通市值/连板/后续涨幅，不显示桌面宽表。
  - 策略回测：主界面直接展示所选运行结果；「新建回测」与「运行记录」通过按钮打开全屏手机面板（顶部标题 + 关闭），配置面板内规则/仓位/费用纵向排布，运行记录选中后关闭面板并切换结果；手机端数据提示默认折叠为「数据提示（N）」、核心指标三列紧凑展示；成交明细默认首 12 条 + 「加载更多」，每行默认仅展示方向/代码/名称/日期分钟/股数/换手率/价格与卖出盈亏，点击行打开个股 K 线弹窗，点击行尾展开按钮查看金额/费用/盈亏率/规则原因。
  - 复盘记录、数据健康、采集记录、数据集详情、数据导入、解析维护：隐藏/折叠桌面说明与说明性段落，操作按钮按移动端换行；数据导入文件明细与最近导入记录改卡片，数据集数据浏览保留受控横向滚动并提示滑动；解析维护固定宽控件在窄屏收敛，复杂表单纵向排布。
- 宽表仅在数据浏览等动态列场景保留容器内受控横向滚动，并在手机端给出滑动提示；长文本/文件名/错误/JSON 自动换行或截断，弹窗/全屏面板内操作可滚动到达。

## 为未来预留的架构决策（当前不实现，但不得设计成阻碍它们）
- 指标数据存在「手动录入」与「自动计算」两种来源，数据模型需能区分（见下文 source 字段）。
- 日期体系走内置 A 股交易日历（周末 + 法定节假日对应休市），录入默认日期仍为当天自然日。
- 导航栏右侧为工具区，未来扩展通知铃铛与任务状态，业务菜单不占右侧。
- 策略的「人类可读说明」与「可执行策略参数」在概念上分离：说明存 current_detail，结构化参数存 strategies.params（JSON），互不混入。
- 分钟级与实时行情：1 分钟 bar 永久保留；5/15/30/60 分钟由 1 分钟聚合派生，不单独向上游抓取；日线仍以上游日线为权威，不用分钟反推。实时数据是约 3 秒快照（非逐笔），原始快照短期落本地 spool 供离线重算，长期只保留聚合后的分钟线。
- 日线热/冷分层：近期日线保留在 PostgreSQL 热存，更早分区导出 Parquet 冷归档并可随时取回（T-94）。

## SQL 方言（PostgreSQL）
- 主键：`INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY`
- 占位符：`$1` / `$2` / …
- 时间与日期字段仍为 TEXT，语义不变（ISO8601 / YYYY-MM-DD）
- 显式例外：`datasource.minute_bars.ts` 用 `TIMESTAMPTZ`（分钟开始时间，`Asia/Shanghai`）。这是 TimescaleDB 按时间分块/压缩的硬要求，也避免字符串时间参与分区裁剪；该表 `date TEXT` 仍作交易日台账键
- 外键、UNIQUE、索引定义与字段语义见各表

## 多用户架构［已实现·T-128/T-129/T-130］
- 每个用户对应一个独立 PostgreSQL schema，命名规则 `user_<id>`（例如 `user_1`）；业务表（strategies / strategy_revisions / strategy_metrics / selection_picks / review_notes / schedule_* / backtest_* / backfill_jobs / screening_jobs 等）全部建在该用户 schema 内。
- 平台任务记录锚点：`schedule_runs` / `schedule_sessions` / `backfill_jobs` 属于公共数据采集与回填台账，只在默认用户 schema（`DEFAULT_USER_ID`，缺省 `user_1`）保存一份并由管理员接口读写；其他用户 schema 中的同名表不承载平台任务，也不随用户数重复执行公共采集。
- `public.users` 存用户元数据、角色/状态、登录凭证与 token 版本；`public.user_identities` 存外部身份绑定（provider/openid/unionid/user_id），T-133 起微信小程序使用 `provider=wechat`，抖音等平台 provider 架构预留。
- 建表脚本参数化：传入 schema 名执行，repository 不硬编码 schema 名；请求级 `search_path` 指向当前登录用户的 `user_<id>` schema，数据访问走当前请求绑定的连接，跨用户 id 查询不可见（返回 404/空结果）。后台用户任务使用独立任务上下文（不继承 HTTP 请求上下文）显式绑定目标用户 schema。
- 启动引导与迁移：`Bootstrap` 创建/迁移 `public.users` 与 `public.user_identities`；旧单用户库中已有用户升级为 `admin`；遍历全部用户创建/补齐 `user_<id>` schema 与全部业务表；策略 IR 迁移、快照版本迁移与 IR 修复同样遍历全部用户 schema 并保持幂等。默认管理员缺失时由 `INITIAL_USERNAME` / `INITIAL_PASSWORD` 创建，`password_hash` 为空时写入 bcrypt。
- 认证中间件：除 `POST /api/login` 外全部 `/api/*` 需登录；支持 Web Cookie `sid` 与 API `Authorization: Bearer <token>`；禁用用户、删除用户、token 过期或 `token_version` 不匹配均立即拒绝（401）。密码修改成功后递增 `token_version` 并清除 Cookie，旧 Cookie/token 立即失效。handler / service 业务逻辑不感知认证方式。
- 执行队列与实时买卖：`execution_intents` / `execution_configs` / `live_account` / `live_positions` 属于用户 schema，按当前登录用户隔离；本地 Agent 使用该用户的 Bearer token 鉴权 WebSocket 长连接，服务端按 `userID` 维护进程内连接表并主动推送（连接/重连先发 `snapshot` 未完成单，新建/状态变更发 `intent`）；Web 端 `/execution` 调用普通登录 API 管理该用户队列、盘中策略配置与实时账本。
- 交易内核分层：`internal/trade` 是与数据库/HTTP/WebSocket 无关的共享买卖引擎；`internal/service/backtest_engine.go` 与 `backtest_rules.go` 为回测适配器，`internal/service/live.go` 为盘中扫描适配器；`internal/service/execution_ledger.go` 负责人工成交回执入账。回测适配器不得重新复制价格求解/仓位数/费用规则，实时适配器不得自行实现另一套买卖条件判断。
- 权限矩阵与统一权限中间件：
  - 管理员（`role=admin`）：公共数据采集/导入/调度、数据健康/覆盖台账/回填与自动补齐、解析维护、用户管理，以及全部普通用户能力。对应路由组：`/api/admin/*`、`/api/schedule/*`、`/api/datasource/*`（仅 `GET /api/datasource/metadata` 对所有登录用户开放，用于数据集展示元数据）。
  - 普通用户（`role=user`）：策略、指标、追踪、筛选任务、回测、复盘、个人导出与设置、行情/个股只读查询。
  - 普通用户访问管理员路由返回 `403 {"error":"forbidden","code":"forbidden"}`；未登录/失效凭证返回 401。权限校验统一由 `auth.AdminOnly` 中间件完成，不在各 handler 重复判断。
- 用户创建：管理员通过 `POST /api/admin/users` 创建用户（默认 `role=user`），成功插入 `public.users`（bcrypt 密码哈希）、自动创建 `user_<id>` schema 与全部业务表；schema 初始化失败时清理用户行与半成品 schema。当前不开放自助注册接口。
- `GET /api/me` 返回当前登录用户 `{id, username, name, role, status}`；未登录 401。
- 用户管理与注册策略（T-129/T-135）：管理员在 `/users` 页面与 `/api/admin/*` API 管理用户（列表搜索/筛选、创建、改名/角色、启停、重置密码、删除保护，以及查看用户会员/积分、开通/续期/撤销会员、调整积分并显示流水理由）；默认不开放注册，`public.app_settings.registration_enabled` 控制开放自助注册开关，开放时 `POST /api/register` 创建普通用户并自动初始化独立 schema；Web 登录页不展示注册入口与开放注册说明（个人自用），后端注册接口与管理开关保留。所有登录用户可访问 `/profile` 个人中心查看账号/权限、修改自己的显示名与登录密码；前端导航侧栏提供个人入口与账号快捷区，手机端「更多」菜单提供个人中心入口；按角色隐藏「数据」「管理」分组，普通用户直接访问管理员路由重定向首页。
- 平台/用户任务边界（T-130）：公共行情数据集采集、齐全判定、数据健康/覆盖台账自愈、公共数据回填与自动补齐均为平台任务，只执行一次；自动选股、指标与命中池快照、策略筛选历史补齐（screening jobs）与回测为用户任务，按 `user_<id>` schema 隔离执行。
- 调度遍历与容错（T-130）：每日采集会话在公共数据齐全后遍历 `public.users` 中 `status=active` 的账号，逐用户绑定 schema 执行自动选股，候选/指标/漏斗/命中快照只写该用户 schema；无启用策略的用户记为成功空操作，单用户失败只记录该用户失败并继续其余用户。`schedule_runs.steps` 为每个用户输出 `selection:user_<id>` 步骤，失败日志带 `user_id` 与 `task=selection`；任一用户失败时会话 `selection_done=false`、状态 `needs_attention`，但其他成功用户的结果保留。筛选补齐 worker 与启动自愈同样遍历活跃用户 schema，各用户队列独立，单用户失败日志带 `user_id` 与任务名；回测后台任务按创建者 `user_id` 显式绑定 schema 执行并记录带 `user_id` 的失败日志。
- 任务边界历史：T-128 完成认证升级、角色/权限中间件、管理员创建用户、修改密码与全部用户 schema 幂等迁移；T-129 完成用户管理后台、注册开关与权限矩阵前端入口；T-130 完成多用户下的后台调度、公共数据单次采集与筛选/回测隔离。
- 会员与积分（T-135）：会员套餐/额度、会员状态、积分账户/流水、签到与管理员审计数据均存 `public` schema（不入 `user_<id>` schema）；管理员账号默认拥有全量权益（额度返回 0 表示不限）。免费/专业版初始额度与权益由 `public.membership_plans` 种子维护：免费版策略 3、每月回测 3 次、单次回测最多 30 个交易日、策略追踪最近 20 个交易日；专业版策略 20、每月回测 100 次、回测与追踪不限。现有超额数据不追溯删除，仅限制新建/新操作；会员到期或撤销后已有数据可读可删，不能继续新建超额内容。
- 支付与兑换（T-137）：`public.payment_products` 种子商品（专业版月卡/季卡/年卡与积分包，价格可在管理端调整）、`public.payment_orders`、`public.payment_refunds`、`public.redemption_codes` 均存 `public` schema；在线支付使用普通微信支付商户号小程序支付（API v3，`wx.requestPayment`），不使用小程序虚拟支付或外部支付链接。服务端配置：`WECHAT_APPID`（或 `WECHAT_PAY_APPID`）、`WECHAT_PAY_MCH_ID`、`WECHAT_PAY_API_V3_KEY`、`WECHAT_PAY_CERT_SERIAL_NO`、`WECHAT_PAY_PRIVATE_KEY`（PEM 文件路径或内容）、`WECHAT_PAY_PLATFORM_PUBLIC_KEY`/`WECHAT_PAY_PLATFORM_CERT`（验签公钥或平台证书，二选一）、`WECHAT_PAY_NOTIFY_URL`（缺省 `https://ceyan.ccwu.cc/api/payments/wechat/notify`）、`WECHAT_PAY_API_BASE`（缺省官方地址，可覆盖测试）；密钥只从部署环境读取，不入库、不入仓库、不进日志。支付开关默认关闭，管理员在 `/payment` 页面配置；Android/鸿蒙/Windows/开发者工具默认走在线支付，iOS 默认只展示兑换码/客服入口，配置 `payment_ios_enabled=true` 后才允许 iOS 下单；开关仅用于维护、故障降级、灰度或支付能力未就绪阶段，提审版本展示能力须与线上真实能力一致，不得用于审核期隐藏付费功能。自定义充值：用户输入整数金额最低 1 元（内部上限 100000 元，不在界面展示），按 `points_per_yuan`（缺省 10）计算到账积分并生成 `custom_points` 积分订单；预置积分包仍按商品价格售卖。微信支付要求真实微信登录 openid，本地 `WECHAT_DEV_LOGIN` 生成的 `dev:` openid 仅用于开发登录，不能用于真实微信支付下单。

## 数据模型

### users（用户，public schema）［已确认·T-128］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- name TEXT NOT NULL　—— 显示名
- username TEXT NOT NULL UNIQUE
- password_hash TEXT NOT NULL DEFAULT ''　—— bcrypt；空表示尚未写入初始密码
- role TEXT NOT NULL DEFAULT 'user'　—— `admin` / `user`；旧单用户数据迁移为 `admin`，引导默认管理员为 `admin`
- status TEXT NOT NULL DEFAULT 'active'　—— `active` / `disabled`；禁用后拒绝登录并立即拒绝既有 Cookie/Bearer token
- last_login_at TEXT NOT NULL DEFAULT ''　—— 最近成功登录时间（ISO8601）
- password_changed_at TEXT NOT NULL DEFAULT ''　—— 最近修改/初始化密码时间（ISO8601）
- token_version INTEGER NOT NULL DEFAULT 0　—— 会话 token 失效版本；修改密码时递增，旧 token/Cookie 立即失效
- created_at TEXT NOT NULL（ISO8601）
- 规则：业务数据不落在本表；本表仅作用户身份、登录凭证、角色状态与 schema 对应
- 规则：不提供自助注册接口；密码不以明文写入仓库或日志，返回体不包含 password_hash/token_version

### user_identities（外部身份绑定，public schema）［已实现·T-128/T-133］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- user_id INTEGER NOT NULL　—— FK users.id ON DELETE CASCADE
- provider TEXT NOT NULL　—— 身份提供方（`wechat` 已实现；`douyin` 等预留）
- openid TEXT NOT NULL
- unionid TEXT NOT NULL DEFAULT ''
- created_at TEXT NOT NULL（ISO8601）
- UNIQUE(provider, openid)；索引：idx_user_identities_user (user_id)
- 规则：T-133 起 `provider='wechat'` 用于微信小程序 `wx.login` code 换取 openid/unionid 后绑定用户；首次登录自动创建普通用户（`role=user`）并写入本表；`provider='douyin'` 等后续平台通过同一 provider 抽象接入；暂不提供账号绑定/解绑 UI

### app_settings（平台配置，public schema）［已实现·T-129］
- key TEXT PRIMARY KEY　—— 配置键
- value TEXT NOT NULL DEFAULT ''　—— 配置值（文本/布尔字符串）
- updated_at TEXT NOT NULL DEFAULT ''（ISO8601）
- 规则：当前使用 `registration_enabled`（`true`/`false`，缺省关闭）；`payment_enabled`、`payment_ios_enabled`（`true`/`false`，缺省关闭，T-137）与 `points_per_yuan`（自定义充值每 1 元到账积分，缺省 10，T-137/T-138）由管理员通过支付配置接口修改，立即生效

### app_versions（客户端版本管理，public schema）［已实现·T-131］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- app TEXT NOT NULL　—— `web` / `miniprogram`；CHECK 约束
- platform TEXT NOT NULL　—— `web` / `wechat`；CHECK 约束
- version TEXT NOT NULL　—— 语义化版本 `X.Y.Z`（数字主/次/修订号，不允许前导零）
- build INTEGER NOT NULL DEFAULT 0　—— 客户端构建号（非负整数）
- min_supported_version TEXT NOT NULL DEFAULT ''　—— 最低兼容版本（语义化版本；空表示不限制）
- api_compat_version INTEGER NOT NULL DEFAULT 0　—— API 兼容版本（非负整数）
- status TEXT NOT NULL DEFAULT 'draft'　—— `draft` / `active` / `archived`；CHECK 约束
- force_update BOOLEAN NOT NULL DEFAULT FALSE　—— 是否强制更新
- release_notes TEXT NOT NULL DEFAULT ''　—— 发布说明
- published_at TEXT NOT NULL DEFAULT ''　—— 发布/回滚生效时间（ISO8601；草稿为空）
- created_at TEXT NOT NULL（ISO8601）
- created_by INTEGER NOT NULL DEFAULT 0　—— 创建者 `public.users.id`（不设级联删除）
- UNIQUE(app, platform, version)；部分唯一索引 `idx_app_versions_one_active ON (app, platform) WHERE status = 'active'` 保证同一 app/platform 最多一个 active；索引 `(app, platform, status, id DESC)`
- 规则：平台独立版本表，与 `strategy_revisions` 及 parser `grammar_versions` 完全无关，禁止混用；草稿不对外生效；发布新版本时同一事务内将旧 active 归档；发布 archived 版本即回滚；归档 active 后该 app/platform 可暂无生效版本；版本号/最低兼容版本用语义化 `X.Y.Z` 校验；公开检查只读 active

### contact_messages（用户反馈，public schema）［已实现·T-133］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- user_id INTEGER NOT NULL DEFAULT 0　—— 登录用户 id；游客为 0
- username TEXT NOT NULL DEFAULT ''　—— 提交时的用户名快照
- name TEXT NOT NULL DEFAULT ''　—— 显示名/游客填写名称
- contact TEXT NOT NULL DEFAULT ''　—— 可选联系方式（邮箱/微信号等）
- category TEXT NOT NULL DEFAULT 'other'　—— `suggestion` / `bug` / `data` / `other`
- content TEXT NOT NULL　—— 反馈正文（去空白后 1..2000 字符）
- status TEXT NOT NULL DEFAULT 'new'　—— `new` / `read` / `resolved`；CHECK 约束
- admin_note TEXT NOT NULL DEFAULT ''　—— 管理员处理备注（≤2000 字符）
- created_at TEXT NOT NULL、updated_at TEXT NOT NULL（ISO8601）
- 索引：`idx_contact_messages_status (status, id DESC)`
- 规则：游客与登录用户均可提交；登录态有效时自动绑定当前用户信息；管理员可筛选/搜索、更新处理状态与备注、删除；普通用户不能访问管理接口

### membership_plans（会员套餐与额度，public schema）［已实现·T-135］
- code TEXT PRIMARY KEY　—— `free` / `pro`（`free` 免费版，`pro` 专业版）
- name TEXT NOT NULL
- is_paid BOOLEAN NOT NULL DEFAULT FALSE
- strategy_limit INTEGER NOT NULL DEFAULT 0　—— 策略数量上限；0 表示不限
- monthly_backtest_limit INTEGER NOT NULL DEFAULT 0　—— 每自然月（北京时间）回测次数上限；0 表示不限
- backtest_max_days INTEGER NOT NULL DEFAULT 0　—— 单次回测最多交易日数；0 表示不限
- tracking_history_days INTEGER NOT NULL DEFAULT 0　—— 策略追踪最近可查看交易日数；0 表示不限
- sort_order INTEGER NOT NULL DEFAULT 0、updated_at TEXT NOT NULL DEFAULT ''
- 规则：启动引导幂等种子写入 `free`（3/3/30/20）与 `pro`（20/100/0/0），`ON CONFLICT DO NOTHING` 保留已有配置；额度检查统一读本表，不在前端或 handler 复制限额

### user_memberships（当前会员状态，public schema）［已实现·T-135］
- user_id INTEGER PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE
- plan_code TEXT NOT NULL、status TEXT NOT NULL DEFAULT 'active'　—— `active` / `revoked`（CHECK）
- started_at TEXT NOT NULL DEFAULT ''、expires_at TEXT NOT NULL DEFAULT ''、source TEXT NOT NULL DEFAULT ''、updated_at TEXT NOT NULL DEFAULT ''
- 规则：无行或 `status != 'active'` 或 `expires_at <= now` 时有效套餐为 `free`（过期行 `expired=true` 保留原到期时间）；管理员通过管理接口开通/续期/撤销并写入 `membership_audit`；管理员角色本身在权限解析中默认获得全量权益，无需会员行

### membership_audit（会员操作审计，public schema）［已实现·T-135］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY、user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE
- actor_id INTEGER NOT NULL DEFAULT 0、action TEXT NOT NULL（`grant` / `extend` / `revoke`）
- plan_code TEXT NOT NULL DEFAULT ''、expires_at TEXT NOT NULL DEFAULT ''、reason TEXT NOT NULL DEFAULT ''、created_at TEXT NOT NULL
- 索引：`idx_membership_audit_user (user_id, id DESC)`

### points_accounts（积分账户，public schema）［已实现·T-135］
- user_id INTEGER PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE
- balance INTEGER NOT NULL DEFAULT 0 CHECK (balance >= 0)
- total_earned INTEGER NOT NULL DEFAULT 0 CHECK (total_earned >= 0)、total_spent INTEGER NOT NULL DEFAULT 0 CHECK (total_spent >= 0)
- updated_at TEXT NOT NULL DEFAULT ''
- 规则：所有积分增加/扣减在事务内锁定本行；余额不得为负，无现金余额/提现概念

### point_transactions（积分流水，public schema）［已实现·T-135］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY、user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE
- delta INTEGER NOT NULL CHECK (delta <> 0)、balance_after INTEGER NOT NULL CHECK (balance_after >= 0)
- type TEXT NOT NULL　—— 当前 `checkin` / `admin_adjust`（后续由支付/兑换任务扩展）
- ref_type TEXT NOT NULL DEFAULT ''、ref_id TEXT NOT NULL DEFAULT ''、reason TEXT NOT NULL DEFAULT ''、actor_id INTEGER NOT NULL DEFAULT 0
- idempotency_key TEXT NOT NULL DEFAULT ''、created_at TEXT NOT NULL
- 索引：`idx_point_transactions_user (user_id, id DESC)`；部分唯一索引 `idx_point_transactions_idempotency (user_id, idempotency_key) WHERE idempotency_key <> ''`
- 规则：流水只增不改；管理员调整需非空原因并记录 `actor_id`；签到使用 `checkin:<YYYY-MM-DD>` 幂等键

### checkin_records（每日签到，public schema）［已实现·T-135］
- user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE、checkin_date TEXT NOT NULL（北京日期 `YYYY-MM-DD`）
- streak INTEGER NOT NULL DEFAULT 1、reward INTEGER NOT NULL DEFAULT 0、created_at TEXT NOT NULL
- PRIMARY KEY (user_id, checkin_date)
- 规则：每日签到基础 +5 积分，连续第 7 天（`streak % 7 == 0`）额外 +20；同一用户同一北京日期唯一，重复签到幂等返回 `already_checked_in=true`；签到与积分账户/流水同事务提交

### payment_products（支付商品，public schema）［已实现·T-137］
- code TEXT PRIMARY KEY　—— 如 `pro_month` / `pro_quarter` / `pro_year` / `points_100` / `points_500` / `points_2000`
- kind TEXT NOT NULL　—— `membership` / `points`（CHECK）
- name TEXT NOT NULL、price_cents INTEGER NOT NULL CHECK (price_cents > 0)
- duration_days INTEGER NOT NULL DEFAULT 0（会员天数）、points INTEGER NOT NULL DEFAULT 0（积分数量）
- plan_code TEXT NOT NULL DEFAULT ''（会员套餐 code）、active BOOLEAN NOT NULL DEFAULT TRUE、sort_order INTEGER NOT NULL DEFAULT 0、updated_at TEXT NOT NULL DEFAULT ''
- 规则：启动种子仅在 code 不存在时写入，保留管理员已修改价格/名称/状态；管理端可编辑名称、价格（分）、天数/积分、排序与上下架；kind 与字段约束由服务校验

### payment_orders（支付订单，public schema）［已实现·T-137］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY、order_no TEXT NOT NULL UNIQUE
- user_id INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE
- product_code / product_kind / product_name / price_cents / duration_days / points / plan_code　—— 下单时商品快照
- platform TEXT NOT NULL DEFAULT ''　—— 下单平台（android/ios/windows 等）；iOS 仅在 `payment_ios_enabled=true` 时允许
- status TEXT NOT NULL DEFAULT 'pending'　—— `pending` / `paid` / `delivered` / `closed` / `failed` / `refunding` / `refunded`（CHECK）
- prepay_id TEXT NOT NULL DEFAULT ''、transaction_id TEXT NOT NULL DEFAULT ''（部分唯一索引非空唯一）、paid_at / delivered_at / closed_at / error
- refund_no / refund_id / refund_amount_cents / refund_reason / refund_status / refunded_at　—— 最近一次退款状态
- created_at / updated_at TEXT NOT NULL
- 规则：金额以分存储；创建时保存商品快照；仅有效微信支付回调或主动查单可流转到已支付并发货（会员调用 `grantMembershipTx` 顺延/开通，积分调用 `addPointsTx` 记账，同一事务内订单置 `delivered`）；重复回调/查单幂等，不重复发放；退款不自动回收已发放权益，需管理员另行调整；已发货订单仅允许退款，待支付/失败订单可关闭

### payment_refunds（退款单，public schema）［已实现·T-137］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY、order_id INTEGER NOT NULL REFERENCES public.payment_orders(id) ON DELETE CASCADE
- out_refund_no TEXT NOT NULL UNIQUE、refund_id TEXT NOT NULL DEFAULT ''、amount_cents INTEGER NOT NULL CHECK (amount_cents > 0)
- status TEXT NOT NULL CHECK (status IN ('processing','success','failed'))、reason / error、created_by INTEGER NOT NULL DEFAULT 0
- created_at / updated_at TEXT NOT NULL；索引 `idx_payment_refunds_order (order_id, id DESC)`
- 规则：每笔退款创建独立单号并审计；微信退款回调或主动查询更新状态；失败时订单恢复为 `delivered` 并记录错误；退款成功后订单不回收权益

### redemption_codes（兑换码，public schema）［已实现·T-137］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY、code TEXT NOT NULL UNIQUE（大写 `XXXX-XXXX-XXXX-XXXX`）
- kind TEXT NOT NULL CHECK (kind IN ('membership','points'))
- plan_code TEXT NOT NULL DEFAULT ''、duration_days INTEGER NOT NULL DEFAULT 0、points INTEGER NOT NULL DEFAULT 0
- status TEXT NOT NULL DEFAULT 'unused' CHECK (status IN ('unused','used','disabled'))
- batch_no / note / expires_at TEXT NOT NULL DEFAULT ''、created_by INTEGER NOT NULL DEFAULT 0、created_at TEXT NOT NULL
- used_by INTEGER NOT NULL DEFAULT 0、used_at TEXT NOT NULL DEFAULT ''、disabled_at TEXT NOT NULL DEFAULT ''、updated_at TEXT NOT NULL DEFAULT ''
- 索引：`idx_redemption_codes_status (status, id DESC)`、`idx_redemption_codes_batch (batch_no, id DESC)`
- 规则：批量生成 1..200 个，会员码必须指向付费套餐与 1..3650 天，积分码必须为正积分；一次性核销在事务内锁定行并置 `used`，会员码调用 `grantMembershipTx`（source=redeem，extend=true），积分码调用 `addPointsTx`（type=redeem，幂等键 `redeem:<id>`）；已使用/停用/过期/不存在均拒绝；管理员可停用未使用兑换码并查看核销信息

### strategies（交易策略，可改名）［已确认］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- name TEXT NOT NULL UNIQUE
- current_detail TEXT NOT NULL　—— 仅存人类可读的策略说明
- ir TEXT NOT NULL DEFAULT ''　—— 可执行条件树（JSON），引擎只执行它；见下方「策略 IR（条件树）」（T-82）
- params TEXT NOT NULL DEFAULT '{}'　—— 旧版固定参数（JSON），仅作兼容与迁移来源；引擎不再读取
- is_active BOOLEAN NOT NULL DEFAULT TRUE　—— 停用后仍保留历史指标，但不出现在录入选项
- sort_order INTEGER NOT NULL　—— 展示顺序，越小越前；创建时接到当前最大值 + 1
- created_at TEXT NOT NULL（ISO8601）
- updated_at TEXT NOT NULL（ISO8601）
- 规则：name 可修改，改成已存在名称时接口返回 409
- 规则：current_detail 发生变化时，自动向 strategy_revisions 插入新版本
- 规则：删除必须带 confirm=true，级联删除关联 metrics 与 revisions
- 规则：停用不删除历史指标；图表筛选仍显示停用策略

### strategy_revisions（策略内容改动记录）［已确认］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- strategy_id INTEGER NOT NULL（FK strategies.id ON DELETE CASCADE）
- detail TEXT NOT NULL　—— 该版本完整内容快照
- ir TEXT NOT NULL DEFAULT ''　—— 该版本条件树快照（T-82）
- params TEXT NOT NULL DEFAULT '{}'　—— 该版本旧版参数快照（仅兼容）
- note TEXT NOT NULL DEFAULT ''　—— 本次改动说明（可选）
- changed_at TEXT NOT NULL（ISO8601）
- 索引：idx_revisions_strategy (strategy_id, changed_at)
- 规则：创建策略时自动插入首条；只改名不改内容不生成；内容（detail / ir / params）变化即生成新版本

### 策略 IR（条件树）［已实现·T-82］
JSON：`{version, logic, conditions:[{field, op, value}]}`；`version=1`，`logic` 为 `and` / `or`，`conditions` 至少一条。
- 字段（白名单）：`pct_chg`（当日涨幅%）、`amplitude`（振幅%）、`open_pct`（开盘涨幅%）、`high_ratio`（最高/昨收）、`close`（元）、`free_float_mktcap`（亿元）、`total_mktcap`（总市值亿元，总股本 × 当日收盘价，选股与回测触发域，股本缺失按缺失处理）、`consecutive_count`、`list_days`（上市自然日）、`prev_limit_up`（上一交易日涨停）、`prev_limit_down`（上一交易日跌停，取上一交易日 `limit_pool.status='limit_down'` 行，无行按否）、`prev_consecutive_count`（上一交易日涨停时的连板数，取自上一交易日 `limit_pool` 的 `limit_up` 行；仅上一交易日涨停股有值，上游为空或昨日未涨停按缺失处理，条件不满足）、`is_st`、`board`（main/gem/star/bse）、`open_limit`（开盘价=涨停价）、`window_range_pct`（近 N 日区间高低差%，条件需带 `window`，1–250 个交易日，计算 `(区间最高-区间最低)/区间最低*100`；对应「最高价超过最低价 X%」的字面口径）、`window_amplitude_pct`（近 N 日区间振幅%，同花顺口径，计算 `(区间最高-区间最低)/区间前收*100`，区间前收 = 窗口前一交易日的收盘价）。两者都要求该股票在窗口内 N 个交易日都有日线；数据不齐时条件标记为缺失，不用不完整的窗口凑数。窗口涨跌停事件（仅选股域，`known_at=close`，需 `window` 1–250 个交易日，缺失按不满足处理）：`had_consecutive_board`（窗口内任一交易日 `limit_pool.status='limit_up'` 且连板数 ≥ 2，布尔）、`had_limit_up`（窗口内任一交易日 `limit_pool.status='limit_up'` 即收盘涨停，含首板与连板，布尔）、`had_limit_down`（窗口内任一交易日 `limit_pool.status='limit_down'`，布尔）；三者支持 `offset`：缺省 0 表示「近 N 日」包含当日（T-N+1..T），`offset=1` 表示「前 N 日」不包含当日（T-N..T-1），窗口内若有交易日缺少成功的 `limit_pool` 采集记录，未命中该事件的股票标记为缺失而不是按否处理。均线族（同时在选股与回测交易触发域，`known_at=intraday`，缺失按不满足处理）：`close_vs_ma_pct`（股价相对均线%，需 `window`，公式 `(P - MA_N(P)) / MA_N(P) * 100`）、`ma_compare_pct`（短周期均线相对长周期均线%，需 `window`+`window2`，公式 `(MA_window(P) - MA_window2(P)) / MA_window2(P) * 100`）、`ma_vs_prev_ma_pct`（均线相对昨日均线%，需 `window`，公式 `(MA_N(P) - 昨日完整 MA_N) / 昨日完整 MA_N * 100`，其中今日 `MA_N(P) = (前 N-1 日收盘和 + P)/N`，`P` 在选股为当日收盘价、回测触发为当前触发价，`昨日完整 MA_N` 为上一交易日完整 N 日简单均线；需要完整 N-1 日历史与昨日 N 日历史，不足/缺失按缺失不触发；零阈值在说明中显示为 `N日均线 < 昨日N日均线` 等直白关系）、`price_cross_up_ma`/`price_cross_down_ma`（股价上穿/下穿 N 日均线，布尔，需 `window`）、`ma_cross_up`/`ma_cross_down`（短周期均线上穿/下穿长周期均线即金叉/死叉，布尔，需 `window`+`window2`）。均线固定周期预置为 5/10/20/60/120/250 个交易日（中文别名：5日线、10日线、月线=20日线、季线=60日线、半年线=120日线、年线=250日线，支持 `MA5` 等写法）；均线为简单均线 SMA 且包含当前价格：对交易日 T 的周期 N，`MA_N(P) = (T 之前最近 N-1 个交易日收盘价之和 + P) / N`，选股 `P=当日收盘价`，回测交易触发 `P=当前触发价`（不使用未来数据）；上穿/下穿对比今日动态均线与昨日 `PrevMA`（上一交易日完整 N 日简单均线）及前收，需要历史满足完整 N 日/N-1 日窗口，不足时视为缺失。
- 操作符：数值字段 `gt/gte/lt/lte/eq/neq/between`（between 为 `[min,max]`）；布尔字段 `eq/neq`；`board` 为 `in`（数组）/`eq`/`neq`
- 校验：未知字段/操作符/类型、非有限数值、`between` 区间倒置一律 400 `invalid_ir`；允许空条件（保存后不命中任何票，用于「全部未识别」的策略，页面会提示）；无法表达的条件不改写、不静默丢弃，由文本解析记录为未识别片段
- 执行：引擎逐票计算上述字段并求值；需要但缺失的字段（如无自由流通市值）视为该条件不满足
- 迁移：启动时把 `ir` 为空的策略与修订按旧 `params` 编译为等价 IR（幂等）；之后引擎只读 IR
- 正文与条件的一致性：更新策略时，若正文有改动且客户端提交的 IR 与库中现存 IR 相同（说明没动条件、只是把旧条件回传），按新正文重新解析并覆盖 IR；若客户端提交了不同的 IR（手动在「高级」里调整过），以提交的 IR 为准。前端编辑正文会清空本地 IR，保存后立即回显服务端实际存储的条件
- 启动修复（策略 IR）：仅凭 `params` 编译会把「从未保存过参数」的老策略（`params` 为空或 `{}`）统一成默认条件，表现为多个策略筛出同一批票。启动时对满足「`params` 为空/`{}`、存储 IR 与默认参数编译结果逐字节相同、正文非空」的策略，按 `current_detail` 经 parser 重新解析（`record=false`，维护性重放不污染未识别统计）并覆盖 IR；parser 不可用或解析失败时跳过并记日志，不阻塞启动；其余策略不动，幂等
- 文本解析（已实现·T-115/T-116）：独立 parser 服务负责正文 → IR（声明式语法与版本化词条），主应用不内置解析规则；`ParseStrategyText`/`parseRules`/`synonymPairs` 等 Go 旧解析实现已删除。主应用通过 `PARSER_URL` 调用 `POST /parse`，并用统一条件核心校验返回 IR；未识别片段以 `warnings` 返回，不阻断保存。解析规则/词条维护见 `services/parser` 与 `docs/PARSER.md`
- 未识别记录（T-116 起由 parser schema 记录）：策略保存/更新时调用 parser `record=true`，写入 `parser.parse_unknowns` / `parse_unknown_samples`（截断样本与保留上限见 parser schema）；解析预览/回放/管理测试 `record=false` 不记录。旧 `strategy_parse_unknowns` 用户表已停止写入，T-118 已将其历史数据迁移到 parser schema 后删除（旧状态 new/mapped/ignored 映射为 open/resolved/ignored，样本按 parser 上限截断，历史样本 `grammar_version=0`）
- 用户词条（T-116 已移除普通用户入口与后端接口）：旧 `strategy_parse_lexicon` 用户表已由 T-118 迁移脚本报告后删除；旧自定义词条不自动迁入语法（避免静默改变解析语义），需由维护者按 `/parse-admin` 在语法版本中重建；词条/同义词/模板仅由维护者在 parser 语法版本中维护，发布新语法版本热加载，不改写历史 IR
- 兼容：创建/更新未提交 `ir` 时调用 parser 解析正文；显式提交与库中不同的 `ir` 时按统一条件核心校验后采用（不调用 parser）；正文与 IR 均未变化不触发解析。响应附带瞬态 `warnings`（不入库），提示未识别片段

### 统一条件契约（T-112 约定）［已实现·T-113/T-114］
- 统一条件节点：`{field, op, value, window?, window2?, offset?}`；条件组：`{logic: "and"|"or", conditions:[...]}`。选股 `StrategyIR` 保持 `{version, logic, conditions}`；回测交易规则 `trigger` 使用同一条件组结构；`action`/`at`/`size`/`fraction` 等动作与仓位字段不属于条件核心。`window` 为第一周期，`window2` 用于均线对比/金叉死叉的第二周期，均线字段周期限定为 5/10/20/60/120/250；`offset` 仅对声明 `offset_support` 的窗口事件字段有效（0=近 N 日含当日，1=前 N 日不含当日）。新字段统一名为 `ma_vs_prev_ma_pct`（中文名「均线相对昨日均线(%)」），同时属于 `screening` 与 `trade_trigger` 域、`known_at=intraday`、`missing=exclude`，支持 `window` 预设 5/10/20/60/120/250；分钟级/逐分钟重放/实时扫描使用同一共享指标函数与动态触发价 `P` 逐分钟重算。
- 字段注册表（主应用执行层唯一维护，后端口径唯一来源）：
  - `id`（字段 ID）、`label`（中文名）、`value_type`（`number`/`bool`/`board`）；
  - `ops`（允许操作符：`eq/neq/gt/gte/lt/lte/in/between` 的子集）；
  - `domains`（`screening` / `trade_trigger`，可同时包含两者）；
  - `known_at`（`open` / `intraday` / `close`；`close` 才确定的字段仅允许用于清仓/减仓规则）；
  - `window` / `window2`（是否支持第一/第二周期窗口）、`windows`（可选周期候选，均线族为 `[5,10,20,60,120,250]`）、`offset_support`（窗口事件是否支持前/近偏移）、`missing`（缺失值语义）、`explain`（解释文案）；
  - 内部取值方式（选股快照 / 回测持仓与成交上下文 / 窗口聚合），只实现于主应用。
- 共享求值语义：操作符比较、类型校验、`between` 数值对、`board` 的 `in`/`eq`/`neq`、窗口与缺失值处理只实现一份；选股与回测交易触发规则均调用同一核心；回测执行循环、成交价求解、T+1/仓位/资金约束保留在回测域。
- 前端两个条件编辑器（选股策略 IR、回测交易规则）必须从 `GET /api/ir/schema` 渲染字段与操作符，禁止各自手写字段表/操作符表；parser 语法的字段 ID/操作符在发布时按同一契约校验。
- 职责与维护流程见 `docs/PARSER.md`；本契约的字段注册表实现与 API 见「API 契约」。

### 策略可执行参数（strategies.params）［旧版·仅兼容］
JSON 对象，字段既可为 `null`（表示该条件不启用/不限）。默认值映射自十项选股条件：
- amplitude_min / amplitude_max（number|null）：振幅区间（%）
- exclude_st（bool）：非 ST
- exclude_new（bool）：非次新
- main_board_only（bool）：仅主板
- high_over_preclose（number|null）：最高 > 昨收 × ratio（默认 1.05）
- open_not_limit（bool）：开盘 ≠ 涨停
- free_float_mktcap_min / free_float_mktcap_max（number|null）：自由流通市值区间（亿元）
- max_consecutive（number|null）：连板 < N（默认 3）
- min_pct（number|null）：当日涨幅 > %（默认 5）
- max_price（number|null）：股价上限（元）
- 默认：exclude_st/exclude_new/main_board_only/open_not_limit=true，high_over_preclose=1.05，max_consecutive=3，min_pct=5，其余 null
- 版本化：参数与 detail 一并写入 strategy_revisions 快照；任一项变化即生成新版本
- 兼容：读取旧行（params 为空/`{}`）时回落到上述默认值；更新时省略 params 沿用当前参数，创建时省略用默认值

### strategy_metrics（策略每日指标）［已确认］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- date TEXT NOT NULL（YYYY-MM-DD）
- strategy_id INTEGER NOT NULL（FK strategies.id ON DELETE CASCADE）
- total_picks INTEGER NOT NULL DEFAULT 0
- limit_up_count INTEGER NOT NULL DEFAULT 0
- failed_limit_count INTEGER NOT NULL DEFAULT 0
- source TEXT NOT NULL DEFAULT 'manual'　—— manual / auto，区分手动录入与自动计算
- provenance TEXT NOT NULL DEFAULT ''　—— auto 行的来源留痕（JSON：`{strategy_id, strategy_updated, datasets:[{name, schema_version, rows}]}`）；manual 行保留其被修正前的最后一版 auto provenance
- auto_total_picks / auto_limit_up_count / auto_failed_limit_count INTEGER　—— 自动计算留痕：最近一次自动计算（选股/补齐/重算）的三列自动值；自动计算遇到已有 manual 行时也会写入（不覆盖 manual 当前值），人工修正时保留并随后续自动计算更新；从未自动计算过为 NULL
- corrected_at TEXT NOT NULL DEFAULT ''　—— 人工修正时间（ISO8601）；未修正为空
- UNIQUE(date, strategy_id)
- 索引：idx_metrics_date_strategy (date, strategy_id)
- 规则：只存 strategy_id，展示时 JOIN strategies 取当前名称；策略改名后历史指标显示新名称（已确认接受）
- 规则：PUT 更新时若原 source 为 auto，更新后置为 manual，并把当前三列自动值保留在 auto_* 列、写入 corrected_at，同时保留 auto 行的 provenance；对已是 manual 的行再次修正，保留 auto_* 与 corrected_at（auto_* 随后续自动计算更新），只更新当前值
- 规则：自动写入（source=auto）按 (date, strategy_id) 幂等；已存在的 manual 行不被覆盖，保留原值（返回 kept_manual），同时把本次自动计算的三列写入 auto_* 留痕，供 `GET /api/metrics?source=auto` 读取（自动图表不会因补齐历史遇到 manual 行而缺天或与历史快照对不上）
- 规则：修正痕迹（原自动值 + 修正时间）通过 GET /api/metrics 返回并在图表 tooltip 展示，可追溯

### selection_picks（策略命中票快照）［已实现·T-80］
- date TEXT NOT NULL（YYYY-MM-DD）
- strategy_id INTEGER NOT NULL（FK strategies.id ON DELETE CASCADE）
- code TEXT NOT NULL
- name / board TEXT NOT NULL DEFAULT ''
- close / pct_chg / amplitude / free_float_mktcap DOUBLE PRECISION NOT NULL DEFAULT 0
- consecutive_count INTEGER NOT NULL DEFAULT 0
- is_limit_up / is_failed_limit BOOLEAN NOT NULL DEFAULT FALSE
- strategy_revision_id INTEGER NOT NULL DEFAULT 0　—— 生成该快照时的最新策略修订 id（0 表示从未修订）
- ir TEXT NOT NULL DEFAULT '{}'　—— 该次筛选使用的条件树快照（T-82）
- ir_version INTEGER NOT NULL DEFAULT 0
- ir_hash TEXT NOT NULL DEFAULT ''　—— 该次筛选 IR 的规范化 SHA-256 指纹（规范化 version/logic 后计算），与 `strategy_revision_id` 一起识别新旧版本快照
- evidence TEXT NOT NULL DEFAULT '[]'　—— 该票每个条件的判定明细（字段/操作符/阈值/实际值/是否通过/是否缺数据），T-84 起随快照保存（当前用于诊断，页面默认展示条件漏斗而不是逐票明细）
- params TEXT NOT NULL DEFAULT '{}'　—— 旧版参数快照（仅兼容）
- created_at TEXT NOT NULL（ISO8601）
- PRIMARY KEY (date, strategy_id, code)；索引：idx_selection_picks_strategy_date (strategy_id, date DESC)
- 规则：选股成功（`RunAutoMetrics`）后按策略+日期整体替换该日快照（先删后插），同日重跑幂等，其它日期不受影响；即使同日指标被手动覆盖（kept_manual），快照仍按引擎计算落库
- 规则：无选股数据（`no_data`）时不写空快照；历史读取只读快照，不用当前数据重算
- 规则：`total_picks` 由快照行数派生；与同日 `strategy_metrics` 的手动值可能不同，读取接口同时返回 `metric_total` / `metric_source` 供前端提示
- 规则（T-84）：`evidence` 在选股时由 IR 求值产生并随快照冻结；历史读取不重算，策略修改不影响历史依据；缺少输入（如无自由流通市值）标记为缺数据且判定不通过
- 条件漏斗（T-84）：每次选股另存 `selection_funnels(date, strategy_id, strategy_revision_id, ir_hash, funnel, ir_version, created_at)`，`funnel` 为按 IR 顺序的累计计数 `[{field, op, window?, window2?, value, explain, count}]`（`explain` 为服务端生成的中文条件说明，供前端直接展示）——每一项表示「通过该条件及之前所有条件」的票数，最后一项等于 `total_picks`；页面在筛选依据区展示为「非ST 5386 只」形式
- 版本化快照规则：每个策略/交易日快照携带 `strategy_revision_id` + `ir_hash`；0 命中日也通过 `selection_funnels` 行保留版本元数据并视为有效快照。读取 `picks` / `pick-days` 时与策略最新修订及当前 IR 指纹比对，返回 `strategy_revision_id / ir_hash / snapshot_at / has_snapshot / latest_revision_id / stale`（未知或版本不一致即 `stale=true`）。启动迁移 `MigrateSelectionSnapshots` 为旧行回填可从 picks/修订确认的元数据，无法确认的旧 0 命中行保持空版本并视为过期；追踪页展示当前版本/旧版本状态，历史弹窗汇总当前/旧版本/未计算天数并允许补齐历史（只重算缺失或旧版本日期）。

### backtest_runs / backtest_orders / backtest_daily（策略回测）［已实现·T-88］
- 回测是可选功能，只由用户显式创建；**不写 strategy_metrics / selection_picks**，不参与定时调度、自动选股和导出指标聚合。回测表与执行结果位于当前用户 schema，后台执行使用任务上下文显式绑定创建者 `user_id`，不依赖 HTTP 请求上下文；不同用户互不可见。
- `backtest_runs`：id、strategy_id、strategy_name（快照）、revision_id、from_date / to_date、status（pending/running/success/failed/cancelled）、config（交易剧本 JSON）、ir（策略条件树快照）、summary（汇总 JSON）、data_versions（数据完整性快照）、progress_done / progress_total / current_step、error、starred（收藏星标，默认 false）、parent_run_id（子运行来源基准运行 id：压力变体/滚动验证均记录，0=普通运行）、variant_kind（子运行类型：压力变体 `fees_x2`/`slippage_x2`/`delay_1d`/`probability_discount`、滚动验证 `walk_forward`；内部临时运行 `walk_forward_internal` 不在运行列表返回）、created_at / started_at / finished_at。
- `backtest_orders`：run_id、date、code、name、side（buy/add/reduce/clear）、tranche、price、shares、amount、fee、pnl、minute（分钟撮合成交分钟，日线路径为空）、free_float_turnover（成交时点累计实际换手率%，旧记录/无自由流通股本为空）、planned_shares（计划股数，部分成交审计）、unfilled_shares（未成交股数）、unfilled_reason（未成交原因：liquidity_cap/max_order_amount/max_order_shares/no_cash 等）、slippage_cost（本笔滑点成本=成交价与未滑点基准价偏差×股数）、reason、created_at；只记录实际成交，跳过原因按日汇总在 daily.skips 与 summary.skipped。每笔部分成交独立一笔订单与费用。
- `backtest_daily`：run_id + date 主键，equity / cash / market_value / positions / signals / buys / adds / sells / drawdown / skips（JSON）、benchmark_equity / benchmark_return / excess_return（T-148 基准曲线与超额，归一化到初始资金；旧记录为 0）。
- 规则：run 创建后异步执行，逐日更新进度；取消后保留已完成的 orders/daily，并写取消说明；同一用户同时只允许一个 pending/running run。执行超时（30 分钟）或其他失败时保留失败前最后一次 `progress_done / progress_total / current_step`，不重置为 `0/0`；超时错误文本明确标注执行超时。

### schedule_runs（定时调度执行记录）［已实现］
平台采集记录，锚定默认用户 schema（见「多用户架构」）。
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- date TEXT NOT NULL（YYYY-MM-DD，本次执行针对的交易日）
- trigger TEXT NOT NULL DEFAULT 'auto'　—— auto / manual / retry
- status TEXT NOT NULL　—— running / success / failed / skipped
- started_at TEXT NOT NULL（ISO8601）
- finished_at TEXT NOT NULL DEFAULT ''（ISO8601，运行中为空）
- steps TEXT NOT NULL DEFAULT '[]'　—— 步骤结果 JSON 数组，元素 `{name,status,detail?,rows?,run_id?,error?}`
- error TEXT NOT NULL DEFAULT ''　—— 整体失败原因
- retry_of INTEGER　—— 重试来源 run id（可空）
- round INTEGER NOT NULL DEFAULT 0　—— 该次执行属于当日会话的第几轮（T-59 起）
- 索引：idx_schedule_runs_date (date, started_at)
- 规则：每次执行先插入 running 记录，结束后回写 status/steps/finished_at；失败与跳过均留痕
- 变更（T-59）：移除 `idx_schedule_runs_auto_once` 部分唯一索引（原「每个交易日最多一次自动执行」模型），改由 `schedule_sessions` 承载「一次当日采集会话 + 多轮尝试」的可持久化状态

### schedule_sessions（当日采集会话状态）［已实现］
平台采集会话，锚定默认用户 schema（见「多用户架构」）。
- date TEXT PRIMARY KEY（YYYY-MM-DD，交易日）
- status TEXT NOT NULL DEFAULT 'pending'　—— pending / running / success / needs_attention
- round INTEGER NOT NULL DEFAULT 0　—— 已执行轮次
- complete_datasets TEXT NOT NULL DEFAULT '[]'　—— 当日已齐全的数据集 JSON 数组
- incomplete_datasets TEXT NOT NULL DEFAULT '[]'　—— 当日仍未齐的数据集 JSON 数组
- datasets TEXT NOT NULL DEFAULT '[]'　—— 本会话负责采集的数据集快照（配置变更不影响进行中的会话）
- selection_done BOOLEAN NOT NULL DEFAULT FALSE　—— 选股是否已成功写入
- next_retry_at TEXT NOT NULL DEFAULT ''（ISO8601，下次重试时间；会话结束为空）
- started_at TEXT NOT NULL（ISO8601，首轮开始）
- updated_at TEXT NOT NULL（ISO8601）
- finished_at TEXT NOT NULL DEFAULT ''（ISO8601，结束为空）
- 规则：每个交易日一行；重启后按 date 读回，不重复全量重跑；`success`/`needs_attention` 为终态，当晚不再自动重试
- 状态映射：会话 `success` ↔ 各轮 run 多为 success；会话 `needs_attention` 表示截止仍不齐或选股失败，需人工关注（不阻塞其它流程）

### review_notes（复盘记录）［已确认］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- date TEXT NOT NULL UNIQUE（YYYY-MM-DD）
- content TEXT NOT NULL DEFAULT ''
- updated_at TEXT NOT NULL（ISO8601）

### backfill_jobs（后台回填作业）［已实现］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- dataset TEXT NOT NULL　—— 规范数据集名
- status TEXT NOT NULL DEFAULT 'pending'　—— pending / running / success / partial / failed / cancelled
- from_date TEXT NOT NULL（YYYY-MM-DD，区间起始日）
- to_date TEXT NOT NULL（YYYY-MM-DD，区间结束日）
- params TEXT NOT NULL DEFAULT '{}'　—— 数据集附加参数 JSON。日单元作业不含 `date`（每单元自动补 `date`）；`daily_bars` 区间作业存 `{start,end,_codes,_batch_size}`，`_` 前缀键为内部规划元数据（不下发、不返回前端）
- total_units INTEGER NOT NULL DEFAULT 0　—— 单元总数：`daily_bars` 为代码批数（ceil(代码数/批大小)），`free_float` 为 1（整段变更点区间），`limit_pool` / `suspension` 为区间内交易日数，其余数据集为自然日展开天数
- done_units INTEGER NOT NULL DEFAULT 0　—— 已尝试单元数
- failed_units INTEGER NOT NULL DEFAULT 0　—— 失败单元数（= failed_unit_keys 长度）
- rows_written BIGINT NOT NULL DEFAULT 0　—— 累计写入行数
- current_unit TEXT NOT NULL DEFAULT ''　—— 当前处理单元（日=日期，日线=批次 N/M · 首码~尾码；结束为空）
- failed_unit_keys TEXT NOT NULL DEFAULT '[]'　—— 失败单元键 JSON 数组（日为日期，日线为批次序号字符串），用于失败批次单独重试
- error TEXT NOT NULL DEFAULT ''　—— 最近一次失败摘要（截断）
- created_at / started_at / finished_at / updated_at TEXT（ISO8601）
- 索引：idx_backfill_jobs_status (status, id DESC)
- 规则：作业表放默认用户 schema（平台公共数据回填锚点，所有管理员共享同一队列），不写 `datasource` schema；同一时刻只允许一个 pending/running 作业；每完成一个单元持久化进度；单 worker 串行执行，与自动采集共享进程内互斥，绝不并发压上游；取消在单元边界生效，已写数据保留；重启时把遗留 running 作业复位为 pending 并续跑（按主键幂等，不产生重复行）；数据源不可达时作业置 failed，不卡 running
- 单元：`daily_bars` 以「区间 + 代码批」为单元（默认每批 60 只，可经 `params.batch_size` 限定在 10–100），其余数据集以自然日为单元
- 变更（T-70）：替代原同步阻塞的 `POST /api/datasource/backfill` 逐日回填
- 变更（T-71）：新增 `failed_unit_keys`，失败批次可单独重试；`daily_bars` 改为区间代码批单元

### review_notes（复盘记录）［已确认］

### execution_intents（执行队列，用户 schema）［已实现］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- code TEXT NOT NULL　—— 6 位股票代码
- name TEXT NOT NULL DEFAULT ''　—— 股票名称（可空，Agent 仅展示）
- side TEXT NOT NULL　—— `buy` / `sell`
- action TEXT NOT NULL DEFAULT 'manual'　—— 动作：`manual` / `open` / `add` / `reduce` / `clear`
- source TEXT NOT NULL DEFAULT 'manual'　—— 来源：`manual`（手动/Web/AI 外部创建）/ `live`（服务端盘中策略信号）
- shares BIGINT NOT NULL　—— 计划股数（正整数）
- price_mode TEXT NOT NULL DEFAULT 'limit'　—— `limit`（限价）/ `manual`（Agent 留空手填）
- limit_price DOUBLE PRECISION　—— 限价（元，可空；`limit` 模式必填）
- strategy_id INTEGER NOT NULL DEFAULT 0 / strategy_name TEXT NOT NULL DEFAULT ''　—— 来源策略（可空）
- reason TEXT NOT NULL DEFAULT '' / note TEXT NOT NULL DEFAULT ''　—— 触发原因与队列备注
- config_id INTEGER NOT NULL DEFAULT 0　—— 盘中策略配置 id（`live` 信号使用，决定记账费率与配置来源）
- signal_key TEXT NOT NULL DEFAULT ''　—— 盘中信号幂等键（`live:<config_id>:<date>:<code>:<action>:<rule_id>`，重发/重新报价追加 `:r<attempt>`）；唯一索引仅约束非空值，避免同一信号重复派发
- status TEXT NOT NULL DEFAULT 'pending'　—— `pending` / `received` / `filling` / `filled` / `skipped` / `failed` / `cancelled`；`filled_shares` 累计成交达到计划股数时才进入终态 `filled`，部分成交保持 `filling`
- message TEXT NOT NULL DEFAULT ''　—— Agent/系统回执消息（TTL 过期取消记 `expired`）
- filled_price DOUBLE PRECISION　—— 人工确认成交时的累计加权平均实际成交价（可空；未传入时用限价兜底，手填价格模式必须传实际价）
- filled_shares BIGINT NOT NULL DEFAULT 0　—— 累计实际成交数量（分笔回执为累计口径，支持部分成交；0 表示未记录）
- filled_fee DOUBLE PRECISION NOT NULL DEFAULT 0　—— 累计实际费用（分笔回执累加；未传入按账户/策略费率计算）
- expires_at TEXT NOT NULL DEFAULT ''　—— 限价单有效期（RFC3339；非空且到期的未完成单由盘中循环/手动扫描置 `cancelled` + `expired`）
- created_by TEXT NOT NULL DEFAULT 'manual'　—— 创建人用户名 / `manual` / `live`
- created_at / acked_at / completed_at / updated_at TEXT　—— RFC3339 时间；未发生为空字符串
- 规则：单用户队列按 id 倒序展示；终态不可再变更；创建不自动提交任何券商委托，只用于本地 Agent 半自动填单

### execution_configs（盘中策略配置，用户 schema）［已实现］
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- strategy_id INTEGER NOT NULL UNIQUE　—— 对应 `strategies.id`
- strategy_name TEXT NOT NULL DEFAULT ''
- enabled BOOLEAN NOT NULL DEFAULT FALSE　—— 是否参与盘中信号扫描
- price_mode TEXT NOT NULL DEFAULT 'limit'　—— 信号执行单价格方式：`limit`（用交易引擎计算价）/ `manual`
- config TEXT NOT NULL DEFAULT '{}'　—— 与回测同形的 `BacktestConfig`（规则/仓位/费用/风控/撮合级别）
- live_params TEXT NOT NULL DEFAULT '{}'　—— 盘中参数 JSON（`LiveParams`）：`eval_mode`（`snapshot`/`bar`/`minute`，缺省 `snapshot`）、`no_open_before`（默认 09:30）、`no_open_after`（默认 14:57）、`open_eval_until`（默认 09:35）、`close_eval_from`（默认 14:57）、`confirm_seconds`（信号持续确认秒数）、`max_signals_per_round`（默认 20）、`max_signals_per_day`（默认 50）、`max_triggers_per_code_per_day`（默认 1）、`cooldown_seconds`、`retrigger_cancelled`、`order_ttl_seconds`、`requote_enabled`、`max_chase_slippage_pct`（默认 1）、`daily_max_opens`、`add_min_interval_minutes`、`capital_weight`（默认 1，策略资金权重 (0,1]）、`priority`（大者先扫描）、`boards`（空=全部）、`exclude_st`、`min_list_days`、`max_price`、`min_price`
- backtest_run_id INTEGER NOT NULL DEFAULT 0　—— 配置复制来源的回测运行 id（0=默认模板）
- created_at / updated_at TEXT
- 规则：保存时校验并规范化回测配置与 `live_params`（非法 400）；不传 config/backtest_run_id/live_params 时保留已有值；只修改 enabled/price_mode 不覆盖已保存规则与参数

### live_account / live_positions（实时持仓账本，用户 schema）［已实现］
- `live_account`：单行 `id=1`，含 `initial_capital`（初始资金，默认 100000）、`cash`（可用现金）、`risk_config`（账户级硬约束 JSON，默认 `{}`）、`fee_config`（账户级费率 JSON，空表示沿用策略/默认费率）、`updated_at`；首次访问自动创建
- `risk_config`（`LiveRiskConfig`，0/空=不额外限制）：`max_total_pct`、`max_position_pct`、`max_positions`、`min_cash_reserve_pct`、`daily_max_buy_amount`、`daily_max_buy_count`、`daily_max_loss`、`max_consecutive_losses`、`max_order_amount`、`max_order_shares`、`price_deviation_pct`、`no_open_before`、`no_open_after`
- `fee_config`（`BacktestFees`）：`commission_rate`、`min_commission`、`stamp_rate`、`transfer_rate`、`slippage`；设置后覆盖策略/默认费率用于实际成交费用计算
- `live_positions`：`code` 主键，含 `name, board, shares, cost, tranches, entry_date, entry_index, last_add_index, last_price, prev_sealed, lots`（JSON 批次数组 `{Date, Shares, Cost}`）、`entry_cost, realized, config_id, peak_price`（建仓后最高价，移动止损用）、`entry_atr`（建仓时 ATR，ATR 止损用）、`updated_at`；`config_id` 记录建仓策略配置用于策略资金权重/敞口统计
- `live_trades`：实时成交流水（每笔实际成交一口，含 `intent_id, code, name, board, side, action, shares, price, amount, fee, realized_pnl, trade_date, config_id, source, reversed, corrected, note, created_at, updated_at`）
- `live_cash_flows`：手工出入金流水（`id, amount` 正入负出, `note, created_at`）；入账/更正重放时与 `live_trades` 按时间交错应用，出金导致现金为负则拒绝并回滚
- `live_trade_corrections`：更正审计（`trade_id, old_shares, old_price, old_fee, new_shares, new_price, new_fee, reason, created_at`）
- `live_scan_logs`：盘中扫描日志（`scan_at, trading_date, config_id, strategy_id, code, action, outcome`=`created`/`skipped`/`error`、`reason` 如 `stale`/`low_coverage`/`active_intent`/`no_cash`/`max_positions`/`t1_locked`/`pending_confirmation`/`cooldown` 等、`detail`、`created_at`）；相同跳过原因按配置+股票+原因 60 秒内去重
- `live_pending_signals`：`confirm_seconds` 信号的待确认记录（主键 `config_id, trading_date, signal_key`，`first_seen_at/last_seen_at/price`）；本轮未再出现即清理
- `live_guard_state`：跨扫描保留的当日炸板风控状态（主键 `config_id, trading_date`，`day_board_fills, day_board_broken`），根据当日实际买入成交与当前行情重建/落库
- 记账规则：实际成交回执/更正在同一事务内写入或更新 `live_trades`（手工出入金写入 `live_cash_flows`），随后按时间顺序用共享 `trade.Engine.ApplyExecutionChecked` 重放全账本（含出入金）：买入校验现金充足（金额+费用不得使现金为负），卖出校验持仓与 T+1（批次成交日早于卖出日才可卖）；按 FIFO 成本、佣金/最低佣金/过户费/印花税计算并物化现金与持仓；重复累计数量不重复记账；更正支持改价/改数量/改费用，数量 0 为冲正作废；重放失败（如改后现金不足或 T+1 超卖）整笔回滚 409 `fill_rejected`；重置账本清空持仓/流水/更正/出入金/风控状态并把现金恢复为初始资金（保留 `risk_config`/`fee_config`）
- 盘中持仓 `entry_index` 使用自 2020-01-01 起的交易日序号，持有天数 = 当日交易日序号 − entry_index，与回测 `holding_days` 同口径；每次扫描更新持仓 `last_price`，并在交易日开始时按上一交易日收盘封板状态刷新 `prev_sealed`（当日新开仓保持 false，下一交易日起取前一交易日收盘封板）

### 派生指标（不存库，后端实时计算）
- 摸板总数 touch_count = limit_up_count + failed_limit_count（不存库）
- seal_rate = touch_count > 0 ? limit_up_count / touch_count : 0
- break_rate = touch_count > 0 ? failed_limit_count / touch_count : 0
- total_picks 只表示筛出数，不作封板率/炸板率分母

### 交易日历（内置，非用户 schema）［已确认］
- 覆盖 2020-01-01～2028-12-31 上交所/深交所交易日
- 周末休市；国务院放假安排对应的 A 股休市日休市；调休后的工作日为交易日（周末补班仍休市）
- 数据随仓库发布，只读内置表，启动不依赖外网
- 规则：录入默认日期 = 打开时的当天（自然日），不改为上一交易日
- 规则：上一交易日 / 本月 / 近两月区间均按本日历计算
- 规则：近两月 from = 今天减 2 个自然月后的日历日，再取不早于该日的最近交易日；to = 今天或之前最近交易日。例：2026-12-02 → 约 2026-10-02～2026-12-02
- 规则：本月 / 近两月快捷项在已有指标日期加载后，将区间收束到该窗口内有记录的首尾日期；窗口内无记录则仍用日历区间。全部有记录时为首尾记录日，无记录时为日历覆盖起点至今天（或之前最近交易日）

### 未来可能新增（当前不建表，仅记录方向）
- 通知事件与通知规则
- 自动化任务执行记录
详见 QUEUE.md 想法池。

### parser schema（解析服务，全局共享，非用户 schema）［已实现·T-115］
独立于 `user_<id>`，由解析服务独占写入，主应用通过 parser API / 管理代理访问（不直接写该 schema）。建表 SQL 位于 `services/parser`，随服务启动幂等执行。此 schema 存放平台级语法版本与未识别统计，不做用户级词条表；多用户服务后续可增加用户引用维度，不改变职责。

#### grammar_versions（语法/词条版本）
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- version INTEGER NOT NULL UNIQUE　—— 单调递增的语法版本号（1,2,…）
- status TEXT NOT NULL CHECK (status IN ('draft','active','archived'))　—— 同一时刻仅允许一个 active（部分唯一索引）
- definition TEXT NOT NULL　—— JSON：语法定义 v1（见下）
- note TEXT NOT NULL DEFAULT ''
- created_at TEXT NOT NULL（ISO8601）
- published_at TEXT NOT NULL DEFAULT ''　—— 首次发布/激活时间
- 规则：草稿可修改、可删除（仅 draft 可 DELETE，active/archived 不可删除，保留为不可变快照用于回滚）；发布后内容不可变；发布 draft → active 时把原 active 置为 archived；回滚/激活 archived 版本时当前 active 置 archived；每次发布/激活后解析服务热加载，无需重启。
- 规则：`definition` 只允许声明式数据（字段别名、同义词、操作符词/单位、句式模板、示例、优先级），禁止可执行代码；发布前必须通过 schema 与字段/操作符契约校验。

#### 语法定义 v1（grammar definition JSON）
- 顶层：`schema_version`（当前 1）、`operator_words`（操作符码 → 中文说法数组）、`units`（单位类别 → 写法数组）、`aliases`（`[{phrase,target}]`：自然语言别名 → 规范字段 ID/规范词）、`synonyms`（`[{from,to}]`：同义词归一化替换）、`exclude_words`（否定/排除词数组）、`templates`（有序模板数组，`id/category/priority/enabled/pattern/emit/examples`）、`examples`（可选总览/分类说明）。
- `pattern` 为声明式槽位序列：`literal`（固定文本/词集合）、`field`（引用字段别名）、`gap`（可选字符间隔，支持 min/max/non_digits）、`capture`（int/number/text/period 捕获，支持中文数字/小数/范围；`period` 匹配均线周期写法并归一为 5/10/20/60/120/250，支持 `MA5`、`5日线`、`月线`/`季线`/`半年线`/`年线` 等）、`op`（操作符词捕获）与 `exclude`（排除词）；模板可选 `same_period`（两个 `period` 捕获名数组，要求两侧均线周期一致，如 `N日均线低于昨日N日均线`）；不使用裸正则作为唯一维护方式。
- `emit` 声明该模板捕获值到统一条件节点列表的映射（字段 ID、操作符码或 op 规则、值/窗口/第二窗口/偏移捕获或固定值、`value_transform`（如 `bool_absent`）/`sort`/`value_map`；`window`/`window2` 可引用 `period` 捕获自动换算为天数，`offset` 可为 0/1 或按匹配文本词规则给出，如前缀「前」→1、「近/最近」→0），字段 ID 必须来自主应用字段注册表；模板可产出多个节点；单句多条件按条件组 `and` 合并，句级 `且/或` 连接词在整句为单一组时构造 `logic=or`，与标点分组混用时按 `and` 处理。
- 解析优先级固定为：同义词/别名归一化 → 模板按 `priority` 降序、同优先级按定义顺序匹配 → 未识别记录；同优先级冲突在发布校验时报错。
- 字段 ID/操作符引用的最终校验由主应用管理代理完成：代理把 `GET /api/ir/schema` 的当前契约作为 `field_contract` 随 validate/publish 请求传给 parser；parser 按该契约校验引用（未提供 `field_contract` 时只做结构校验并返回 warning，管理界面始终经主应用代理）。

#### parse_unknowns（未识别片段统计）
- normalized TEXT PRIMARY KEY　—— 归一化后的未识别片段
- fragment TEXT NOT NULL　—— 原始片段
- count INTEGER NOT NULL DEFAULT 0
- first_seen TEXT NOT NULL（ISO8601）
- last_seen TEXT NOT NULL（ISO8601）
- first_grammar_version INTEGER NOT NULL DEFAULT 0
- last_grammar_version INTEGER NOT NULL DEFAULT 0
- status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved','ignored'))
- resolved_version INTEGER　—— 被哪个语法版本解决（可空）
- 索引：idx_parse_unknowns_status_count (status, count DESC)、idx_parse_unknowns_last_seen (last_seen DESC)

#### parse_unknown_samples（未识别样本，保留截断样本）
- id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- normalized TEXT NOT NULL（REFERENCES parse_unknowns(normalized) ON DELETE CASCADE）
- sample_text TEXT NOT NULL　—— 截断后的原句/策略内容（默认上限 500 字符）
- grammar_version INTEGER NOT NULL DEFAULT 0
- seen_at TEXT NOT NULL（ISO8601）
- 索引：idx_parse_unknown_samples_normalized (normalized, seen_at DESC)
- 保留规则：每个 `normalized` 仅保留最近 N 条样本（默认 20，可由 `PARSER_UNKNOWN_SAMPLE_LIMIT` 调整）、样本截断上限默认 500 字符（`PARSER_UNKNOWN_SAMPLE_MAX_CHARS`）；超出删除最旧；只在策略保存/更新触发解析且 `record=true` 时写入，解析预览/回放/管理测试 `record=false` 不写。

#### 历史数据迁移（T-118）［已实现］
- 一次性迁移脚本 `python migrate_legacy.py`（位于 `services/parser/`，独立于运行时 `app`，可重复执行）：扫描 `user_<id>` schema 的旧 `strategy_parse_unknowns`，将记录迁入 `parser.parse_unknowns`（状态 `new→open`、`mapped→resolved`、`ignored→ignored`，保留 `count`、`first_seen`、`last_seen`），把 `sample_detail` 按 `PARSER_UNKNOWN_SAMPLE_MAX_CHARS` 截断写入 `parser.parse_unknown_samples`（`grammar_version=0` 表示旧解析器历史样本），成功后删除旧用户表。
- 旧 `strategy_parse_lexicon` 自定义词条不自动迁入语法版本；脚本把词条输出到迁移报告（`action=reported_only`，并标注当前 active 语法是否已能识别），由维护者在 `/parse-admin` 重建或确认已被现有语法覆盖，随后删除旧表。
- 旧表不存在时脚本无操作；迁移不修改历史策略 IR 与回测结果。

### datasource schema（数据源服务，全局共享，非用户 schema）［已实现］
独立于 `user_<id>`，由数据源服务独占写入，主应用只读。规范数据集按「数据集」命名，上游源差异不下沉到表结构。建表 SQL 在 `services/datasource/app/schema.sql`，幂等执行；字段语义与上游映射见 `docs/DATASETS.md`。规范数据集表带 `schema_version`（INTEGER）与 `fetched_at`（ISO8601 TEXT）；唯一例外是 `minute_bars`：高基数分钟行不存逐行 `fetched_at`（采集时间记在 `fetch_runs` 与原始快照 spool），避免每年数亿行重复元数据。`fetch_runs` 与 `dataset_days` 是服务内部运行/覆盖台账，不参与数据集契约。

数据库使用 TimescaleDB（`timescale/timescaledb-ha:pg16`，glibc 构建，集群排序规则 `C.UTF-8`）；`minute_bars` 是 hypertable。扩展由服务启动时 `CREATE EXTENSION IF NOT EXISTS timescaledb` 安装；服务器须以 `shared_preload_libraries=timescaledb` 启动（见 `docker-compose.yml`）。备份/恢复（`pg_dump`/`pg_restore`）到新库时须先创建扩展。镜像与排序规则理由见「技术栈登记」。

#### securities（证券基础）
> 历史股票池与区间属性见 `securities_memberships`（T-93）；本表只保留当前维度。
- code TEXT PRIMARY KEY　—— 证券代码（6 位）
- name TEXT NOT NULL
- board TEXT NOT NULL　—— `main` / `gem` / `star` / `bse`，CHECK 约束
- list_date TEXT　—— 上市日期（YYYY-MM-DD），可空
- is_st BOOLEAN NOT NULL DEFAULT FALSE
- first_seen_date TEXT　—— 首次进入股票池的快照日期（YYYY-MM-DD），不再变（T-77）
- last_seen_date TEXT　—— 最近一次出现在快照中的日期（T-77）
- retired_date TEXT　—— 退市/移出股票池的日期；通过校验的快照中未出现且此前活跃时写入，再次出现时清空（T-77）
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- 索引：idx_securities_board (board)
- 活跃口径：`retired_date IS NULL`。搜索、选股、回填规划与覆盖率分母只用活跃票；退市票保留在表中供历史查询。
- 快照语义：每次采集是全量快照，不做逐票删除；新增/退市通过快照差集识别，且只在快照通过校验后执行，避免上游异常导致误退市。

#### 日线分区与冷归档（T-94）
- `daily_bars` 为 `PARTITION BY RANGE (date)` 的按年分区表，主键 `(date, code)` 含分区键；分区名 `daily_bars_yYYYY`，边界 `['YYYY-01-01','YYYY+1-01-01')`。服务启动时幂等迁移（旧表改名 → 建分区表 → 建各年份分区 → 拷贝 → 校验行数 → 删旧表，单事务，失败回滚）；新年份按需建分区（进程内缓存），跨年第一天写入不会失败。
- 热存窗口：当前年 + 前 2 个自然年（`HOT_YEARS=2`）。更早年份由 `python -m app.archive_daily` 归档：导出 `archive/daily_bars/year=YYYY.parquet`（zstd）→ 回读校验（行数、日期范围、内容校验和）→ 写 `archive_manifest` → `DETACH PARTITION` 并删除分区。任一步失败都不 detach。
- 校验和：对按 `(date, code)` 排序的行做规范化哈希（浮点用 `repr`，NULL 用固定标记），PostgreSQL 侧与 Parquet 侧必须一致才允许删除分区。
- `archive_manifest(dataset, period, path, rows, min_date, max_date, checksum, size_bytes, created_at)` 是归档清单；`period` 为 `YYYY`。
- 取回：`python -m app.archive_daily --restore-year YYYY` 按清单校验校验和后重建分区并导入，`ON CONFLICT (date, code) DO NOTHING`——**不覆盖**已存在的热数据，重复执行只会计为 skipped。归档文件永不自动删除。
- 备份：`./archive` 纳入备份集；主应用备份任务在 `pg_dump` 之后把归档目录打成 `backups/archive-YYYY-MM-DD.tar.gz`（保留份数与 dump 相同）。容器内 `DATASOURCE_ARCHIVE_DIR`（数据源，缺省 `/app/archive`）与 `ARCHIVE_DIR`（主应用，缺省 `/archive`）指向同一 bind mount。
- 查询路径不变：按 `date`/`code` 的查询经分区裁剪，`GET /api/stocks/{code}/bars`、选股与回测无需改动。
- 技术栈：`pyarrow`（Parquet 读写）。

#### securities_memberships（股票池区间，T-93）
- code TEXT NOT NULL
- valid_from TEXT NOT NULL　—— 区间起始日（含）
- valid_to TEXT　—— 区间结束日（不含）；NULL 表示当前仍在池内
- name / board / list_date / is_st　—— 该区间内的属性快照（属性变化即开新区间）
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- PRIMARY KEY (code, valid_from)；CHECK `valid_to IS NULL OR valid_to > valid_from`
- 索引：idx_securities_memberships_asof (valid_from, valid_to)、idx_securities_memberships_code (code, valid_from)
- 查询口径（as-of）：`valid_from <= d AND (valid_to IS NULL OR valid_to > d)`
- 写入规则：每日校验通过的快照与「当前开区间」做 diff——新代码开区间；属性（name/board/list_date/is_st）变化时关闭旧区间并在当日开新区间；消失的代码关闭区间；无变化不写。同一代码多次进出会产生多个区间。只在校验通过的完整快照后执行，截断/失败的响应不会批量关闭区间。
- 初始化（一次性迁移 `python -m app.migrate_memberships`）：按 `valid_from = max(first_seen_date, list_date)`、`valid_to = retired_date` 生成初始区间；迁移前写 `memberships-backup-<时间>.json.gz`（securities + memberships 两份表），幂等（`ON CONFLICT (code, valid_from) DO NOTHING`）。T-77 之前的代码只有 1970 基线，因此用上市日作为下界，避免「任意历史日期都在池内」。
- `securities` 仍是当前维度：搜索、回填规划、覆盖率分母用活跃票；**选股与回测的逐日输入**用本表 as-of（当日 as-of 等于活跃票，历史日按区间还原名称/板块/ST，已退市代码保留当时属性，避免幸存者偏差）；区间表为空时回退到活跃票。

#### daily_bars（全市场日线）
- date TEXT NOT NULL　—— 交易日（YYYY-MM-DD）
- code TEXT NOT NULL
- open / high / low / close / pre_close DOUBLE PRECISION NOT NULL
- pct_chg DOUBLE PRECISION NOT NULL　—— 涨跌幅（%）
- volume DOUBLE PRECISION NOT NULL
- amount DOUBLE PRECISION NOT NULL
- turnover DOUBLE PRECISION　—— 换手率（%），可空
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- PRIMARY KEY (date, code)；索引：idx_daily_bars_code_date (code, date)

#### corporate_actions（分红送转/除权除息事件，T-151）
- date TEXT NOT NULL　—— 除权除息日（YYYY-MM-DD）
- code TEXT NOT NULL
- report_period TEXT NOT NULL DEFAULT ''　—— 报告期（YYYY-MM-DD，可空）
- cash_dividend DOUBLE PRECISION NOT NULL DEFAULT 0　—— 每股现金分红（税前，元/股）
- bonus_shares DOUBLE PRECISION NOT NULL DEFAULT 0　—— 每股送股（股/股）
- transfer_shares DOUBLE PRECISION NOT NULL DEFAULT 0　—— 每股转增（股/股）
- schema_version INTEGER NOT NULL　—— 当前 1
- fetched_at TEXT NOT NULL
- PRIMARY KEY (date, code)；索引：idx_corporate_actions_code_date (code, date)
- 数据来源、单位换算与范围限制见 `docs/DATASETS.md`；仅存实施分红送转事件，缺失事件不伪造。回测/选股按需据此计算前复权/后复权，不写回 `daily_bars`。

#### minute_bars（全市场 1 分钟 K 线，T-90）
- date TEXT NOT NULL　—— 交易日（YYYY-MM-DD，台账键；与 `ts` 的 `Asia/Shanghai` 日期一致）
- ts TIMESTAMPTZ NOT NULL　—— 分钟开始时间（`Asia/Shanghai`）；SPEC 时间字段 TEXT 的显式例外
- code TEXT NOT NULL
- open / high / low / close DOUBLE PRECISION NOT NULL　—— 不复权原始价
- volume DOUBLE PRECISION NOT NULL　—— 成交量（股）
- amount DOUBLE PRECISION　—— 成交额（元），可空：腾讯分钟 K 线无逐分钟成交额；东财源有值。缺失不估算、不插值
- schema_version INTEGER NOT NULL
- PRIMARY KEY (code, ts)；索引：idx_minute_bars_date (date)、idx_minute_bars_code_date (code, date)
- TimescaleDB hypertable：按 `ts` 分块，chunk 1 天；按 `code` 分段、`ts DESC` 排序开启压缩，压缩策略为 7 天前的块
- 不存复权价：分钟线只保留上游原始价；分红送转/除权除息事件独立存于 `corporate_actions`，回测时按需复权
- 采集形态：盘中由数据源服务后台循环拉全市场快照聚合成 1 分钟 bar（T-91）；上游分钟 K 线只用于抢救其保留窗口内的历史（T-90）与盘后对账。缺失分钟如实留空，不插值、不伪造
- 幂等：按 `(code, ts)` upsert；重复采集/聚合不产生重复行
- 抢救入口：`python -m app.rescue_minute --days 3 --batch-size 30 --interval 0.2 [--bse]`（容器内运行；按 `daily_bars` 当日实际交易代码找缺口，可重跑，已齐代码自动跳过；北交所默认跳过，`--bse` 时与新三板一起走正常选源链——新浪覆盖 `bj`，不再依赖东财）
- 读取：`GET /datasets/minute_bars` 固定排序 `date, code, ts`；`date` / `start` / `end` / `code` / `codes` 过滤；`limit` 上限沿用 5000
- 回测读取：`DatasourceRepository.MinuteBars` / `MinuteBarsForCodes` 在 `date` + `code` 条件外增加本地交易日 `ts >= 当日 00:00 Asia/Shanghai AND ts < 次日 00:00 Asia/Shanghai` 范围条件，让 TimescaleDB 按 `ts` 裁剪 chunk（避免全表/多 chunk 扫描）；批量接口一次返回当日命中池与持仓股代码的分钟线。

#### 分钟线采集（T-91）
- 线程：`services/datasource/app/minute_collector.py` 的后台线程随服务启动，`DATASOURCE_INTRADAY_ENABLED`（缺省 true）可关闭；服务关闭时先落盘当前分钟再退出。
- 交易时段：`09:15–11:32` 与 `12:58–15:02`（`Asia/Shanghai`），覆盖开盘集合竞价（09:15–09:25）与收盘集合竞价（14:57–15:00）；午休与盘后不轮询、不发任何上游请求。交易日取自新浪 `calendar_trade_date_hist_sina`（按进程每日缓存），取不到时退化为工作日判断。
- 采样间隔：起步 `15s`；连续 3 次成功且无限流降到 `10s`；出现限流或失败立即退避到 `30s`，并优先换下一个快照源。实际等待还不得小于共享的 `rate_limit.backoff_remaining_seconds`。
- 快照源：东财 `stock_zh_a_spot_em`（1 个请求）→ 新浪 `stock_zh_a_spot_sina` → 腾讯 `qt.gtimg.cn`（按 `securities` 活跃票分 800 一批）。三者共用 `SourceRouter` 的熔断器与限流/退避状态；与回填/一次性采集共用同一上游预算，`run_fetch` 进行中时本轮轮询让路（`last_error=skipped_busy`）。
- 成交量单位：东财/腾讯为「手」（科创板腾讯已是股，用 `tencent_batch.volume_to_shares`），新浪为股；统一折算为股后进入聚合。
- spool：每次轮询写一个 gzip JSONL 到 `DATASOURCE_INTRADAY_SPOOL_DIR/minute/YYYY-MM-DD/HHMMSS-<source>.jsonl.gz`，每行 `[code, price, cum_volume, cum_amount]`；保留 `DATASOURCE_INTRADAY_SPOOL_RETAIN_DAYS`（缺省 30）天；不进 PostgreSQL，可离线重算。
- 聚合：以分钟开始时间标记；`open`/`close` 取分钟内首/末样本最新价，`high`/`low` 取样本极值；`volume`/`amount` 为上游累计值相对上一分钟末样本的差分（当日首分钟以 0 起算，含集合竞价量）；无成交量的分钟跳过；跨分钟缺口后的一根以自身首样本为基线，避免把缺口量重复计入。
- 台账：每 20 次轮询与收盘后按当日实际行数刷新 `dataset_days`，保证健康页行数与库内一致。
- 盘后对账（`15:05` 起，每日一次）：按当日 `daily_bars` 交易代码比较实际 bar 数（当日 `daily_bars` 覆盖不足 90% 时改用 `securities_memberships` 的 as-of 股票池作为目标，避免只补到当日残缺名单里的代码），期望值取当日 95 分位 bar 数（至少 `200`，容忍 2 根边界）；缺口按批用上游分钟 K 线补，单次最多 `DATASOURCE_INTRADAY_RECONCILE_MAX_BATCHES`（缺省 20）批，剩余缺口保留并可在状态里看到。北交所默认不补，`--bse` 时由新浪分钟 K 线补齐（不再依赖东财 push2）。
- 诊断：`GET /intraday` 与 `GET /routing` 的 `intraday` 字段返回运行状态（`running`/`phase`/`in_session`/`interval_seconds`/`polls`/`bars`/`last_poll_at`/`last_success_at`/`last_source`/`last_error`/`rate_limit`/`breakers`/`spool`/`reconcile`）。
- 运维工具：`python -m app.minute_tools status|replay|reconcile|simulate`（离线重算、对账、合成样本自检）。
- 配置（环境变量）：`DATASOURCE_INTRADAY_{ENABLED,POLL_SECONDS,FAST_SECONDS,BACKOFF_SECONDS,SPOOL_DIR,SPOOL_RETAIN_DAYS,RECONCILE_MIN_BARS,RECONCILE_AFTER,RECONCILE_BATCH_SIZE,RECONCILE_MAX_BATCHES,FORCE_SESSION}`

#### limit_pool（涨停 / 炸板 / 跌停池）
- date TEXT NOT NULL
- code TEXT NOT NULL
- status TEXT NOT NULL　—— `limit_up` / `failed` / `limit_down`，CHECK 约束
- limit_price DOUBLE PRECISION　—— 涨停价；跌停池无独立价列，取当日收盘价
- close DOUBLE PRECISION
- pct DOUBLE PRECISION　—— 涨跌幅（%）
- consecutive_count INTEGER　—— 连板数（`limit_up`）或连续跌停数（`limit_down`）；`failed` 为空
- industry TEXT　—— 所属行业（三个池的 `所属行业`，可空；上游没有「涨跌停原因」字段）
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- PRIMARY KEY (date, code)；索引：idx_limit_pool_date_status (date, status)
- 同一代码同一日只保留最终状态一行，优先级 `limit_down` > `limit_up` > `failed`，保证主键与主应用 join 不产生重复行

#### limit_reason（涨跌停原因，同花顺）［已实现·T-102］
- date TEXT NOT NULL　—— 交易日（YYYY-MM-DD）
- code TEXT NOT NULL
- status TEXT NOT NULL　—— `limit_up` / `limit_down`，CHECK 约束
- reason TEXT　—— 上游原因文本（如「冰雪运动+健身器材+DeepSeek概念」），可空
- limit_type TEXT　—— 涨停类型（换手板/一字板等），仅涨停池提供
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- PRIMARY KEY (date, code)；索引：idx_limit_reason_date_status (date, status)
- 来源：东财三个池没有原因字段，本表单独采集同花顺数据中心；跌停池上游无原因，`reason` 留空，不做推断
- 未收盘/未发布时上游返回 total=0，属合法空结果（契约 `empty_ok=true`），只写运行记录

#### securities_industry（行业映射，申万行业分类）［已实现·T-102］
- code TEXT PRIMARY KEY
- industry TEXT NOT NULL　—— 申万二级行业名称（如「半导体」「软件开发」），重名后缀 Ⅱ/Ⅲ 已去掉
- source TEXT NOT NULL　—— 当前固定 `sw_2021`
- fetched_at TEXT NOT NULL
- 维护：`python -m app.sync_industry`（`--dry-run` 只看统计）拉申万《个股行业分类变动历史》与巨潮《申万行业分类标准》，按 code 覆盖更新。两份文件都成功才写库，重复执行幂等；行业是慢变量，按月刷新即可
- 用途：个股详情、搜索结果、涨跌停清单的行业展示；`limit_pool.industry` 为空时回退读本表。本表是维度表，不参与行情数据集缺口判定

#### free_float（自由流通股本与总股本变更点）
- effective_date TEXT NOT NULL　—— 股本变更生效日（YYYY-MM-DD）
- code TEXT NOT NULL
- free_float_shares BIGINT NOT NULL　—— 自由流通股本（股）
- total_shares BIGINT，可空　—— 总股本（股；与自由流通股本分列，缺失不用自由流通补）
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- PRIMARY KEY (code, effective_date)；索引：idx_free_float_effective_date (effective_date, code)
- 只存股本变更点，不存 `free_float_mktcap` / `total_mktcap`。读取时按 `effective_date <= 目标日` 取每 code 最新一条，自由流通市值 = free_float_shares × 当日 close；总市值 = total_shares × 当日 close；自由流通换手 = 当日 volume / free_float_shares × 100
- 旧每日快照表不迁移（可重采）：服务启动检测到旧 `date` 列时整表重建
- `dataset_days.rows` 记 `effective_date <= 采集日` 的累计变更点行数；无上游变更的成功采集记 `0` 行

#### suspension（停复牌信息）
- date TEXT NOT NULL　—— 交易日（YYYY-MM-DD）
- code TEXT NOT NULL
- name TEXT　—— 证券名称
- suspend_start TEXT　—— 停牌开始日
- suspend_end TEXT　—— 停牌截止日，可空
- suspend_duration TEXT　—— 停牌期限（如「停牌一天」「连续停牌」）
- reason TEXT　—— 停牌原因
- market TEXT　—— 所属市场
- resume_date TEXT　—— 预计复牌日，可空
- schema_version INTEGER NOT NULL
- fetched_at TEXT NOT NULL
- PRIMARY KEY (date, code)；索引：idx_suspension_code_date (code, date)
- 口径：仅保留「当日处于停牌中」的记录，使表成为按日的干净停牌快照。

#### indices / index_daily_bars / index_minute_bars / index_quotes（核心指数，T-139）
- `indices`（每日清单快照）：`date`、`symbol`（带市场前缀 `sh/sz/bj`，如 `sh000001`）、`name`、`market`（`sh/sz/bj`）、`sort_order`、`schema_version`、`fetched_at`；PK `(date, symbol)`
- `index_daily_bars`：`date`、`symbol`、`open`、`high`、`low`、`close`、`pre_close`、`pct_chg`、`volume`（股）、`amount`（元，可空：Sina 指数日线无成交额）、`schema_version`、`fetched_at`；PK `(date, symbol)`；索引 `(symbol, date DESC)`
- `index_minute_bars`：`date`、`ts TIMESTAMPTZ`（Asia/Shanghai 分钟开始时间）、`symbol`、`open`、`high`、`low`、`close`、`volume`（股）、`amount`（元，可空）、`schema_version`；PK `(symbol, ts)`；索引 `date`、`(symbol, date)`；不存逐行 `fetched_at`
- `index_quotes`：`date`、`symbol`、`name`、`price`、`pre_close`、`open`、`high`、`low`、`pct_chg`、`volume`（股）、`amount`（元）、`quote_time`（ISO8601）、`schema_version`、`fetched_at`；PK `(date, symbol)`
- 核心清单：上证指数 `sh000001`、深证成指 `sz399001`、创业板指 `sz399006`、沪深 300 `sh000300`、中证 500 `sh000905`、中证 1000 `sh000852`、科创 50 `sh000688`、北证 50 `bj899050`、上证 50 `sh000016`；指数独立建表，不写入 `securities/daily_bars/minute_bars`，避免与股票 6 位代码冲突
- 来源与范围：日线来自 akshare `index_zh_daily_sina`（全历史、无 amount，`pre_close/pct_chg` 由排序后上一收盘派生；盘后部分指数更新延迟时，单日/近期缺失日用新浪指数分钟线聚合完整当日 OHLCV 兜底，单日部分成功缺失其余指数时整体失败等待重试，不把部分行标为当日完成）；分钟线来自 Sina `getKLineData`（约最近 1023 根，可带 amount，窗口外 `out_of_range`）；快照来自腾讯批量报价 `qt.gtimg.cn`（实时）；清单为内置核心列表。`schema_version=1`

#### import_jobs（手动文件导入，T-107）
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- source TEXT NOT NULL DEFAULT 'tdx_upload'
- status TEXT NOT NULL　—— `pending` / `running` / `success` / `partial` / `failed`
- overwrite BOOLEAN NOT NULL DEFAULT FALSE　—— 日线是否覆盖已有行（false=只补缺）
- files_total / files_done INTEGER
- rows_read / rows_written / rows_skipped BIGINT
- min_date / max_date TEXT　—— 本次导入涉及的数据日期范围
- detail TEXT　—— JSON：`files[]` 逐文件 `{file,code,kind,rows,added,updated,existing,no_prev_close,invalid,skipped,mapping_version,period,error}`，以及 `unknown_codes`
- error TEXT　—— 顶层失败原因
- created_at / started_at / finished_at TEXT
- 索引：idx_import_jobs_status (status, id DESC)
- 语义：上传请求只落地文件并创建作业；解析、校验、写库在 datasource 服务的后台单线程执行（同一时刻一个导入），前端按 id 轮询进度。

#### fetch_runs（采集运行记录）
- id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY
- dataset TEXT NOT NULL
- params TEXT NOT NULL DEFAULT ''
- source TEXT NOT NULL DEFAULT ''
- started_at TEXT NOT NULL
- finished_at TEXT
- status TEXT NOT NULL　—— `running` / `success` / `invalid` / `failed`，CHECK 约束
- rows_fetched INTEGER NOT NULL DEFAULT 0
- error_code TEXT
- error_detail TEXT
- request_summary TEXT
- raw_payload TEXT　—— 原始响应（截断）
- attempts TEXT NOT NULL DEFAULT ''　—— 回退链 JSON（每源 outcome/code/elapsed_ms，含 circuit_open 跳过记录）
- diff_json TEXT　—— 显式强制重采的 `{added, updated, deleted}` 行数差异（T-92）；普通采集为 NULL
- 索引：idx_fetch_runs_dataset_started (dataset, started_at)、idx_fetch_runs_status (status)

#### dataset_days（每日覆盖台账）
- dataset TEXT NOT NULL
- date TEXT NOT NULL　—— 日期：按日数据集为交易日，`free_float` 变更点区间补齐按自然日；快照类数据集为采集日（T-77，不再使用哨兵日期）
- status TEXT NOT NULL　—— `success` / `failed` / `no_data`，CHECK 约束
- rows INTEGER NOT NULL DEFAULT 0　—— 该数据集该日实际存储行数；成功空结果写 `0`
- last_error_code TEXT
- fetched_at TEXT NOT NULL　—— 最近一次成功时间
- last_attempt_at TEXT NOT NULL　—— 最近一次尝试时间（成功或失败）
- acknowledged_at TEXT NULL　—— 人工确认「该日失败已处理」的时间（ISO8601）；NULL 表示未确认（T-76）
- ack_note TEXT NULL　—— 确认备注，可空（T-76）
- PRIMARY KEY (dataset, date)；索引：idx_dataset_days_dataset_date (dataset, date DESC)、idx_dataset_days_status_date (status, date DESC)
- 写入规则：每次采集结束按 `dataset + date` upsert。优先级 `success` > `no_data` > `failed`：失败重试不降级已有成功行（`status`/`rows`/`fetched_at` 保留成功值），只刷新 `last_attempt_at` 与 `last_error_code`；`no_data` 同样不降级已有成功行；后续成功清除错误码并升级状态。
- 确认重置（T-76）：任何一次新的 upsert 都会清空 `acknowledged_at` / `ack_note`——同一日期再次失败即重新激活失败，成功或 `no_data` 则视为已解决（确认信息不再有意义）。确认只影响覆盖状态与展示，不删除台账行。
- `no_data`（T-72）：上游对某日确无数据（如 `limit_pool` / `suspension` 超出上游保留窗口，`out_of_range`）时记 `no_data`、`rows=0`，运行记录仍为成功、不判作业失败；失败重试不降级已有 `no_data`，后续成功可升级为 `success`。
- 语义：区分「采过且为空」「上游确无数据」「从未采集」「有未确认失败」「失败已确认」五种情形，是覆盖度与缺口的权威来源。
- 变更（T-72）：新增 `no_data` 状态；`no_data` 日视为已覆盖（不计入 `recent_missing`）；`free_float` 区间补齐按区间内每个自然日（截至今天）写一条 `success`，`rows` 为该日生效的变更点数。
- 变更（T-76）：新增 `acknowledged_at` / `ack_note`；未确认失败超过关注窗口仍未成功即视为历史（仍保留、仍列出，但不再计入需关注）。
- 变更（T-92）：关注窗口改为 **15 个自然日**（不再按交易日折算）；窗口外且该日无任何 canonical 行的 `failed` 台账行直接删除（`fetch_runs` 保留审计），有行的修成 `success` 并清空 `last_error_code` 与确认字段；休市日的台账行不写、并会被自愈删除；台账以 canonical 实际行数自愈（见「台账自愈」）。
- 变更（T-77）：快照数据集改为按采集日写台账（`rows`=当日活跃票数，失败写 `failed`），不再写哨兵日；快照的「齐全/缺口」不按日判定。
- 变更（T-78）：区间采集（`start`/`end`，如 `daily_bars` 回填按代码批）成功后，按区间内每个「已有存储行」的日期 upsert `success`，`rows` 取该日实际存储行数（多批累计）；无行日期不写、失败单元不写。

#### 台账自愈（T-92）［已实现］
`dataset_days` 是 canonical 表的缓存，不能与数据本身长期不一致。服务在**启动、每次回填作业结束、每次读取覆盖之前**运行自愈（`DatasourceRepository.HealLedger`）：

- 轻量部分（每次读取都跑；台账健康时零改动）：删除休市日台账行；把「台账为 `failed`/`no_data` 但该日实际有行」的日子改写为 `success` 并写入实际行数、清空错误码与确认字段；删除超过 15 个自然日且该日无任何 canonical 行的 `failed` 行。实现上先取「台账里非 success 的日期」，通常为空，再只对这些日期统计 canonical 行数，因此常态开销接近零。
- 完整部分（仅启动与回填后，读路径 5 分钟内不重复）：反向发现「canonical 有行但台账缺失」的日期并补 `success`，窗口为最近 30 天。
- 常量：`healWindowDays=30`、`healInterval=5m`、`failureWindowDays=15`（自然日）。
- 覆盖统计仍读台账（自愈后与 canonical 一致），不逐次聚合大表。

### Provider 端口与能力矩阵［已实现］
数据源适配统一走 Provider 端口（`services/datasource/app/provider`）。新增/替换源只加一个 adapter 并在注册表注册，不改服务编排与对外契约。

- 规范数据集常量：`securities` / `daily_bars` / `corporate_actions` / `minute_bars` / `limit_pool` / `free_float` / `suspension`。
- 端口协议 `Provider`：
  - `name: str`　—— 内部源标识（如 `akshare`），用于路由与运行记录；不得出现在对外数据集 API。
  - `capabilities() -> dict[dataset, list[ParamSpec]]`　—— 该源实际支持的数据集及各数据集接受的参数；未列出的数据集视为不支持。
  - `fetch(dataset, params) -> FetchResult`　—— 采集并归一化为规范行集；`FetchResult` 含 `dataset/source/rows/raw/schema_version/meta`。上游异常必须抛结构化错误，不得 panic。
- 参数契约 `ParamSpec`：`name` / `required` / `description` / `example`。未知参数或缺失必选参数返回 `invalid_params`。
- 注册表 `ProviderRegistry`：按数据集聚合可用源；`capability_matrix()` 覆盖全部规范数据集并标出每个源的支持/缺失。
- 选源与回退是独立路由组件，端口本身不含优先级逻辑（优先级与回退在 T-51 落地）。
- 结构化错误码：`unknown_dataset` / `unsupported_dataset` / `out_of_range` / `invalid_params` / `unknown_source`，统一 `{code, message, dataset, source}`。
- 上游「无数据」语义（T-72）：`limit_pool` / `suspension` 在按日采集时，若所有候选源均返回 `out_of_range`，视为该日上游确无数据：`fetch_runs` 记 `success`（`meta.no_data=true`）、`dataset_days` 记 `no_data`、不写数据集行；接口返回 200 供回填作业继续推进。其它数据集（如 `daily_bars` 区间、`free_float` 截至快照）的 `out_of_range` 仍是错误（404）。`suspension` 的判定窗口见「suspension 适配」历史窗口：请求日早于响应内最早 `停牌时间` 时抛 `out_of_range`，窗口内无停牌按成功空结果。

**能力矩阵**

各源对规范数据集的支持情况（随适配任务落地更新）：

| 源 | securities | daily_bars | corporate_actions | minute_bars | limit_pool | free_float | suspension | 备注 |
|---|---|---|---|---|---|---|---|---|
| akshare | 已实现 | 已实现 | 已实现（按代码批×除权日区间） | 已实现（东财 1 分钟，仅抢救窗口内历史） | 已实现 | — | 已实现 | securities 走交易所列表接口；daily_bars 新浪主/东财备；minute_bars 东财 1 分钟历史（上游仅保留数日）；limit_pool 东财涨停池/炸板池/跌停池；suspension 东财停复牌；自由流通市值不由 akshare 提供 |
| ths_limit（同花顺） | — | — | — | — | 已实现（历史回退） | — | — | `data.10jqka.com.cn` 涨停池/跌停池分页取全；`limit_pool` 仅在东财 `out_of_range` 时回退（无炸板池/行业）；`limit_reason` 主源（含 `reason_type`/`limit_up_type`） |
| sina_minute（新浪） | — | — | — | 已实现（抢救主源，仅窗口内历史） | — | — | — | `quotes.sina.cn` 1 分钟 K 线，最近 1023 点（约 4 个交易日），真实 OHLCV **且带逐分钟成交额**，**覆盖北交所**；不受东财 push2 限流影响 |
| tencent_minute（腾讯） | — | — | — | 已实现（抢救备源，仅窗口内历史） | — | — | — | `ifzq.gtimg.cn` mkline m1，最近约 800 点（约 3 个交易日），真实 OHLCV、无逐分钟成交额、不覆盖北交所；不受东财 push2 限流影响 |
| eastmoney_ff（HTTP） | — | — | — | — | — | 已实现 | — | 东财 F10 自由流通股本与总股本变更点；按变更生效日存储，不拉收盘价 |
| csv_free_float（兜底） | — | — | — | — | — | 已实现 | — | 目录 CSV（`effective_date,code,free_float_shares[,total_shares]`）变更点导入；只产股本，不产市值 |

实时能力以服务 `GET /capabilities` 返回为准；调用方不应假设上表固定。

**akshare 适配（T-46）实际字段来源与限制**
- securities：上交所 `stock_info_sh_name_code`（主板A股/科创板）、深交所 `stock_info_sz_name_code`（A股列表，带「板块」）、北交所 `stock_info_bj_name_code`。板块与上市日直接取交易所接口，ST 由名称判定。实测覆盖约 5583 支。
- daily_bars：单日/补齐优先新浪 `stock_zh_a_hist_sina`（历史深、较少限流）；**历史区间优先东财 `stock_zh_a_hist_em` 的区间接口**，避免新浪每次返回全量历史造成长请求，东财限流/失败再回退新浪。request 带 30s 超时并重试一次。新浪无昨收列，pre_close 由区间前一日 close 链式推导，pct_chg 据此计算；东财 volume（手）换算为股，turnover（%）直取；新浪 volume 为股、turnover 为小数需×100。
- 限制：东财 push2 行情接口存在 IP 限流（`rate_limited`），故默认走新浪；请求范围无数据抛 `out_of_range`，不返回空数据；上游异常统一结构化错误并附原始摘要。
- minute_bars（T-90 / T-96）：抢救顺序为新浪 `quotes.sina.cn` 1 分钟 K 线（1023 点、带成交额、覆盖北交所）→ 腾讯 `ifzq.gtimg.cn` mkline m1（约 800 点、无成交额、不覆盖北交所）→ 东财 `stock_zh_a_hist_min_em(period="1")`（push2 限流，兜底）。腾讯每股返回最近约 800 点（约 3 个交易日），真实 OHLCV，无逐分钟 `amount`（规范行 `amount=NULL`），不覆盖北交所（`bj` 代码跳过，回退东财）。腾讯 `volume` 单位随板块不同：科创部（68xxxx）已是股，沪深/创业板是手——规范化时统一乘 100（科创部除外），规则与日线腾讯适配共用一处（`tencent_batch.volume_to_shares`）。东财每股返回最近约 5 个交易日，有 `成交额`，但其分钟 `开盘` 恒为 0，规范 `open` 取前一分钟收盘（首分钟取当分钟收盘）。两源都必须逐股小批 + 限速 + 熔断，禁止无 `codes` 的全市场单次请求；上游保留窗口外的日期返回空 → `out_of_range`，不伪造。
- 上游响应样本存档：`docs/archive/datasets/`。

**akshare 适配（T-47 / T-68）limit_pool 字段来源与限制**
- 涨停池 `stock_zt_pool_em(date)`：有 `连板数`、无涨停价；涨停价由 `limit_price(pre_close, board)` 反推（pre_close = close / (1 + 涨跌幅/100)）。
- 炸板池 `stock_zt_pool_zbgc_em(date)`：有 `涨停价`、无连板数；连板数留空。
- 跌停池 `stock_zt_pool_dtgc_em(date)`：有 `连续跌停`、无跌停价；`limit_price` 取 `最新价`（收盘价），`pct` 取 `涨跌幅`。
- 三路独立采集，任一路失败写入 `meta.partial_errors` 但不吞其余两路；三路全空才 `out_of_range`。同一代码同日多池并存时按 `limit_down > limit_up > failed` 保留最终状态，主键 `(date, code)` 不冲突。
- 涨停价判定集中在 `limit_price(pre_close, board)`：主板 10%、创业板/科创板 20%、北交所 30%，四舍五入到分；供日线派生与涨停池共用。
- 限制：上游仅覆盖近期交易日；空结果按 `out_of_range` 处理，不当作有效空数据。实测 2026-12-11 涨停 57 + 炸板 15 + 跌停 6，样本：`docs/archive/datasets/limit_pool-2026-12-11.json`。

**free_float 适配（T-48 / T-69）数据来源与限制**
- HTTP（`eastmoney_ff`，优先）：东财 F10 `RPT_F10_EH_EQUITY` 取自由流通股本 `FREELIQCI_SHARES` 与总股本 `TOTAL_SHARES`（`IS_USE=1`）。每行是股本变更点：`effective_date = END_DATE`、`free_float_shares = FREELIQCI_SHARES`、`total_shares = TOTAL_SHARES`（缺失或 ≤0 置空）。
- 请求形态：`date` 为截至日，取每 code `END_DATE <= date` 的最新一条（每 code 一行，供每日采集）；`start` / `end` 为区间模式，返回窗口内全部变更点（供一次性历史补齐）；无参数返回全部历史。`date` 与 `start/end` 不可同时使用。
- 市值与自由流通换手不落库：读取时按 `effective_date <= 目标日` 取最新股本，自由流通市值 = free_float_shares × 当日 close，总市值 = total_shares × 当日 close，自由流通换手 = 当日 volume / free_float_shares × 100。选股条件 7 结果口径与旧模型一致。
- CSV（`csv_free_float`，兜底）：目录 `FREE_FLOAT_CSV_DIR`（默认 `data/free_float`）下 `*.csv`，列 `effective_date,code,free_float_shares`（兼容旧表头 `date` 作为变更日；可选 `total_shares` 列）；同样支持 `date` 截至快照与 `start/end` 区间。
- 口径：`free_float_shares` 为自由流通口径（东财 `FREELIQCI_SHARES`），严格小于普通流通/总股本，禁止用普通流通市值冒充；`total_shares` 为总股本（东财 `TOTAL_SHARES`），两者分列存储。实测 600000 自由流通 12.44B vs 总股本 33.3B。
- 限制：结果行数低于健全下限（500）判 `out_of_range`；CSV 无文件/无区间数据同样 `out_of_range`。上游异常统一结构化错误。样本：`docs/archive/datasets/free_float-2026-12-12.json`。
- 旧数据：T-69 之前按日存储的快照不迁移，可重采；启动时若检测到旧 `date` 列会重建 `free_float` 表。

**suspension 适配（T-62）数据来源与限制**
- 上游 `stock_tfp_em(date)`（东财停复牌信息）：返回代码/名称/停牌时间/停牌截止时间/停牌期限/停牌原因/所属市场/预计复牌时间。仅保留「当日处于停牌中」的记录（`停牌时间 <= date` 且 `停牌截止时间` 为空或不早于 `date`），丢弃未来开始与已结束记录。
- 口径：停牌状态直接取上游，不从日线推断。「当日无停牌」是合法状态，空结果按成功处理（区别于 limit_pool 空结果即 `out_of_range`）；`validate_rows` 对 suspension 空结果放行。调度齐全判据按契约 `empty_ok=true` 处理，但仍要求当日有成功采集记录，「从未采集」不算齐全（T-66）。
- 历史窗口（T-72）：上游按请求日期返回该日期前后仍在停牌中的公告（实测 2023-01-05 返回 1167 条、最早停牌开始 2022-12-26；2010 年返回的最早开始日为 2012-02-22），不是只返回当前列表，因此历史可按日回填。适配层以响应中最早的 `停牌时间` 作为可回答窗口起点：请求日早于该起点时抛 `out_of_range`，由采集编排记为 `no_data`；窗口内无匹配记录按成功 0 行处理。历史结果受上游保留窗口限制，不保证与当日实时快照完全一致。

**源优先级与稳定性（T-51）［已实现］**
选源与回退是服务内部行为（`services/datasource/app/routing.py`），对外仍只按数据集。
- 优先级：默认按 Provider 注册顺序；可用 `DATASOURCE_SOURCE_PRIORITY`（JSON，`{"dataset":["srcA","srcB"]}`）按数据集覆盖顺序，未列出的源追加在后。
- 回退链：按优先级逐个尝试；某源失败（上游错误）或返回结果校验不通过即回退下一源；第一个产出有效数据的源胜出并写库。每个尝试的 outcome/code 记入 `fetch_runs.attempts` 与响应 `meta.attempts`。
- 熔断：单源连续失败达 `DATASOURCE_BREAKER_THRESHOLD`（默认 3）后打开，冷却 `DATASOURCE_BREAKER_COOLDOWN_SECONDS`（默认 60s）内跳过；冷却结束进入半开，允许一次探测，失败立即重开、成功归零。冷却期内被跳过的源记 `circuit_open`。`out_of_range`（上游确无该日数据）不计入连续失败，避免历史补齐跨过超出上游窗口的日期时误熔断（T-72）。
- 限速：相邻上游调用最小间隔 `DATASOURCE_MIN_INTERVAL_SECONDS`（默认 1.0s）；并发上限 `DATASOURCE_MAX_CONCURRENT`（默认 1）。钉源调试调用不经过限速/熔断。
- 全失败：所有候选源均失败或全部熔断打开时，写 `failed` 运行记录（`error_code=all_sources_failed`），不写任何数据集行，接口返回 502；`limit_pool` / `suspension` 按日采集时全部 `out_of_range` 的例外见「上游『无数据』语义」。
- 诊断：`GET /routing` 返回各数据集源顺序、熔断状态、限速间隔与抖动、限流/退避状态，以及分钟线采集线程状态 `intraday`（见「分钟线采集」）

**采集限频与全市场日线增量采集（T-58）［已实现］**
- 逐支请求节流：走逐支接口（历史区间/补齐）时，相邻请求之间强制最小间隔 `DATASOURCE_MIN_INTERVAL_SECONDS`（默认 1.0s）并叠加随机抖动 `DATASOURCE_JITTER_SECONDS`（默认 0.5s）。默认值保证全市场一轮不触发常见上游限流（明显大于旧 0.5s 量级）。整次 fetch 之间的限速（`RateLimiter.wait`）与逐支请求之间的限速（`AkshareProvider._throttle`）分别生效。
- 整市场快照优先：当日（`date` 为今天且为工作日）的全市场 `daily_bars` 采集只走 akshare 全市场快照 `stock_zh_a_spot_em`，一次请求覆盖全市场；快照缺字段（停牌无最新价等）的行丢弃，**不再回退到逐支全市场**（那会串行数千次上游调用并拖死主应用请求）。快照失败直接返回错误，由调度下一轮重试。历史区间/单日历史必须携带显式 `codes` 批次（回填规划器默认如此）；无 `codes` 的全市场历史请求快速返回 400，不再静默逐支。运行记录 `meta.path` 标明 `snapshot` / `per_code`。
- 增量采集：单日 `daily_bars` 采集只请求该日尚无数据的代码（按 `date+code` 判断存在性，`_incremental_daily_bars_params`）。已齐的代码跳过；当日全齐时短路返回 `rows_written=0`、`meta.skipped=all_present`，不产生上游请求。重复调用廉价。显式 `codes` 列表与区间采集不做增量收窄。
- 区间分批回填（T-71）［已实现］：历史区间由后台回填作业按「`start`/`end` + `codes` 代码批」调用逐支接口；新规划批大小默认 **25**、服务端上限 25（API 仍接受 10–100，超出按 25 收敛，避免单批超过 HTTP 超时），批间沿用上述节流；每批独立事务、按 `(date,code)` 幂等 upsert，失败批次只影响自身单元、可单独重试。区间首日 `pre_close` 保留回看：新浪路径保留回看窗口内 close 链式推导；东财回退路径同样保留 `start` 之前回看行的 close 作为首日 `pre_close`（`_rows_from_em`），避免区间首日 `pre_close` 为空。区间单批请求的桥接超时放宽到 600s（正常批 60–90s 完成），单日采集/快照也用 600s 客户端超时。每个日线批次在处理代码时还有 420s 内部时间预算；到预算后停止发起新的逐支请求并返回已收集行，剩余代码留给下一单元。北交所代码不走 Sina 回退，单代码超时收短到 10s，避免 25 个 BSE 代码串行超时拖过 600s。
- 限流识别与退避：捕获上游 `rate_limited` 时本轮立即停止（不硬顶、不重试限流调用），本轮已采集的行照常 upsert 保留（`ProviderError.partial_rows`），进入指数退避 `DATASOURCE_RATE_LIMIT_BACKOFF_BASE_SECONDS`（默认 30s）× 2^(n-1)，上限 `DATASOURCE_RATE_LIMIT_BACKOFF_MAX_SECONDS`（默认 600s）。下一轮从剩余代码继续补。`fetch_runs` 记 `status=failed`、`error_code=rate_limited`、已写行数与退避信息。
- 限流状态可查询：`GET /routing` 新增 `rate_limit` 字段：`{rate_limited, backing_off, consecutive_limits, last_limited_at, backoff_remaining_seconds, backoff_seconds}`，并新增 `jitter_seconds`。主应用 `GET /api/datasource/routing` 透传该结构，供前端消费。
- 幂等与运行记录保持现状：仍按 `date+code` upsert，仍写 `fetch_runs`；`attempts` 记录所用路径（`snapshot`/`per_code`/`incremental`）、限流与退避信息。

## API 契约

### 策略
- GET    /api/strategies ［已实现］　返回全部策略（含停用），含 is_active、sort_order、ir、params；按 sort_order、id 升序
- POST   /api/strategies ［已实现］　body `{name, current_detail, ir?, params?}`；name 重复 409；current_detail 空 400；提供 ir 时校验（非法 400 `invalid_ir`），省略 ir 时按 current_detail 规则解析（未识别片段记录但不阻断，允许空 IR）；成功后同时插入首条 revision（含 ir/params 快照）；is_active 默认 true；sort_order 接到当前最大值 + 1
- GET    /api/strategies/:id ［已实现］　含 params
- PUT    /api/strategies/reorder ［已实现］　body `{ "ids": number[] }`，必须恰好为全部策略 id 的一个排列，否则 400；按数组下标写入 sort_order；不写 revision、不改 updated_at
- PUT    /api/strategies/:id ［已实现］　body `{name, current_detail, ir?, params?, note?}`；改名冲突 409；detail / ir / params 任一变化插入新 revision（含 ir 与 params 快照，可带 note）；省略 ir 时：detail 变化则按新内容规则解析（未识别片段记录、允许空 IR），未变化则沿用当前 IR；省略 params 沿用当前参数；更新 updated_at
- PUT    /api/strategies/:id/active ［已实现］　body `{ "is_active": true|false }`；停用不删历史数据、不生成 revision
- DELETE /api/strategies/:id?confirm=true ［已实现］　未带 confirm 且存在关联数据 409；带 confirm 级联删除
- GET    /api/strategies/:id/revisions ［已实现］　changed_at 倒序，每条含 detail、ir 与 params 快照
- GET    /api/strategies/:id/picks ［已实现·T-80/T-101/T-135］　免费套餐仅允许查看最近 20 个有日线台账交易日（`tracking_earliest_date` 起），更早日期返回 403 `membership_required`（`feature:"tracking_history", limit:20`）；会员不限。　查询参数 `date`（必填）、`forward_days`（可选，0–5，缺省 3）；返回该策略该日的命中票快照 `{date, strategy_id, strategy_name, strategy_revision_id, ir_hash, snapshot_at, has_snapshot, latest_revision_id, stale, total, limit_up, failed_limit, metric_total, metric_source, detail, params, picks:[{date, strategy_id, code, name, board, close, pct_chg, amplitude, free_float_mktcap, consecutive_count, is_limit_up, is_failed_limit, strategy_revision_id, created_at}]}`；`strategy_revision_id / ir_hash / snapshot_at` 为快照版本元数据（0 命中日来自 funnel 行），`has_snapshot` 表示该日是否已筛选（含 0 命中），`latest_revision_id` 为策略最新修订，`stale` 为快照版本与最新修订/当前 IR 指纹不一致或元数据未知；`detail` 为快照时点的策略说明（取 `strategy_revision_id` 对应修订，缺失时为空），`ir` 为快照时点的条件树，`params` 为旧版参数快照，`funnel` 为条件漏斗 `[{field, op, window?, window2?, offset?, value, explain, count}]`（累计通过票数与服务端中文条件说明），`picks[].evidence` 为逐条件判定明细 `[{field, op, window?, window2?, offset?, value, actual, pass, missing?}]`；无该日快照时 `picks=[]`、`total=0`（不报错）；date 非法 400；策略不存在 404。T-101：`forward_days` 指定「后续表现」列数（命中日之后的交易日数，缺省 3、最多 5）；返回 `forward_dates`（仅包含确有行情的日期）与每只票的 `forward:[{date, close, pct_chg}]`（逐日自身涨跌幅，不计算累计值/相邻差值）；某日无行情的票该日 `close=0`；越界 400。另返回同日指标的手动值 `metric_total / metric_limit_up / metric_failed_limit`，供「显示手动录入」使用
- GET    /api/strategies/:id/pick-days ［已实现·T-80/T-135］　查询参数 `from` / `to`（可选）；免费套餐省略 `from` 时自动截取最近 20 个有日线台账交易日，显式 `from` 早于该范围返回 403 `membership_required`（`feature:"tracking_history"`）；会员不限；返回有快照的日期列表 `[{date, total, limit_up, strategy_revision_id, ir_hash, snapshot_at, stale, latest_revision_id}]`，按日期倒序，最多 200 条；快照包含 `selection_funnels` 中已计算但 0 命中的日期（`total=0`），只有未计算的日子不出现在列表中；`stale` 规则同 `picks`；策略不存在 404

### 指标
- GET  /api/metrics?from=&to=&strategy_id=&source= ［已实现］　strategy_id=all 按日聚合三列求和并重算 seal_rate/break_rate，数字为单策略、省略为未筛选明细；`source=manual|auto` 只看对应来源（回顾页通过「手动 / 自动」切换传入，默认 `auto`）：`auto` 返回自动计算结果——auto 行用当前值，manual 行若有 auto_* 留痕则投影为 source=auto 并使用 auto_* 三列（不返回 corrected_at 与 auto_* 审计字段），从未自动计算的 manual 行不出现；`manual` 返回 manual 行的手动值并保留 auto_*/corrected_at 审计字段；未传 source 返回原始行（当日聚合任一条 auto 则 source=auto）；strategy_id=all 的过滤/投影语义同上；返回体含 seal_rate、break_rate、strategy_name（JOIN 当前名）、source
- POST /api/metrics ［待实现］　date+strategy_id 冲突 409 + 已有记录体（含 id）
- PUT  /api/metrics/:id ［待实现］
- GET  /api/metrics/dates ［待实现］　已有指标日期，升序去重

### 自动选股（selection）［已实现］
主应用只读 `datasource` schema，按策略 IR（条件树）对指定交易日做全市场筛选，把结果写为 `strategy_metrics` 的 `source='auto'` 行并保存命中票快照。旧策略启动时按 params 编译为等价 IR；引擎不再读取 params。数据源服务不可用时不计算、不写库，返回 503 `datasource_unavailable`。
- 输入装配：以 `daily_bars(date)` 为主表（缺失或为空返回 422 `no_data`，不写脏数据），按 code 左连 `securities`（name/board/list_date/is_st）、`limit_pool(date)`（status、consecutive_count）、`free_float`（按 `effective_date <= date` 取每 code 最新变更点的 `free_float_shares` 与 `total_shares`，分别乘当日 close 得自由流通市值与总市值）。另读取上一交易日 `limit_pool` 的 `limit_up` / `limit_down` 行，装配 `prev_limit_up`（是否在昨日涨停池）、`prev_limit_down`（是否在昨日跌停池，无行按否）与 `prev_consecutive_count`（涨停行 `consecutive_count`，为空则按缺失处理），供昨日涨停/昨日跌停/昨日首板条件在选股与回测中共用；带 `had_consecutive_board` / `had_limit_down` 条件时按请求窗口读取 `limit_pool` 历史区间并装配窗口事件（窗口覆盖不完整时未命中按缺失处理）。
- 旧版十项条件（仅作为 params→IR 的编译映射；IR 执行器按「策略 IR」章节的字段与操作符求值）：
  1. 振幅：`(high-low)/pre_close*100`，落入 `[amplitude_min, amplitude_max]`（含端点，边界为 null 不限）
  2. 排除 ST：`exclude_st` 且 securities.is_st 为真则剔除
  3. 排除次新：`exclude_new` 且 list_date 距今 < 60 天剔除；无 list_date 视为非次新
  4. 仅主板：`main_board_only` 且 board != 'main' 剔除
  5. 最高价高于昨收比例：`high > pre_close * high_over_preclose`
  6. 开盘非涨停：`open_not_limit` 且 open >= 涨停价（涨停价 = pre_close × 板别涨幅：主板 1.10 / 创业板·科创板 1.20 / 北交所 1.30，按分取整）剔除
  7. 自由流通市值区间：以亿元计（元 / 1e8），落入 `[free_float_mktcap_min, free_float_mktcap_max]`；缺 free_float 数据时若设了区间则剔除
  8. 连板数上限：`max_consecutive`，连板数 >= 该值剔除；缺 limit_pool 数据时连板数按 0
  9. 涨幅下限：`pct_chg > min_pct`
  10. 价格上限：`close <= max_price`
- 统计口径：total_picks = 通过全部条件的代码数；limit_up_count / failed_limit_count 为 picks 中命中 `limit_pool` 对应状态的数量。
- 判定明细（T-84）：对每只命中票输出每个 IR 条件的实际值与是否通过（缺输入记 missing），随快照保存到 `selection_picks.evidence`；同时按条件顺序计算累计漏斗并存 `selection_funnels`，页面展示「非ST 5386 只」这类逐条件剩余票数。
- 写库与幂等：按 (date, strategy_id) upsert 到 `strategy_metrics`，写 `source='auto'` 及 provenance；重复执行同参数结果为 update，不产生重复行；若目标行已是 `manual`，保留手工值并返回 `kept_manual`，同时把本次自动三列写入 auto_* 留痕（快照仍按引擎结果落库，`source=auto` 自动图表读取该留痕）。
- 炸板口径与历史补算：选股输入优先使用 `limit_pool` 的 `status='failed'` 行（含其连板数）；若当日 `limit_pool` 没有任何 `failed` 行（历史同花顺回退源只有涨停/跌停、东财炸板池只保留最近 30 个交易日），则用当日日线 OHLC 按相同涨停价口径补算：排除 ST、`high >= 涨停价`（按板块/ST/日期比率四舍五入到分）且 `close < 涨停价` 的票标为 `is_failed_limit`，供 picks 快照与 `failed_limit_count` / `seal_rate` / `break_rate` 统计使用；有上游 `failed` 行的日期仍以上游池为准，补算结果不写回 `limit_pool` 数据集。封板率按 `limit_up_count / (limit_up_count + failed_limit_count)` 计算（历史日期不再因缺少炸板池而恒为 100%）。
- POST /api/selection/run　［已实现·T-135］　body `{date, strategy_ids?}`；免费套餐日期早于策略追踪范围返回 403 `membership_required`（`feature:"tracking_history"`）；无 strategy_ids 时对全部启用策略计算。返回 `{date, results:[SelectionResult]}`；`SelectionResult` 含 date、strategy_id、strategy_name、status（computed / written / kept_manual）、total_picks、limit_up_count、failed_limit_count、funnel（条件累计计数）、picks、datasets（各数据集 schema_version / rows 版本快照）。错误：date 非法 400 `invalid_params`；`daily_bars` 缺失 422 `no_data`；无启用策略 422 `no_active_strategies`；数据源服务不可用 503 `datasource_unavailable`。
- POST /api/strategies/:id/auto　［已实现·T-135］　body `{date}`；对单个策略计算并写库，返回单个 `SelectionResult`；策略不存在 404。错误码同上；免费套餐日期早于策略追踪范围返回 403 `membership_required`（`feature:"tracking_history"`）。
- 已移除（T-116）：普通用户解析词条/未识别接口 `GET/POST /api/parse/lexicon`、`PUT /api/parse/lexicon/:id/enabled`、`DELETE /api/parse/lexicon/:id`、`GET /api/parse/unknowns`、`POST /api/parse/unknowns/status` 与前端 `/parse-lexicon` 页面/导航/`api/parse.ts` 均已删除；未识别管理改走 `/api/admin/parse/unknowns*`。
- POST /api/strategies/parse　［已实现·T-116/T-122］　body `{detail, date?}`（date 缺省最近交易日）；主应用调用 parser `POST /parse`（`record=false`，不写未识别统计）并校验 IR，再尝试试算该日，**不写策略表**；返回 `{detail, date, parser:"parser", grammar_version, ir, explanation:[可读条件], warnings:[未识别片段], preview:SelectionResult}`；`preview.total_picks` 为完整命中去重计数，`preview.picks` 最多返回前 50 只样本（T-141 预览体积保护）；解析结果始终返回，试算失败不使接口失败：`preview.status` 可为 `computed` / `no_data` / `unavailable` / `failed`，附带 `message` 且 `picks` 为空；全部未识别时返回空 IR 与 warnings，不报错；日期非法 400 `invalid_params`；parser 不可用/解析失败 503 `parser_unavailable`。
- POST /api/selection/preview　［已实现·T-82］　body `{date, ir}`；按 IR 计算该日命中票但**不写任何表**，返回 `SelectionResult`（status=computed）；用于表单预览命中数与名单。date 非法 400 `invalid_params`；IR 非法 400 `invalid_ir`；`daily_bars` 缺失 422 `no_data`；数据源不可用 503。

### 解析与条件体系（条件 schema、parser 服务与管理接口）［已实现·T-113/T-115/T-116/T-117］
协议：parser 服务内部 HTTP API 与 Go 主应用管理代理均使用标准错误体 `{error, code}`；parser admin API 只经主应用代理暴露，parser 本身不提供用户鉴权、不写用户 schema。

#### 主应用条件 schema
- GET /api/ir/schema　［已实现·T-113］　需登录；返回统一条件核心的全部字段元数据（含均线字段的 `window2` 与 `windows` 周期候选）：
  ```json
  {
    "version": 1,
    "fields": [
      {
        "id": "pct_chg",
        "label": "涨幅(%)",
        "value_type": "number",
        "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"],
        "domains": ["screening", "trade_trigger"],
        "known_at": "intraday",
        "window": false,
        "missing": "exclude",
        "explain": "当日涨幅"
      }
    ],
    "boards": [
      { "value": "main", "label": "主板" },
      { "value": "gem", "label": "创业板" },
      { "value": "star", "label": "科创板" },
      { "value": "bse", "label": "北交所" }
    ]
  }
  ```
  fields 覆盖选股与回测交易触发全部字段；`value_type` 为 `number|bool|board|enum`（`enum` 字段带 `options:[{value,label}]`）；`domains` 为 `screening`/`trade_trigger` 子集；`known_at` 为 `open|intraday|close`（`close` 仅可用于清仓/减仓规则）；`window=true` 时条件可带 `window`，`window2=true` 时还需 `window2`，`offset_support=true` 时窗口事件可带 `offset` 0/1，`windows` 给出可选周期列表（均线族为 5/10/20/60/120/250，缺省时按 1–250 交易日）；`missing` 为缺失值语义标识；可选 `help` 为参数口径说明，前端在条件字段旁显示问号/悬停提示（如实际换手率与行情换手率的口径差异）。前端选股编辑器只显示 `screening` 字段，回测规则编辑器只显示 `trade_trigger` 字段；带 `window`/`window2` 的字段渲染周期选择控件，字段选择栏保留最小宽度，均线等多控件条件在窄列自动换行不挤压字段名。

#### parser 服务（内部端口，`PARSER_URL` 缺省 `http://parser:8091`）
- GET /healthz　［已实现·T-115］　返回服务与数据库连通状态；数据库不可用返回 503。
- POST /parse　［已实现·T-115］　body `{text: string, record?: boolean}`，`record` 缺省 false；不接收用户词条；空 `text` 400 `invalid_params`。返回：
  ```json
  {
    "grammar_version": 1,
    "ir": { "version": 1, "logic": "and", "conditions": [] },
    "explanation": ["..."],
    "clauses": [
      {
        "raw": "首板",
        "normalized": "首板",
        "status": "unrecognized",
        "rule_id": null,
        "matched_text": "",
        "conditions": [],
        "reason": "no_template"
      }
    ],
    "warnings": ["未识别：首板"]
  }
  ```
  `clauses[]` 逐句列出；`status` 为 `recognized` / `unrecognized`；`recognized` 时给 `rule_id`、`matched_text`、`conditions`；`unrecognized` 时 `reason` 为 `no_template` 等。`record=true` 时对每个 `unrecognized` 片段 upsert `parse_unknowns`（count/first/last/version）并追加截断样本；`record=false` 不写未识别统计与样本。返回 IR 可能为空（全部未识别不报错）；无 active 语法版本 503。
- GET /guide　［已实现·T-115］　返回当前 active 语法版本的只读说明（供管理界面/帮助展示）：`{grammar_version, operator_words, units, synonyms, templates:[{id, category, priority, enabled, fields, examples}], examples}`；不返回内部实现细节。
- 管理接口（缓存/热加载由服务内部完成，发布或激活 active 版本后立即生效）：
  - GET  /admin/grammars?status=　［已实现·T-115］　版本摘要列表（id、version、status、note、created_at、published_at，按 version 倒序）。
  - POST /admin/grammars　［已实现·T-115］　body `{note?, definition?}`；省略 `definition` 时从 active 版本复制创建 draft；返回完整 draft（含 definition）。
  - GET  /admin/grammars/:id　［已实现·T-115］　返回完整版本（含 definition）；不存在 404。
  - PUT  /admin/grammars/:id　［已实现·T-115］　body `{definition, note?}`；仅 draft 可改，非 draft 409 `not_draft`；保存前做结构校验，非法 400 `invalid_grammar`。
  - DELETE /admin/grammars/:id　［已实现·T-117］　仅删除 draft 草稿；成功返回 `{deleted:true, id, version}`；不存在 404；active/archived 不可删除，409 `not_draft`。
  - POST /admin/grammars/:id/validate　［已实现·T-115］　body `{field_contract?}`（主应用代理会附上当前 `/api/ir/schema` 契约）；校验语法 JSON schema、字段/操作符引用、同优先级冲突、模板示例；返回 `{valid, errors:[...], warnings:[...]}`。
  - POST /admin/grammars/:id/test　［已实现·T-115］　body `{texts: string[], compare_active?: boolean}`；用指定版本解析样本（不写未识别统计），`compare_active=true` 时同时返回 active 版本结果；返回 `{results:[{text, grammar_version, ir, explanation, clauses, warnings, baseline?: {...}}], summary:{recognized_clauses, unrecognized_clauses, changed}}`。
  - POST /admin/grammars/:id/publish　［已实现·T-115］　body `{field_contract?}`（主应用代理会附上当前契约）；发布 draft → active，原 active 置 archived；未通过校验 400 `invalid_grammar`，非 draft 409；返回版本摘要并触发热加载。
  - POST /admin/grammars/:id/activate　［已实现·T-115］　将 archived 版本切换为 active 用于回滚，原 active 置 archived；否则 409；返回版本摘要并热加载（回滚前主应用代理按当前契约校验该版本字段引用，不合法则 400）。
  - GET  /admin/unknowns?limit=&status=&grammar_version=&q=　［已实现·T-115］　未识别列表按 count 倒序（默认 100，上限 500）；返回 `{items:[{normalized, fragment, count, first_seen, last_seen, first_grammar_version, last_grammar_version, status, resolved_version, sample_count}], total}`；`status=open|resolved|ignored` 可过滤。
  - GET  /admin/unknowns/:normalized/samples?limit=　［已实现·T-115］　返回该片段保留的截断样本（按 seen_at 倒序，默认 20，上限保留数）；`{normalized, fragment, samples:[{sample_text, grammar_version, seen_at}]}`。
  - POST /admin/unknowns/:normalized/status　［已实现·T-115］　body `{status: "open"|"ignored"|"resolved"}`；更新状态（人工忽略/重开）；非法 400。
  - POST /admin/unknowns/recheck　［已实现·T-115］　body `{grammar_id?, apply?: boolean}`；用指定版本（缺省 active）回放全部未解决/样本未识别片段；返回 `{grammar_version, checked, resolved:[normalized...], still_unrecognized:[normalized...]}`；`apply=true` 时把可识别片段状态置 `resolved` 并写 `resolved_version`（缺省 false 仅报告）。

#### 主应用与管理代理
- POST /api/strategies　［已实现·T-116/T-135］　创建策略：未提交 `ir` 时调用 parser `POST /parse`（`record=true`，记录未识别统计与样本），返回体附瞬态 `warnings`；显式提交 `ir` 时按统一条件核心校验后采用、不调用 parser；未识别不阻断保存；parser 不可用/解析失败 503 `parser_unavailable` 且不创建策略。免费/会员策略数量上限按 `membership_plans`；超出返回 403 `{error, code:"quota_exceeded", feature:"strategies", plan, limit, used}`；老数据不删除。
- PUT  /api/strategies/:id　［已实现·T-116］　正文变化且未提交不同 IR 时调用 parser `record=true`，返回 `warnings`；显式提交与库中不同的 IR 按统一条件核心校验后采用；正文与 IR 均未变化不调用 parser；解析失败/parser 不可用 503 `parser_unavailable`，原策略与历史修订保持不变。
- GET  /api/admin/parse/*　［已实现·T-116/T-117］　代理 parser 管理接口：`GET/POST /api/admin/parse/grammars`、`GET/PUT/DELETE /api/admin/parse/grammars/:id`、`POST /api/admin/parse/grammars/:id/{validate,test,publish,activate}`、`GET /api/admin/parse/unknowns`、`POST /api/admin/parse/unknowns/recheck`、`GET /api/admin/parse/unknowns/:normalized/samples`、`POST /api/admin/parse/unknowns/:normalized/status`。需登录且当前用户 `role=admin`（普通用户 403 `forbidden`）。代理在 validate/publish/activate 时用当前 `/api/ir/schema` 覆盖附加 `field_contract`；parser 不可用 503 `parser_unavailable`，其余状态码/错误体原样透传。
- GET  /api/admin/parse/corpus　［已实现·T-116］　需登录；聚合当前用户 schema 中非空策略正文与历史修订正文，返回 `{strategies:[{id,name,detail,is_active,updated_at}], revisions:[{strategy_id,strategy_name,revision_id,detail,note,changed_at}]}`，供维护管理界面批量回归/回放；不读写 parser。
- 前端页面 `/parse-admin`（解析维护，已实现·T-117/T-128）：维护者可视化界面，导航入口位于「数据」分组，页面数据全部来自 admin/主应用 API（管理员角色专属，普通用户后端 403），不在前端硬编码字段/模板清单；普通用户策略页不提供词条映射/启停/删除入口。
  - 维护指南：页面顶部（标签工具栏上方）提供默认收起的可折叠「维护指南：第一次维护从这里开始」教程卡（折叠时仅占一行，点击展开/收起），说明解析/未识别概念、5 步标准维护流程（找问题 → 创建草稿并映射 → 保存校验与测试/命中预览 → 批量回归与发布 → 重检/回滚）、同义词/字段别名/句式模板/草稿发布回滚四种动作的适用场景与注意事项；各编辑区与模板 pattern/emit 区提供内联说明。
  - 未识别工作台：按次数/最近出现/片段排序，支持搜索、状态（待处理 open / 已解决 resolved / 已忽略 ignored）与语法版本筛选；展示片段、归一化、次数、首末时间与语法版本、样本数；展开查看截断样本；支持标记忽略/重新打开、重检未识别（调用 parser recheck 并更新状态）、从样本创建草稿，以及快速创建草稿并添加同义词映射（从 active 复制，不改线上 active）。
  - 语法版本与草稿编辑：版本列表（draft/active/archived）与相对 active 的定义差异摘要（别名/同义词/模板/其他字段）；从 active 创建草稿；草稿可确认删除（仅删除未发布草稿，不影响生效版本；active/archived 只读不可删除）；可视化编辑字段别名（字段下拉来自 `/api/ir/schema`）、同义词、排除词、模板列表与排序、模板槽位（literal/field/gap/capture/op/exclude，含最小/最大间隔、非数字、捕获类型、操作符集合、可选）、emit 条件映射（字段、操作符或文本词规则、值/窗口/第二窗口/值转换、sort；捕获类型含 period 均线周期）、示例、优先级、启用状态；提供完整定义 JSON 查看、导入应用与导出；保存草稿并校验（代理附带当前字段契约）。
  - 测试与命中预览：选择版本/输入单句或从未识别样本填入文本，调用 parser admin test（不写统计）展示逐句识别/未识别、命中模板/原因、生成条件与解释；选择日期调用 `/api/selection/preview` 展示命中票数、涨停、炸板与前若干票名，日期默认取最新有数据交易日。
  - 批量回归与发布/回滚：汇总现有策略正文、历史修订正文与未识别样本（去重）调用 parser test `compare_active=true`，展示新识别片段/仍未知片段/行为变化；发布前展示回归报告并确认，发布后热加载生效且不改写历史策略 IR/回测结果；archived 版本可回滚激活，发布/回滚均无需重建主应用或重建镜像。

#### 失败与兼容
- parser 不可用时：策略查看/追踪/筛选/回测/历史运行全部正常；仅新增/修改正文、策略解析预览等需要解析的操作返回 503 `parser_unavailable`，不写半成品数据。
- 发布新语法版本不重编主应用、不重启业务服务；不自动改写历史 `strategy_revisions.ir`；回测使用已保存 IR 与交易规则，不受解析服务下线或语法版本变化影响。

### 策略回测（backtest）［已实现·T-88］
回测使用独立交易剧本，不复用手动/自动指标表。新建回测默认 `execution.signal_mode=next_day`：策略命中池按信号交易日收盘后数据求值、下一交易日才可用于执行；`minute_replay` 则按分钟数据逐分钟重放策略 IR，仅使用当前分钟及之前可见数据；买入/加仓/卖出由交易引擎按配置执行；主应用只读 `datasource` schema。
- 请求 body：`{strategy_id, revision_id?, from, to, config?}`。`revision_id` 省略取最新修订；`config` 省略使用默认打板模板。
- 信号时点（T-142）：`config.execution.signal_mode` 为 `next_day|minute_replay`，新建回测默认 `next_day`（旧运行记录保持原结果；显式非法值 400）。`next_day` 下，执行日 D 的建仓命中池来自上一交易日 S 的收盘后策略筛选结果（S 必须在本次回测日期范围内，因此 `from` 首个交易日无前置信号、不建仓），严禁把 T 日收盘命中池用于 T 日盘中；`minute_replay` 下，每个交易日逐分钟按分钟数据重放策略 IR：以昨日静态字段（证券属性/ST/上市天数/前收盘/前日涨停与连板/自由流通股本/均线快照/前日涨停池事件）叠加截至当前分钟的累计开高低收、成交量额、换手、涨停状态与滚动窗口事件求值，当前分钟首次满足时记录信号分钟；策略信号分钟之前不得成交；`minute_replay` 要求 `execution.level=minute|auto`（`daily` 400）。分钟缺失时跳过对应日/标的并记录告警，不静默回落日线、不使用当日收盘/全天高低量额/盘后涨停池等未来字段；跳过原因记 `minute_missing`。运行 `data_versions` 记录 `signal_mode`。
- 命中池解析（T-88/T-142）：`next_day` 在回测开始前对每个纳入回测的执行日解析其信号交易日（上一交易日）选定修订的命中池。若所选修订=策略最新修订且 IR 指纹与当前策略一致：读取该信号日快照，版本元数据一致的直接使用（含 0 命中空池），缺失或 `stale`（旧修订/旧 IR/未知版本）的日期自动走与追踪页「补齐历史」相同的 `RunAutoMetrics` 筛选链路补算并写回当前修订快照与漏斗；补齐进度写入 `current_step`（如「补齐历史筛选 YYYY-MM-DD (k/n)」），已有当前版本快照不重复计算；若筛选所需日线缺失则尝试通过数据源 `daily_bars` 采集补齐，仍失败时该信号日记明确告警并跳过对应下一交易日建仓，不伪造命中池。若所选修订不是最新修订（或 IR 与策略当前 IR 不一致）：不覆盖追踪页当前快照，而是按回测选定修订的 IR 通过 `ScreenForRevision` 逐日独立生成该次回测使用的命中池（仅内存缓存，不写 `selection_picks` / `selection_funnels`），并在摘要告警提示。`minute_replay` 不使用收盘后命中池快照，逐日逐分钟由共享条件核心（`EvaluateIR`）直接求值策略 IR。行情缺失与快照缺失分开处理：快照缺失自动补筛选；日线行情缺失先尝试补齐或告警，不把缺失日当有效 0 命中静默忽略。
- 默认剧本（配置 v2）：`rules` 为有序规则列表，按动作分四组——建仓（`open`）、加仓（`add`）、减仓（`reduce`）、清仓（`clear`）。组内按列表顺序首条命中即执行并停止该组；组间顺序为建仓 → 加仓 → 减仓 → 清仓；建仓只作用于未持仓票，清仓后跳过该票的减仓与加仓。默认模板：建仓 `at_limit_up=true`（打板），加仓 `holding_days=1 且 prev_sealed 且 at_limit_up`，清仓 `holding_days>=2 且 open_limit=false`（开盘）与 `holding_days>=2 且 sealed=false`（收盘）；按当前权益 33%、100 股整手；最多 3 个持仓 / 2 笔同票买入 / 持有 5 个交易日强制卖出。
- 价格求解（T-104/T-122/本次）：规则未指定 `at` 时按「盘中」求解——从规则触发条件的价格类条件反解候选价（`price`/`pct_chg`/`dist_to_up_pct`/`dist_to_down_pct`/`from_open_pct`/`limit_up`/`limit_down`，以及均线族 `close_vs_ma_pct`/`ma_compare_pct`/`ma_vs_prev_ma_pct` 的零值与显式阈值反解价（`ma_vs_prev_ma_pct`：`今日 MA=(BaseSum+P)/N`、阈值为 `f%` 时 `P=N×PrevMA×(1+f/100)-BaseSum`）、股价穿越均线的 `MA=价格` 边界、均线交叉的 `MA_短=MA_长` 边界），与当日 `[low,high]`、`[跌停价,涨停价]` 求交；建仓/加仓/减仓/清仓求解不再重复求值策略 IR（命中池已在筛选阶段决定）；`from_open_pct` 的反解价为 `开盘价 × (1 + 阈值/100)`；开盘价在候选内按开盘价成交，否则按距开盘最近的候选价（最先触碰的边界）。`at=open|close` 时只在该时点判断，成交价取开盘/收盘价（跌停规则见下）。分钟数据缺失回退日线时，建仓/加仓/减仓/清仓同样使用该求解价格成交（仍受当日高低价、涨跌停与一字板约束）。
- 减仓（T-104）：`fraction` 为可卖份额的比例（0,1]，按 lot FIFO 扣减成本；可卖份额受 T+1 限制；不足一手记 `reduce_too_small`。清仓卖出全部可卖份额，剩余当日买入份额保留并记 `t1_locked`。当减仓（含 `fraction=1`）或清仓将持仓全部卖出后，该票当日不再执行加仓、也不在当日重新建仓（跳过原因记 `sold_today`），避免对已移除持仓继续记账造成权益丢失。
- 涨跌停价（T-103）：`limitRatio(board, is_st, date)` —— 北交所 30%、创业板/科创板 20%、主板 ST 在 2026-07-06 前 5%、之后 10%、主板非 ST 10%；涨跌停价 = 前收 × (1 ± 比例) 四舍五入到分；前收 ≤ 0 不参与判定。成交与条件字段统一使用这组价格，不再用固定百分比近似。
- 成交假设（T-103/T-145）：`config.fill.mode` 为 `touch|probability|queue`（旧默认 `touch` 保留仅兼容旧配置/对照；新建未显式传 config 默认 `probability` 且 `fill_probability=1`，界面新建默认预填 `probability` 70%）。统一保留基础约束：一字涨停、开盘即涨停不成交，建仓与加仓均适用；卖出：开盘价高于跌停价按开盘价成交；收盘价等于跌停价但当日开过板（`high > 跌停价`）按跌停价成交；一字跌停不成交；T+1 按批次；停牌不成交。打板买入与加仓共用同一成交模型：
  - `touch`：触及涨停价即成交（旧口径，不抽样、不排队）。
  - `probability`：对触及涨停（及跌停卖出）的候选按 `fill_probability`（0..1，必填；0 永不成交，1 必成交）做确定性抽样；种子由 run id、交易日、代码、规则 id、动作、方向、分钟确定，同一 run 及数据可复现；未抽中不成交，跳过原因记 `board_unfilled`。
  - `queue`：保守涨停排队模型。涨停买入/加仓首次触板只进入排队不成交；分钟模式等待后续分钟出现「开板且收盘回封」（`low < 涨停价 且 close >= 涨停价`）才尝试成交；日线模式以当日收盘封住涨停（`close >= 涨停价`）近似开板回封，否则 `board_unfilled`。排队期间受 `queue_timeout_minutes`（默认 30；超过首次触板后的分钟数即撤单，原因 `queue_timeout`）、`queue_max_attempts`（默认 1；开板回封但换手率未达 `queue_min_turnover_pct` 时计入一次尝试，耗尽即撤单，原因 `queue_timeout`）、`queue_min_turnover_pct`（默认 0 不限；累计实际换手率/行情换手率低于下限不成交）、`queue_max_turnover_pct`（默认 0 不限；高于上限视为封板偏弱，原因 `board_unfilled`）约束；每次重新排队后仍受上述约束。`queue*` 字段仅 `queue` 模式生效。
- 条件字段（T-103/去重清理）：保留 `limit_price`（涨停价，旧配置 `limit_up` 归一化为它）、`limit_down`（跌停价）、`dist_to_up_pct`、`dist_to_down_pct`、`at_limit_up`、`at_limit_down`、`one_word_up`（旧配置 `one_word` 归一化为它）、`one_word_down`、`opened_after_seal`；不再保留重复的 `limit_up` 与 `one_word` 字段。买入/加仓仍只允许触发时点已知字段，`sealed`、`one_word_up`/`one_word_down`、`opened_after_seal` 属收盘后才确定的事实，只允许出现在清仓/减仓规则；退出规则可用 `sealed`，按日线开盘/收盘近似。
- 回测输入（T-103）：`SelectionBar` 增加 `amount`、`turnover`（来自 `daily_bars`；自由流通换手仍由 `free_float` 派生），供成交额/换手类条件使用。
- 执行字段（T-106/T-122/本次）：交易条件新增 `open_pct`、`high_pct`、`low_pct`、`amplitude`、`high_ratio`、`turnover`、`free_float_turnover`（实际换手率%，自由流通口径 `成交量 ÷ 自由流通股本 × 100`，不使用总股本/总市值口径；仅 `trade_trigger` 域、`known_at=intraday`、缺失按不满足处理；分钟撮合按截至触发时点的累计分钟成交量计算，`at=open` 取首分钟累计、`at=close` 取全部分钟累计，日线模式或缺少分钟数据回退日线时按当日全天成交量近似并在摘要告警；schema `help` 说明口径）、`amount`、`free_float_mktcap`、`from_open_pct`（距开盘涨幅%，计算 `(触达价 - 当日开盘价) / 当日开盘价 × 100`，有符号，开盘价为 0 视为缺失，仅 `trade_trigger` 域且 `known_at=intraday`），以及 `total_mktcap`（总市值亿元，随触发价按总股本重算，选股/回测双域）、均线族 `close_vs_ma_pct`、`ma_compare_pct`、`ma_vs_prev_ma_pct`、`price_cross_up_ma`、`price_cross_down_ma`、`ma_cross_up`、`ma_cross_down`（同时属于 `screening` 与 `trade_trigger`，`known_at=intraday`，均按当前触发价 `P` 动态计算，周期预设与缺失语义同选股，支持 `window`/`window2`；回测窗口规划同时收集策略 IR 与交易规则触发条件的窗口，提前加载前 N 日收盘数据/`limit_pool` 历史事件窗口）；单位统一为「涨幅/振幅/换手率 = %，成交额与自由流通市值 = 亿元，最高/昨收 = 倍数」，`dist_to_up_pct`/`dist_to_down_pct` 也按 % 展示，不再使用「点」。`amount`/`turnover` 缺失时条件不成立。
- 前日状态字段（本次）：交易条件新增统一枚举字段 `prev_day_status`（中文名「前日状态」，`enum`、操作符 `eq`/`neq`、仅 `trade_trigger` 域、`known_at=open`、缺失按不满足处理，T 日开盘前即可用于建仓/加仓/减仓/清仓规则），支持判断等于或不等于指定状态（如 `前日状态 ≠ 炸板`），用单个条件表达前一交易日（T-1）收盘状态，不再拆成多个布尔字段。可选值及判定口径（互斥，按顺序优先）：`one_word_up`（一字板/一字涨停：T-1 开盘价与最低价均不低于涨停价）、`one_word_down`（一字跌停：开盘价与最高价均不高于跌停价）、`limit_up`（涨停：T-1 收盘封住涨停价，兼容 `limit_pool` 涨停标记，非一字）、`limit_down`（跌停：T-1 收盘跌停价，非一字）、`failed_limit`（炸板：T-1 最高价触及涨停价但收盘未封住）、`normal`（正常/其他）。状态使用 T-1 当日板块/ST/日期对应的涨跌停价口径；回测规则引用 `prev_day_status` 时，引擎逐日加载 T-1 输入（首日预热上一交易日，后续复用上一交易日输入），T-1 无数据时条件按缺失不触发；原 `prev_sealed` 保留持仓前日封板语义。
- 前一日策略封板率（本次）：交易条件新增 `prev_strategy_seal_rate`（中文名「前一日策略封板率(%)」，`number`，操作符同数值字段，仅 `trade_trigger` 域、`known_at=open`、缺失按不满足处理）：按回测所选策略 IR 用与自动选股/自动指标相同口径计算前一交易日策略 picks 的 `涨停 / (涨停 + 炸板) × 100`（历史炸板含无 `failed` 行日期的日线补算），不读手动修正值、不受当前自动指标表是否已补齐影响；前一交易日无数据或无涨停/炸板样本视为缺失，条件不触发；回测首日预热加载 T-1 输入，后续复用前一日统计。
- 条件引擎：`{logic: and|or, conditions:[{field, op, value, window?, window2?, offset?}]}`，操作符 `eq/neq/gt/gte/lt/lte/in/between`；均线直接比较及零阈值均线/股价偏离条件在展示层显示为 `20日线 < 10日线`、`股价 < 10日均线`、`5日均线 < 昨日5日均线` 等直白关系，不再显示为相对百分比阈值。规则结构 `{id, action, at?, trigger, fraction?}`；`action` 为 `open|add|reduce|clear`，`at` 为 `open|close` 或省略（盘中），`fraction` 仅减仓使用。
- 撮合级别（T-106/本次）：`config.execution.level` 为 `daily|minute|auto`，缺省 `daily`（旧配置不变；界面默认 `auto`）。每日分钟数据只对当日命中池候选与持仓股按代码批量读取一次（`MinuteBarsForCodes`），查询同时带 `date` 与 `Asia/Shanghai` 当日 `ts` 半开区间以触发 TimescaleDB chunk 裁剪，不再对全市场逐票查询分钟线；`minute`/`auto` 有分钟数据时直接走逐分钟撮合，不再先用日线全天上下文预过滤条件；按时间顺序评估规则，`at=open` 只取第一分钟、`at=close` 只取最后一分钟。每分钟的交易上下文使用截至该分钟的可见数据：最高/最低/振幅/最高涨幅/触板等由当前分钟及之前分钟累计极值计算，换手率按 `累计分钟成交量 ÷ 当日流通股本` 折算，实际换手率按 `累计分钟成交量 ÷ 自由流通股本 × 100` 计算，成交额按分钟累计成交额（缺失时用分钟典型价×成交量估算）计算；`free_float_turnover`/`turnover`/`amount` 等字段不使用当日未来成交量。1 分钟 OHLC 近似：买单在分钟 `low >= 涨停价`（整分钟封死）时不可成交，分钟 `high >= 涨停价` 且 `low < 涨停价` 时允许在该分钟以涨停价尝试打板；卖单在分钟 `high <= 跌停价` 时不可成交，分钟 `low <= 跌停价` 且 `high > 跌停价` 时允许以跌停价尝试成交；`at=open` 开盘涨停/跌停不参与成交。成交价滑点按成交分钟当分钟最高/最低价封顶，不再按全天高低价。某只票当日无分钟数据时按 `config.data.minute_fallback` 处理（`forbid` 默认跳过该标的交易并记 `minute_missing`、不回落日线；`allow` 显式接受旧口径日线近似并告警）；订单 `reason` 为 `rule:<id>@daily` 或 `rule:<id>@minute`，可追溯该笔成交走的哪条路径；前端按运行配置把规则还原成可读文字（如「建仓：触及涨停价 = 是（分钟）」）。回测运行记录保存完整 `config`（规则、仓位、费用、撮合级别），详情页可展开「本次配置（可回溯）」查看；成交明细行可点击打开该股当日 K 线。`minute_replay` 模式强制分钟执行并禁用静默日线回退：缺分钟数据的标的跳过并记 `minute_missing`，摘要告警。
- 配置版本：`config.version=2`，`config.fill.mode` 合法值为 `touch|probability|queue`（缺省 `probability`，非法值 400）；`fill_probability` 范围 [0,1]，`queue_max_attempts` 范围 [1,100]，`queue_timeout_minutes` 范围 [0,1440]，`queue_min_turnover_pct`/`queue_max_turnover_pct` 范围 [0,100] 且下限不得大于上限；`risk_config` 与实时账户风控同一校验（比例 [0,1]、金额/次数非负、HH:MM 时间窗且结束不早于开始）。版本 1 的 `entry/add/exit` 在创建时迁移为 `rules`（`entry→open`、`add→add`、`exit→clear`，并给 entry/add 补 `at_limit_up=true` 以保持旧的打板语义），迁移后结果与 v1 一致；旧运行记录仍可读取。
- 日内风控（本次）：`config.intraday_guard` 可选 `{failed_board_stop, min_board_fills}`（默认 `false` / `1`，旧配置缺省关闭、结果不变；`min_board_fills` 规范化为 ≥1，非法 400）。开启后，当日成交价触及涨停价的打板成交（建仓与加仓均计数、同一只票多次加仓按笔累计）达到 `min_board_fills` 笔后，每次尝试后续 `open`/`add` 前检查当日已成交打板标的是否已有炸板：分钟模式看成交分钟之后的分钟 `low < 涨停价`，日线/回退模式看 `close < 涨停价`（成交时已封住且后续未破板不算）；一旦炸板则当日后续建仓/加仓全部跳过并在跳过原因记 `day_broken_board`（页面显示「当日炸板熔断」），`reduce`/`clear` 仍允许执行。`min_board_fills=1` 表示第一笔打板炸板即停止后续买入；`N>1` 允许前 N 笔打板成交后再启用检查。
- 数据完整性（T-143）：T、T+1、T+2 三个交易日每天至少 100 行 `daily_bars`（与筛选历史就绪门槛一致），且 T-1 的 `limit_pool` 为 success（默认要求）时纳入可建仓交易日；开始日期前需预留给策略窗口使用的历史数据。
  - `config.data.completeness_ratio`（默认 0.9）为覆盖告警阈值：自身 `daily_bars` 行数低于 `ceil(活跃证券数 × 阈值)` 的交易日计入 `low_coverage_days` 并写入告警，仍按告警口径参与或跳过由最低覆盖决定。
  - `config.data.min_coverage_ratio`（默认 0，范围 [0,1]）为硬性最低覆盖比例：大于 0 时自身行数低于 `ceil(活跃证券数 × 最低覆盖)` 的交易日整日跳过（`data_skipped_reasons.low_coverage`）；自身行数低于 100 的交易日整日跳过（`data_skipped_reasons.daily_bars_insufficient`）；跳过日不参与建仓/持仓交易/信号筛选（`next_day` 信号日被跳过时对应执行日池为空并告警），记录跳过原因与数量。0 表示只告警不跳过。不得把不完整窗口当完整。
  - `config.data.minute_fallback` 为 `forbid|allow`（默认 `forbid`）：`execution.level=minute|auto` 或 `signal_mode=minute_replay` 且缺少分钟数据时，`forbid` 跳过相关缺分钟标的的交易并记录 `minute_missing`（不回落日线，`minute_replay` 始终严格）；`allow` 显式接受旧口径日线近似并计为回退日。回退与跳过按交易日分别计入摘要。
  - 摘要新增 `participating_days`（实际参与处理的交易日）、`skipped_days`（因覆盖/无日线跳过的交易日）、`low_coverage_days`、`minute_missing_fallback_days`、`minute_missing_skipped_days`、`data_skipped_reasons`（原因 -> 天数）；告警同步说明阈值、跳过原因、分钟缺失回退/跳过天数。
- 费用（T-105/T-144）：佣金（默认 0.00025，最低 5 元）、过户费（0.00001，双边）、印花税（0.0005，卖出）；`fees.slippage` 为成交价基础滑点比例（0.001 = 0.1%，范围 [0,1]），`fees.impact_coef`（默认 0，范围 [0,1]）为成交量冲击成本系数。每笔成交总滑点 = `slippage + impact_coef × min(1, 成交股数 ÷ 该成交时点成交量)`，买入价 ×(1+总滑点)、卖出价 ×(1−总滑点)，并分别以成交分钟/当日最高最低价、涨停/跌停价封顶；费用按每笔成交金额独立计入（部分成交逐笔收费，最低佣金也逐笔判断）。
- 成交容量与部分成交（T-144）：`config.execution.max_volume_participation_pct`（默认 0 不限，范围 [0,1]）限制单笔在成交时点（分钟模式的该分钟、日线模式的当日）最多成交该时点成交量的比例；`max_order_amount`（元，0 不限）与 `max_order_shares`（股，0 不限）限制单笔订单总规模；限额均按整手向下取整（若原计划本身不超过限制则保留原股数）。`partial_fill_mode` 为 `allow|retry|cancel`（默认 `allow`）：`allow` 在限额内部分成交并记录未成交；`cancel` 不能按计划全量成交时整单撤销（跳过原因记限额原因且不计成交）；`retry` 在分钟模式下先成交当前分钟可用量，剩余按同一限价在后续分钟逐分钟检查触价与分钟成交量上限继续成交（每笔切片独立计费/记账），日线模式无后续分钟时等同 `allow`。`retry` 的限价买入在涨停价时仅当后续分钟最低价低于涨停价（开板）才可继续，限价卖出在跌停价时仅当后续分钟最高价高于跌停价才可继续。买入切片合计只增加一次持仓笔数，卖出切片按 FIFO 逐笔扣减，仅全部卖完才计为清仓。
- 账户级风控（T-146）：`config.risk_config` 复用实时 `LiveRiskConfig` 语义（字段与默认 0/空=不额外限制同实时账本）：`max_total_pct`（总仓上限）、`max_position_pct`（单票上限）、`max_positions`（最大持仓数）、`min_cash_reserve_pct`（最低现金保留）、`daily_max_buy_amount`（每日最大买入金额）、`daily_max_buy_count`（每日最大买入笔数）、`daily_max_loss`（每日最大亏损，按当日已实现盈亏计）、`max_consecutive_losses`（最大连续亏损次数，按最近卖出已实现盈亏连续为负计）、`max_order_amount`/`max_order_shares`（单笔最大金额/股数）、`price_deviation_pct`（成交价相对当前参考价偏离上限%）、`no_open_before`/`no_open_after`（开仓时间窗 HH:MM，仅限制新开仓/加仓；日线模式按 09:30 判定，分钟/分钟重放按成交分钟判定）。账户风控与共享 `internal/trade` 的 `Engine.ApplyBuyRisk` 共用同一实现（实时 `adjustBuyPlan` 也调用它）；回测在策略仓位/费用算出后再按账户风控裁剪股数或跳过：拒绝原因写入 `daily.skips` 与 `summary.skipped`（`max_total`/`max_position`/`max_positions`/`min_cash_reserve`/`daily_max_buy_amount`/`daily_max_buy_count`/`daily_max_loss`/`consecutive_losses`/`strategy_capital`/`capacity`/`price_deviation`/`outside_entry_window`/`no_cash` 等）；当日买入金额/笔数和已实现盈亏每日重置，连续亏损跨日累计并在盈利/盈亏为 0 的卖出后清零；同一交易日先执行已有持仓的减仓/清仓（更新已实现盈亏与连续亏损）再执行建仓候选，候选依次即时更新现金与风控状态。`0`/空表示不额外限制。
- 仓位管理、止损止盈与移动止损（T-147）：`config.position_risk` 为回测与实时共用的 `PositionRiskConfig`（0 关闭）：
  - 仓位计算：`risk_per_trade_pct`（单笔风险比例）+ 止损距离决定总仓位：`最大持仓股数 = floor(权益 × risk_per_trade_pct ÷ 每股止损距离 ÷ lot) × lot`；止损距离优先 `bar.ATR × atr_stop_multiplier`（ATR 来自上一交易日向前 `atr_period` 个完整交易日的平均真实波幅，按价格绝对额），否则 `价格 × stop_loss_pct`；加仓按「已有持仓 + 本次加仓」总风险受限；缺少止损距离记 `missing_stop_distance`。`volatility_target_pct` 为波动率目标仓位：`权重 = min(1, volatility_target_pct ÷ (ATR ÷ 价格))`，按权益×权重限制总仓位（缺少 ATR 记 `missing_atr`）；两项同时配置取更紧者。新开仓与加仓均在交易策略仓位/费用后先经过共享 `Engine.CapBuySharesByRisk`，再进入账户级风控裁剪；不足一手记 `risk_per_trade_cap`/`volatility_target_cap`。
  - 退出规则与优先级（高于交易剧本规则；均由共享 `Engine.RiskExit` 判定）：① 跳空/开盘固定止损（`stop_loss`，开盘价 ≤ 止损价按开盘价，跌停锁死不可卖时不出）→ ② 跳空/开盘固定止盈（`take_profit`，开盘价 ≥ 止盈价按开盘价）→ ③ 盘中固定止损（最低价 ≤ 止损价按止损价，受跌停/最低价约束）→ ④ 盘中固定止盈（最高价 ≥ 止盈价按止盈价，不高于涨停价）→ ⑤ 移动止损/回撤止损（`trailing_stop`：峰值价从建仓/加仓价与历史最高价维护；`trailing_activation_pct>0` 时仅当峰值相对持仓均价盈利达到激活比例后生效；回撤价 = 峰值价 × (1 - trailing_stop_pct)，开盘跳空按开盘价，盘中按回撤价）→ ⑥ 时间止损（`time_stop`：持有交易日 ≥ `time_stop_days` 时按开盘价，开盘跌停不可卖则按收盘价可成交价）。固定止损/止盈用持仓均价（含费用）；`take_profit_pct` 与 `stop_loss_pct` 均按均价比例。T+1 口径：所有风控退出仅卖 `AvailableShares(date)`（买入日早于当日），当日买入批次锁定不可卖，因此新建仓当日不会触发止损/止盈/时间止损；分批卖出逐笔计费/更新已实现盈亏。`drawdown_stop_pct` 为账户回撤止损：当日开盘权益相对历史峰值回撤达到阈值时，按开盘价强平可卖持仓（`drawdown_stop`；开盘跌停不可卖则保留），并停止当日新开仓（记 `drawdown_stop`）。
  - 与实时共用：实时扫描读取持仓 `peak_price/entry_atr` 并在每轮更新峰值，同样调用 `Engine.RiskExit` 生成风控退出执行单；挂单/加仓经 `Engine.CapBuySharesByRisk` 裁剪；实时 `entry_atr` 缺失时按当日可用 ATR 补齐（人工实际成交回执本身不带 ATR，因此实时首轮以配置 ATR 周期重算并补齐）。风控退出原因写入 `backtest_orders.reason` 与 `summary.risk_exit_reasons`（计数），并被前端中文展示。
- 基准与绩效指标（T-148）：`config.benchmark` 为 `hs300`（默认沪深300）/`zz500`（中证500）/`zz1000`（中证1000）/`equal_weight`（全市场当日平均涨幅等权）/`none`（不比较），非法 400。回测结束按 `backtest_daily` 日期对齐基准日收益（指数取 `datasource.index_daily_bars.pct_chg`，缺失用 close/pre_close；等权市场取当日 `daily_bars.pct_chg` 均值），生成归一化基准权益/累计收益/超额收益并写入每日行；基准缺失日按 0 收益处理并告警，加载失败不阻塞回测但告警。
  - 摘要新增：`benchmark_name`、`benchmark_return`、`benchmark_annualized_return`、`excess_return = total_return - benchmark_return`（均小数）、`annualized_excess_return`、`beta`（日收益协方差 ÷ 基准日收益方差，基准不可用时 0）、`alpha`（年化 Jensen Alpha = (日均策略收益 - beta×日均基准收益)×250，无风险利率按 0）、`sharpe_ratio`（日均收益 ÷ 样本日标准差 × √250）、`sortino_ratio`（日均收益 ÷ 下行偏差 × √250，无下行时 0）、`calmar_ratio`（年化收益 ÷ 最大回撤）、`max_drawdown_days`（最长水下交易日数，权益不低于前高即重置）、`monthly_returns` / `yearly_returns`（`[{period, return}]`，周期末权益相对上周期末/初始资金复利，小数）、`turnover_rate`（年化换手 = 成交金额合计（买+卖）÷ 日均权益 ÷ 年数，年数=交易日/250）、`cash_utilization_pct`（日均 `market_value ÷ equity × 100`）、费用拖累沿用 `fee_drag_pct`；样本信息 `sample_sufficient`（交易数 ≥30）、`sample_note`（不足提示）、`avg_return_ci95_low/high`（单笔交易收益均值 ±1.96×样本标准差/√n，百分比；n<2 取均值）。旧运行记录缺失字段保持读取兼容。
- 压力测试变体（T-149）：`POST /api/backtests/:id/variants` 在成功的基准运行上生成独立子运行（不覆盖基准的配置/汇总/订单/每日数据，共享同一策略与区间、记录 `parent_run_id=基准 id`、`variant_kind`）；不传 `kinds` 默认生成全部 4 种，可按数组显式选择：`fees_x2`（佣金率、最低佣金、印花税、过户费率 ×2，滑点不变）、`slippage_x2`（`fees.slippage` 与 `fees.impact_coef` ×2，封顶 1）、`delay_1d`（`execution.signal_delay_days` +1；`next_day` 下信号日再前移一个交易日，`from` 起始区间内无法满足前置信号的日期不建仓；`minute_replay` 基准转换为 `next_day` 且不额外叠加延迟）、`probability_discount`（强制 `fill.mode=probability`，概率取基准概率（`touch`/`queue` 基准按 1）的 0.5 倍）。子运行按创建顺序后台串行执行，`POST` 返回 202 `{items:[BacktestRun]}`；基准运行须为 `success`，已有活动回测返回 409 `backtest_in_progress`，非法变体/非成功基准 400 `invalid_params`，不存在 404；`GET /api/backtests/:id/variants` 返回该基准的全部子运行（按 id 升序）。运行列表/详情返回 `parent_run_id`、`variant_kind`；前端列表标注变体标签与基准编号，基准运行详情提供「生成压力变体」，变体详情展示基准与变体的总收益/年化/最大回撤/胜率/盈亏比/交易数/夏普/基准收益/超额收益/未成交股数/费用拖累对照及差异。
- `execution.signal_delay_days`（T-149）：`next_day` 模式下额外延迟的信号交易日数（默认 0，范围 0..10；`minute_replay` 不支持非 0，非法 400）；执行日 D 的命中池取 `nthTradingDayBack(D, delay+1)` 收盘信号，延迟后信号日早于回测起始日的执行日不建仓；`POST /api/backtests` 配置可选，旧配置缺省 0。
- 样本外滚动验证（T-150）：`POST /api/backtests/:id/walk-forward` 在成功且非滚动验证的基准运行上创建独立子运行（不覆盖基准配置/结果/订单/每日曲线，继承策略、修订、区间与 IR，`parent_run_id=基准 id`、`variant_kind="walk_forward"`、后台串行执行）。body `{train_days, test_days, step_days?, objective?, candidates?}`：`train_days`/`test_days` 必须 ≥1；`step_days` 缺省等于 `test_days` 且必须 ≥ `test_days`（保证样本外测试窗口不重叠）；`objective` 为 `total_return`（默认）/`sharpe_ratio`/`calmar_ratio`；`candidates` 可传 0～20 个完整 `BacktestConfig`（不得嵌套 `walk_forward`，回测基准强制 `none`），缺省时自动沿基准配置首个已启用的风险/仓位轴（优先级 `stop_loss_pct`→`take_profit_pct`→`risk_per_trade_pct`→`volatility_target_pct`→`equity_pct`）生成 ×0.5/×1.0/×1.5 三档候选（钳制到 `[0.001,1]` 并校验）。按区间交易日切分滚动窗口：第 i 窗从 `start=(i-1)×step_days` 开始，训练区间 `[dates[start], dates[start+train_days-1]]`，测试区间紧随其后 `[dates[start+train_days], dates[start+train_days+test_days-1]]`；区间不足 `train_days+test_days` 个交易日返回 400。每个训练窗口仅用该训练区间顺序执行各候选并按目标值选出最优参数，随后只用选中的参数在从未参与参数选择的测试区间执行一次，验证结果不回写参数选择；临时训练/测试运行标记 `walk_forward_internal` 且执行后删除、不出现在运行列表。结果写入 `summary.walk_forward`：`out_of_sample=true`、滚动参数与每窗候选训练得分、每窗 `best_candidate`/训练收益/夏普/卡玛、`test_is_out_of_sample=true`、测试收益/最大回撤/夏普/交易数/胜负/胜率；汇总字段 `oos_compounded_return=Π(1+每窗测试收益)-1`、`oos_average_window_return`、`oos_return_std_dev`（样本标准差）、`oos_max_drawdown` 与 `oos_sharpe_ratio`（按窗口顺序拼接测试日收益/权益计算）、`oos_positive_windows`/`oos_window_count`/`oos_positive_rate`、`oos_worst_window_return`/`oos_best_window_return`、`unstable`（窗口数<2 或正收益窗口占比<0.6 或样本外累计收益≤0）与 `stability_note`；子运行汇总把样本外累计收益映射为 `total_return/final_equity`（年化按 `windows×test_days` 折算 250 交易日），聚合测试窗口交易数/胜负/胜率/未成交/费用/滑点，样本不足（<30 笔）沿用 `sample_sufficient=false` 与 `sample_note`，不稳定/完成说明写入 `warnings`；子窗口回测基准强制 `none`。`POST /api/backtests` 的 `config.walk_forward` 不接受（400，须走滚动验证接口）；`POST /api/backtests/:id/walk-forward` 返回 202 与子运行；基准必须存在且 `status=success`，已有活动运行 409 `backtest_in_progress`，非法配置/非成功或滚动验证基准/区间不足 400 `invalid_params`，基准不存在 404。旧运行记录缺少 `walk_forward` 保持兼容。
- 复权与历史 as-of 口径（T-151）：`config.adjust` 为复权模式：`qfq`（前复权，默认）/`hfq`（后复权）/`none`（不复权），非法 400；旧运行记录未记录该字段保持原结果读取、不重算。回测读取 `datasource.corporate_actions` 事件并按 `date<=运行结束日` 加载，结合事件前一交易日原始收盘价计算事件比率 `r=(prev_close-cash_dividend)/(prev_close×(1+bonus_shares+transfer_shares))`；前收盘缺失、比率≤0 或参数非法的事件跳过，不伪造事件。前复权以运行结束日 `to` 为锚点：日期 d 的价格因子为 `∏_{d<除权日≤to} r`（除权日当天自身不乘该事件）；后复权：日期 d 的价格因子为 `∏_{除权日≤d} 1/r`（历史事件全部累计）；`none` 恒为 1。复权因子同时作用于当日开高低收/昨收、区间最高最低与区间昨收（`WindowAggregates`）、均线基础与昨日均线（`MASnapshots`）、ATR（周期内无事件按当日因子缩放，有事件按复权 OHLC 重算）、分钟线/逐分钟重放 OHLC（当日因子），因此交易成交价、持仓市值、权益曲线与收益均按所选口径计算；筛选命中池在复权模式下按复权输入重算策略 IR（不复用未复权快照、不写跟踪快照）。`daily_bars` 保持原始不复权价；`data_versions` 记录 `adjust`。历史样本口径：选股/回测逐日输入按 `securities_memberships` 的 as-of 区间取当日股票池与历史名称/板块/ST，并过滤掉不在当日池内的日线代码（退市/移出样本保留到区间结束日，之后不再进入输入）；日线覆盖分母也按当日 as-of 股票池计算；停牌/缺失日线不补造价格与成交，持仓缺价沿用上一有效价且不产生交易。前端新增「复权口径」选择（默认前复权），运行详情「本次配置」展示所选复权口径。
- 资金与仓位（T-105）：初始资金默认 1,000,000。每笔建仓/加仓可用规则自带 `size`（`{type:"pct"|"amount", value}`，pct 相对当前权益、amount 为固定金额）；未配置时用 `size.default_position_pct`，再缺省回退 `size.equity_pct`。买入前依次受限于：单票市值 ≤ 权益 × `max_position_pct`、总持仓市值 ≤ 权益 × `max_total_pct`、可用现金；股数向下取整到 `lot`，不足一手不成交并记 `no_cash`/`max_position`/`max_total`。`allow_add_on_entry_day` 控制建仓当天是否允许加仓（默认 false）。减仓/清仓卖出可卖份额，T+1 约束不变。
- 候选顺序：同一天只遍历当日策略命中池中未持仓的候选，并使用建仓规则选出的信号在池内随机打乱（先按代码排序后随机，随机种子由 run id 与日期确定，同一运行可复现、不同运行独立抽取），依次尝试直到现金/最大持仓约束；非命中池股票不会进入建仓候选，也不会触发分钟数据查询；不再按连板数、开盘涨幅或代码排序。
- 结果：`summary` 含初始/期末权益、总收益、年化、最大回撤、交易数、胜负、胜率、平均/中位收益、盈亏比、平均持有天数、信号/买入/加仓/卖出数、T+1/T+2 封板延续计数、跳过原因，数据完整性字段 `participating_days`、`skipped_days`、`low_coverage_days`、`minute_missing_fallback_days`、`minute_missing_skipped_days`、`data_skipped_reasons`，以及容量/成本字段 `unfilled_shares`（未成交股数）、`unfilled_orders`（存在未成交的逻辑订单数）、`slippage_cost`（滑点成本合计）、`total_fee`（费用合计）、`fee_drag_pct`（费用拖累=总费用÷初始资金×100）、`risk_exit_reasons`（风控退出原因计数：`stop_loss`/`take_profit`/`trailing_stop`/`time_stop`/`drawdown_stop`）；`backtest_daily` 为逐日权益/回撤，`backtest_orders` 为成交明细。
- 前端 `/backtest`：左侧配置候选策略/修订/区间/资金/费用与四组买卖条件（建仓/加仓/减仓/清仓，组内可排序），并提供复权口径（前复权默认/后复权/不复权）与业绩基准（沪深300/中证500/中证1000/等权市场/不比较）与信号时点（`next_day` 收盘次日执行/`minute_replay` 分钟逐分钟重放；`minute_replay` 校验撮合级别）、完整度告警阈值、最低覆盖比例（低于则跳过交易日）、分钟缺失处理（`forbid` 跳过/`allow` 回退日线）、成交量参与率上限、单笔最大金额/股数、部分成交处理（`allow`/`retry`/`cancel`）、冲击成本系数、打板成交模型（`probability` 成交概率 / `queue` 排队尝试次数、超时、换手率上下限 / `touch` 旧口径）、账户级风控（与实时共用 `LiveRiskConfig`：总仓/单票/持仓数/最低现金、每日买入额与笔数、每日亏损、连续亏损、单笔金额/股数、价格偏离、开仓时间窗）、仓位与止损止盈（单笔风险比例、固定止损/止盈、移动止损与激活、ATR 周期/倍数、波动率目标、时间止损、账户回撤止损，与实时共用共享引擎）、「日内风控：打板炸板熔断」开关与允许打板成交笔数 N 配置；运行列表支持显示压力变体标签与基准编号，成功基准运行详情提供「生成压力变体」与「滚动验证」按钮（弹窗配置训练/测试/步长交易日与选择目标，校验步长为正、步长≥测试窗口），变体详情展示与基准的指标对照/差异卡片，滚动验证详情展示样本外/稳定或不稳定标识、样本外收益/回撤/夏普/正收益窗口/标准差指标、逐窗训练与测试区间及选中参数/收益/回撤/夏普/交易数/胜率表、可展开各窗候选训练得分；规则编辑器字段、操作符、值控件、板块与收盘时点限制由 `GET /api/ir/schema` 动态生成（含「前日状态」「前一日策略封板率(%)」）；右侧自上而下为运行信息与汇总（含「本次配置（可回溯）」展示复权口径、业绩基准、信号时点、分钟缺失与覆盖配置、容量与部分成交配置及买卖统计，数据完整性摘要「参与/跳过/低覆盖/分钟缺失跳过与回退」和跳过原因，容量成本摘要「未成交单数/股数、滑点成本、费用合计、费用拖累」，以及基准收益/超额收益/Alpha/Beta/夏普/索提诺/卡玛/最大回撤持续/年化换手/现金利用率/费用拖累与交易样本置信信息、可展开的月度/年度收益；收益率曲线叠加归一化基准虚线，资金曲线可叠加基准权益；成交明细对部分成交显示未成交股数与原因）、收益曲线、成交明细与跳过原因；收益曲线卡片可在「收益率」（相对初始资金的累计收益率，默认）与「资金」（权益金额）之间切换，保留入场动画，只展示所选运行 `from~to` 区间内的交易日（标题显示起止日期与交易日数，tooltip 显示完整日期）；切换运行记录时先清空上一条记录的结果并忽略过期响应，避免上一条曲线残留。左侧配置列禁止横向溢出，规则行在窄宽度下换行。桌面端页面固定、右侧整列与成交表各自滚动，成交明细卡片给固定约 420px 高的可视区域（表头吸顶、内部滚动），不再被上方卡片挤扁；手机端提供「配置与记录 / 回测结果」标签切换，配置字段/规则折叠展示，收益曲线与成交卡片列表可自然滚动。顶部固定标注「回测 · 模拟」。
- 成交明细与 K 线（T-106/本次）：成交行可点击打开该股当日个股详情（含日 K）；明细表展示成交分钟与实际换手率（本次新增，供核对分钟累计换手是否满足条件；日线/回退路径分别显示空与全天近似并带说明提示，旧记录显示 `—`）；详情 K 线支持悬停读数（开盘/最高/最低/收盘/涨跌幅/成交量/成交额/涨停跌停状态），涨停、跌停、炸板分别用金/蓝/紫标记（普通涨跌仍为红绿）；从回测打开时按该股在该次运行的成交标注 `B`（买入）、`S`（卖出）、`T`（同日买卖）。
- 运行记录星标（本次）：`backtest_runs.starred` 持久化收藏状态，运行记录列表按 `starred DESC, id DESC` 排序（收藏置顶）；列表每条记录与详情头部提供星标切换（收藏/取消收藏），调用 `POST /api/backtests/:id/star` 后同时更新列表与当前详情。
- POST /api/backtests　［已实现·T-88/T-135］　创建并异步执行，返回 202 与 run；strategy_id 必填、revision 必须属于策略、日期/区间/config 非法 400；已有活动回测 409 `backtest_in_progress`；策略不存在 404。免费套餐单次区间超过 30 个交易日返回 403 `membership_required`（`feature:"backtest_range", limit:30, required_plan:"pro"`）；每自然月（北京时间）创建数超过套餐上限返回 403 `quota_exceeded`（`feature:"backtests_monthly", limit, used`），状态 `failed` / `cancelled` 的运行不占月度次数。
- POST /api/backtests/:id/variants　［已实现·T-149］　需登录；body `{kinds?: ["fees_x2","slippage_x2","delay_1d","probability_discount"]}`（缺省全部）；基准运行必须存在且 `status=success`；返回 202 `{items:[BacktestRun]}`，生成独立子运行（`parent_run_id`、`variant_kind`）并后台串行执行；已有活动运行 409 `backtest_in_progress`，非法参数 400 `invalid_params`，基准不存在 404。
- GET /api/backtests/:id/variants　［已实现·T-149/T-150］　需登录；返回 `{items:[BacktestRun]}`（该基准的全部子运行：压力变体与滚动验证，按 id 升序，不含内部临时运行）；基准不存在 404。
- POST /api/backtests/:id/walk-forward　［已实现·T-150］　需登录；body `WalkForwardConfig`（见回测规则 T-150）；基准运行必须存在且 `status=success`、非 `walk_forward`，区间至少容纳一个 `train_days+test_days` 窗口；返回 202 与子运行（`parent_run_id`、`variant_kind="walk_forward"`），后台按窗口串行执行；已有活动运行 409 `backtest_in_progress`，非法参数/非成功基准/区间不足 400 `invalid_params`，基准不存在 404。
- GET /api/backtests?limit=　［已实现·T-88/本次］　最近运行记录（默认 50，上限 200，收藏优先 `starred DESC, id DESC`）；每项含 `starred`。
- GET /api/backtests/:id　［已实现·T-88］　运行状态、配置、IR、汇总、数据版本；不存在 404。
- GET /api/backtests/:id/orders　［已实现·T-88/T-144］　成交明细（日期、代码、名称、side、tranche、价格、股数、金额、费用、盈亏、盈亏率 `pnl_rate`、成交分钟 `minute`、成交时点实际换手率 `free_float_turnover`、计划股数 `planned_shares`、未成交股数 `unfilled_shares`、未成交原因 `unfilled_reason`、滑点成本 `slippage_cost`、原因）。`pnl_rate` 仅在清仓/整票完整卖出成交行返回，为整票自首次建仓至清仓的累计收益率%（累计已实现盈亏 ÷ 累计买入及加仓成本 ×100，含买卖费用，与汇总单笔交易收益率同口径）；部分减仓/买入/加仓行不返回。`minute`/`free_float_turnover` 为新成交审计字段：分钟路径记录触发分钟与该分钟累计实际换手率（自由流通口径），日线/回退路径 `minute` 为空、`free_float_turnover` 为全天近似，旧记录两字段为空不返回；读取旧回测成交记录时按同一代码的成交流重放累计成本与已实现盈亏计算，无需迁移数据库。
- GET /api/backtests/:id/daily　［已实现·T-88］　逐日权益、现金、市值、持仓数、信号/买卖数、回撤、跳过原因。
- POST /api/backtests/:id/cancel　［已实现·T-88］　取消 pending/running；保留部分结果；已结束返回 400。
- POST /api/backtests/:id/star　［已实现·本次］　切换运行记录星标，body `{starred: boolean}`；返回更新后的完整 run；run 不存在 404，body 缺少 starred 或非法 400 `invalid_params`。星标不改变运行状态或结果，列表按收藏优先排序。
- DELETE /api/backtests/:id　［已实现·T-88］　删除 run 及其 orders/daily；不存在 404。

### 策略筛选历史回填（screening jobs，T-99/T-130）［已实现］
按交易日区间逐日运行现有筛选引擎（`RunAutoMetrics`），把当前用户 `selection_picks` 快照历史补齐；接口读写当前请求用户的 schema，后台单 worker 遍历活跃用户 schema 依次处理各自队列，单用户失败记录日志并继续其余用户；可续跑、可在日期边界取消。补齐只计算当前修订快照缺失或 `stale` 的日期，已有当前版本快照（含 0 命中日）跳过并在 `skipped_detail` 记「快照已是最新版本」，不重复计算。
- `screening_jobs`（用户 schema）：`id / trigger / status(pending|running|success|partial|failed|cancelled) / from_date / to_date / strategy_ids(JSON) / total_days / done_days / skipped_days / failed_days / current_day / skipped_detail(JSON) / error / created_at / started_at / finished_at / updated_at`
- 规则：只处理「数据齐全」的交易日（按契约判定），不齐的日子跳过并记 `skipped_detail`（如 `2026-12-08: data incomplete (daily_bars)`）；不伪造快照。缺失或旧版本快照按当前策略修订重算覆盖该日快照及版本元数据，幂等；已有当前版本快照（含 0 命中日）跳过。同一时刻只允许一个 pending/running 作业；重启把遗留 running 复位为 pending 并从 `done_days` 继续。
- 自愈：进程启动时按活跃用户 schema 检查最近 3 个交易日，任一启用策略缺少当前修订快照（含版本过期）且数据齐全则补算一次；每日会话成功后的当日筛选按活跃用户逐一执行。
- API：`POST /api/screening/jobs {from,to,strategy_ids?}`（202；区间无交易日/非法 400，已有作业 409 `screening_in_progress`；免费套餐 `from` 早于策略追踪范围返回 403 `membership_required`，`feature:"tracking_history"`）、`GET /api/screening/jobs?limit=`、`GET /api/screening/jobs/:id`、`POST /api/screening/jobs/:id/cancel`

### 定时调度（schedule）［已实现］
盘后对交易日执行「采集 + 选股」全流程，并记录每次执行。每个交易日是一个采集会话（`schedule_sessions`），在时间窗内按轮次重试直到当日数据齐全或到截止。配置项（后端环境变量）：
- `SCHEDULE_ENABLED`（缺省 true）：关闭后不启动后台循环，仍可手动触发
- `SCHEDULE_TIME`（缺省 `15:30`，`HH:MM`）：交易日到达该时刻后开始当日自动会话（晚于原 15:10 单次触发）
- `SCHEDULE_DEADLINE`（缺省 `23:00`，`HH:MM`）：当晚截止时间；到截止仍不齐则置会话 `needs_attention` 并停止当晚重试
- `SCHEDULE_RETRY_INTERVAL_SECONDS`（缺省 900，即 15 分钟）：每轮重试间隔；仅外层节奏，防上游限流靠 T-58 的节流与增量
- `SCHEDULE_DATASETS`（缺省空 = 完全按数据源服务契约的 `default_scheduled`）：显式覆盖采集集合，只能收窄/指定；被排除但契约标记应自动采集的数据集会在启动日志与 `/api/schedule/config` 的 `excluded_datasets` 中可见，未知名称记入 `unknown_override`；`securities` 为快照（无 date），其余带当日 date
- 配置校验（T-120）：非法布尔/整数/时间窗环境变量在启动日志输出 WARNING 并回退缺省值，不再静默忽略；`SCHEDULE_DATASETS` / `AUTO_BACKFILL_DATASETS` 的未知数据集在启动日志与对应状态接口可见
- 数据集契约：采集集合与齐全判据唯一来源为数据源服务 `GET /contract`（见「数据源服务」），主应用不得再内置数据集清单或按名称硬编码齐全阈值；契约不可用时本轮记 `skipped`，不写指标、不误判齐全
- 休市短路：手动/重试/自动运行统一先判断交易日；非交易日直接记录 `skipped`（原因「非交易日，跳过采集」），不创建采集会话、不调用数据源。自动 tick 原本已跳过休市，本规则补齐手动与重试入口。
- 执行流程：每轮只采集「当日未齐」的数据集（依赖 T-58 增量，已齐不重复抓）→ 重新判定各数据集是否齐全 → 全部齐全后按活跃用户逐 schema 执行自动选股写各自 `source='auto'` 指标与命中池快照（见「多用户架构」）；公共数据采集全程只执行一次，数据源服务不可用（`DATASOURCE_URL` 空或不可达）时整轮标记 `skipped`，不写指标、不阻塞主应用
- 客户端超时：主应用调用数据源服务普通请求 600s、回填请求 600s；全市场快照/长批次在数据源服务单锁后排队时，不再因 120s 被误报为 `datasource_unavailable`；大文件上传转发使用独立 client，不设总超时（浏览器断开/请求上下文取消时中止，允许慢链路上持续传输完成），nginx 上传相关空闲读写超时放宽到 4 小时（`client_body_timeout` 1 小时）。
- 齐全判据：按契约逐数据集计算，`rows >= min_rows`，若声明 `coverage_of` 还要求覆盖被引用数据集行数的 `coverage_ratio`；被引用数据集为快照（`securities`）时按活跃票数（`retired_date IS NULL`）计算；`empty_ok=true` 的数据集（如 `suspension`）必须有当日成功采集记录，空结果才合法，「从未采集」不算齐全；当前契约值以数据源服务 `GET /contract` 为准，本文不抄录
- 状态：会话 `pending`（等待下一轮）/ `running` / `success`（全部齐全且全部活跃用户选股成功或无启用策略）/ `needs_attention`（截止仍不齐或任一用户选股失败，需人工关注，不阻塞其它流程）；`selection_done` 仅在所有活跃用户选股步骤成功时为 true；单轮 run 仍为 success / failed / skipped / running，`steps` 可含每用户 `selection:user_<id>` 步骤
- 互斥与幂等：单进程内互斥，自动/手动/重试不并发；会话按 date 持久化，重启后读回状态，不重复全量重跑；手动与重试强制全量采集，不受「已齐跳过」限制，但仍受互斥保护
- GET  /api/schedule/config　［已实现］　返回 `{enabled, time, deadline, retry_interval_seconds, datasets, default_datasets, excluded_datasets, unknown_override, explicit_override, contract:{status, error, fetched_at}}`；`datasets` 为当前生效采集集合，`contract.status` 为 `ok` / `unavailable`
- GET  /api/schedule/session?date=　［已实现］　返回当日（省略取今日）会话进度 `ScheduleSession`：status、round、datasets、complete_datasets、incomplete_datasets、selection_done、next_retry_at、started_at、updated_at、finished_at；无会话返回 200 + `null`；date 非法 400
- GET  /api/schedule/runs?limit=　［已实现］　返回最近执行记录数组（id 倒序，limit 默认 50 上限 200），每条含 date/trigger/status/started_at/finished_at/steps/error/retry_of/round
- POST /api/schedule/run　［已实现］　body `{date?, force?}`（省略取今日）；手动触发一轮，返回该 `ScheduleRun`；执行中 409 `scheduler_busy`。默认只采集当日未齐的数据集（已齐的不请求上游）；`force:true` 时对全部数据集走强制重采（替换并记 diff）
- POST /api/schedule/runs/:id/retry　［已实现］　body `{date?}`（省略沿用原记录日期）；重跑并写入 `trigger='retry'`、`retry_of=原 id` 的新记录；重试默认只补未齐数据集，不强制全量，返回该 `ScheduleRun`；记录不存在 404；执行中 409 `scheduler_busy`

### 自动历史补齐（auto-backfill）［已实现·T-85］
后台规划器在空闲窗口按覆盖缺口渐进回填历史数据，创建的是普通 `backfill_jobs`，复用单 worker、逐单元进度、取消与重试。配置项（后端环境变量）：
- `AUTO_BACKFILL_ENABLED`（缺省 true）：是否启用自动补齐循环
- `AUTO_BACKFILL_WINDOW`（缺省 `20:00-08:00`，`HH:MM-HH:MM`，可跨零点）：允许自动创建作业的时间窗
- `AUTO_BACKFILL_MAX_UNITS_PER_DAY`（缺省 200）：每日自动补齐单元配额（按自然日重置，按已处理单元累计；取消或未开始的单元不占额度）
- `AUTO_BACKFILL_LOOKBACK_DAYS`（缺省 365）：只规划最近 N 天内的缺口
- `AUTO_BACKFILL_RANGE_DAYS`（缺省 20）：单次作业最多覆盖的交易日数（`daily_bars` / `free_float` 除外）
- `AUTO_BACKFILL_MAX_ATTEMPTS`（缺省 3）：同一区间（数据集+起止）最多创建/重试次数，按作业历史累计（跨日、跨重启），超过后跳过，避免死循环
- `AUTO_BACKFILL_DATASETS`（缺省集合由契约 `auto_backfill=true` 按规范顺序派生，见 `/api/datasource/auto-backfill` 返回的 `datasets`；显式设置时规划顺序即优先级）：`securities` 为快照，不参与按日补齐；未知数据集在启动日志与状态接口 `unknown_override` 告警，被排除的缺省项记入 `excluded_datasets`
- 缺口来源：`datasource.dataset_days` 中 `no_data` 视为已覆盖；`success` 默认视为已覆盖，声明相对覆盖契约的数据集（如 `daily_bars`）还须达到契约有效门槛（`max(min_rows, coverage_of 行数 × coverage_ratio)`，区间批次会让整段日期先出现少量行，达到可交易规模才算补齐）；覆盖按数据集分别计算，新增数据集不需改动规划器
- 规划规则：每分钟检查一次；仅当处于运行窗口、不在盘后自动采集时段（`SCHEDULE_TIME` ~ `SCHEDULE_DEADLINE`，即窗口与采集时段重叠时等到当日截止后再补）、无 pending/running 作业、且当日配额未用完时，取每个数据集「最近的缺口日」为一个区间终点，向过去取至多 `RANGE_DAYS` 个交易日；`daily_bars` 用全市场代码批（自动补齐固定批大小 100，批数超过当日剩余配额则跳过该数据集，留给次日）；`free_float` 整段区间为 1 个单元；数据集按配置顺序轮转（每次创建作业后切到下一个），避免单个大数据集的积压长期饿死其它数据集
- 重试与熔断：自动作业失败后，下次运行时优先重试其失败单元，直至该区间达到 `MAX_ATTEMPTS`（按作业历史累计，跨日与重启后仍生效）；上游不可用/限流沿用采集器熔断，恢复后继续
- 优先级与互斥：手动创建回填作业时，若当前活动作业是自动作业，先取消自动作业（单元边界生效）再创建手动作业；自动规划器不会在手动作业活动时创建新作业
- 状态可见：`GET /api/datasource/auto-backfill` 返回当前配置、是否暂停、是否在窗口内、今日已用配额（由当天自动作业的已处理单元汇总，重启不清零）、活动作业进度、上次规划与下次窗口时间；暂停状态仅存于进程内，重启恢复为运行

### 复盘
- GET /api/notes/:date ［已实现］　不存在返回 200 + 空 content
- PUT /api/notes/:date ［已实现］　upsert
- GET /api/notes ［已实现］　复盘记录列表（date、摘要截断至 50 字、updated_at），date 倒序

### 日历
- GET /api/calendar?from=&to= ［已实现］　返回 `{date, is_trading_day}` 列表；from/to 缺省为 2020-01-01 / 2028-12-31；非法日期 400

### 认证与用户
- POST /api/login ［已实现·T-128］　body `{username, password}`；成功更新 `last_login_at`，Set-Cookie `sid`（HttpOnly、SameSite=Lax、Path=/），返回 `{id, username, name, role, status, token}`（`token` 供 Bearer 鉴权，同 Cookie 会话值）；用户名/密码错误或密码为空 401 `unauthorized`；账号 `status=disabled` 且密码正确 403 `account_disabled`；数据库不可用 503 `database_unavailable`
- POST /api/logout ［已实现］　清除 Cookie（API Bearer token 无服务端撤销，按过期/改密失效）
- GET  /api/me ［已实现·T-128］　返回当前登录用户 `{id, username, name, role, status}`；支持 Cookie 或 Bearer；未登录/失效 401
- GET  /api/miniprogram/auth/config ［已实现·T-133］　公开（无需登录）；返回 `{wechat:{available,configured,dev_login}}`，由小程序登录逻辑内部判断可用性，不在界面展示服务器或开发模式信息（不返回任何密钥）
- POST /api/miniprogram/auth/wechat/login ［已实现·T-133］　公开（无需登录）；body `{code?, dev_id?, name?}`；配置了 `WECHAT_APPID/WECHAT_SECRET` 时用 `code` 调微信 `jscode2session` 换取 openid/unionid；未配置且 `WECHAT_DEV_LOGIN=true` 时使用稳定 `dev_id` 生成本地 `dev:<dev_id>` openid；按 `public.user_identities(provider='wechat', openid)` 查找用户，首次登录自动创建 `role=user`、`status=active` 普通用户并初始化 `user_<id>` schema；成功 200 返回 `{id, username, name, role, status, token, provider:"wechat", registered}`；微信 code 无效/微信返回错误 401 `wechat_auth_failed`；缺少 code/dev_id 400 `invalid_params`；禁用账号 403 `account_disabled`；未配置且未开 dev 503 `wechat_unavailable`
- PUT  /api/me ［已实现·T-129］　需登录（Cookie/Bearer）；body `{name}`；修改当前用户自己的显示名，返回 `{id, username, name, role, status}`；显示名为空 400 `invalid_params`，用户不存在 404 `not_found`
- GET  /api/legal/docs ［已实现·T-133］　公开（无需登录）；返回平台法律/说明文档索引数组 `[{key,title,version,effective_date,summary}]`，当前 key：`about`、`user_agreement`、`privacy`、`securities_disclosure`、`calculation_methods`
- GET  /api/legal/docs/:key ［已实现·T-133］　公开（无需登录）；返回 `{key,title,version,effective_date,summary,sections:[{heading,paragraphs?,bullets?}]}`；不存在 404 `not_found`；文档当前含运营主体/联系邮箱/注册地址/生效日期占位符
- POST /api/contact/messages ［已实现·T-133］　公开（无需登录；携带有效 Bearer/Cookie 时自动绑定当前用户）；body `{category?, contact?, name?, content}`；`category` 缺省 `other`，只允许 `suggestion|bug|data|other`；`content` 去空白后 1..2000 字符；成功 201 返回 `ContactMessage`（`id,user_id,username,name,contact,category,content,status,admin_note,created_at,updated_at`）；参数非法 400 `invalid_params`
- GET  /api/admin/contact/messages?status=&q=&limit= ［已实现·T-133］　需管理员；`status` 可筛选 `new|read|resolved`，`q` 模糊搜索用户名/名称/联系方式/正文/处理备注，`limit` 1..500 缺省 100；返回按 id 倒序的反馈数组
- PUT  /api/admin/contact/messages/:id ［已实现·T-133］　需管理员；body `{status?, admin_note?}`（至少一项）；返回更新后的反馈；id 不存在 404 `not_found`，参数非法 400 `invalid_params`
- DELETE /api/admin/contact/messages/:id ［已实现·T-133］　需管理员；删除反馈返回 200 `{ok:true}`；不存在 404 `not_found`
- GET  /api/version/check?app=&platform=&current_version= ［已实现·T-131］　公开（无需登录）；`app=web|miniprogram`、`platform=web|wechat`、`current_version` 为语义化 `X.Y.Z`；返回 `{app, platform, current_version, has_active, latest_version, build, min_supported_version, api_compat_version, force_update, release_notes, published_at, compatible, update_available, update_required}`；只取对应 app/platform 的 `status=active` 版本（草稿/归档不参与）；无 active 时 `has_active=false` 且 `compatible=true`、`update_available=false`、`update_required=false`；`update_available = current < latest`，`compatible = current >= min_supported_version`（未设最低版本视为兼容），`update_required = !compatible || (force_update && update_available)`；参数/版本非法 400 `invalid_params`
- GET  /api/admin/versions?app=&platform=&status= ［已实现·T-131］　需管理员（`auth.AdminOnly`）；返回版本列表（按 app、platform、active→draft→archived、id 倒序），含上述全部字段；筛选值非法 400 `invalid_params`
- POST /api/admin/versions ［已实现·T-131］　需管理员；body `{app, platform, version, build?, min_supported_version?, api_compat_version?, force_update?, release_notes?}`；创建 `status=draft` 版本并返回 201；同 app/platform/version 重复 409 `version_conflict`；参数或语义化版本非法 400 `invalid_params`
- PUT  /api/admin/versions/:id ［已实现·T-131］　需管理员；body 可含 `build` / `min_supported_version` / `api_compat_version` / `force_update` / `release_notes`；编辑版本信息并返回 200；不存在 404 `not_found`；非法值 400 `invalid_params`
- POST /api/admin/versions/:id/publish ［已实现·T-131］　需管理员；事务内归档同 app/platform 旧 active 并将目标置为 active、写入 `published_at`；draft 发布与 archived 回滚共用该接口；返回 200 更新后的版本；不存在 404
- POST /api/admin/versions/:id/archive ［已实现·T-131］　需管理员；将版本置为 archived 并返回 200；不存在 404
- 普通用户访问任一 `/api/admin/versions*` 返回 403 `forbidden`；Web 前端版本号登记于 `frontend/package.json`（当前 `1.0.0`），启动时调用公开检查接口；不兼容或需强制更新时展示阻塞提示，可选更新展示提示条；管理员页面 `/versions`（导航「管理 → 版本管理」）提供草稿创建、编辑、发布/回滚、归档与当前 Web 版本检查状态，普通用户隐藏入口并守卫路由
- POST /api/me/password ［已实现·T-128/T-133］　需登录（Cookie/Bearer）；body `{current_password, new_password}`；已有密码账号须校验当前密码；微信一键注册且尚未设置密码的账号（`password_hash` 为空）允许用空 `current_password` 设置初始密码（非空错误当前密码仍 400）；写入新 bcrypt 哈希、更新 `password_changed_at`、`token_version+1` 并清除 Cookie；成功 200 `{ok:true}`；当前密码错误 400 `invalid_current_password`，缺失参数 400 `invalid_params`，禁用/不存在用户拒绝；成功后旧 Cookie 与旧 Bearer token 立即 401，新密码可重新登录
- POST /api/admin/users ［已实现·T-128/T-129］　需管理员（`auth.AdminOnly`）；body `{username, password, name?, role?}`（`role` 缺省 `user`，只允许 `admin`/`user`）；成功 201 返回 `{id, username, name, role, status}`（不含密码哈希/token_version）；自动创建 `user_<id>` schema 与全部业务表；用户名重复 409 `username_conflict`，非法/缺失参数 400 `invalid_params`，普通用户 403 `forbidden`
- GET  /api/admin/users?q=&role=&status= ［已实现·T-129/T-135］　需管理员；`q` 模糊搜索用户名/显示名，`role=admin|user`、`status=active|disabled` 可筛选；返回用户摘要数组 `[{id, username, name, role, status, last_login_at, password_changed_at, created_at, membership_plan, membership_active, membership_expires_at, membership_expired, points_balance}]`，不返回密码哈希/token_version；`membership_plan` 为有效套餐（过期/撤销/无行时为 `free`）；非法筛选值 400 `invalid_params`
- PUT  /api/admin/users/:id ［已实现·T-129］　需管理员；body 可含 `name` / `role` / `status` 任一或多项；返回更新后的用户摘要。保护规则：不能禁用自己（400 `cannot_disable_self`）；不能将最后一个启用管理员降级或禁用（400 `last_admin`）；用户不存在 404 `not_found`；非法角色/状态 400 `invalid_params`
- DELETE /api/admin/users/:id ［已实现·T-129］　需管理员；删除用户行并 `DROP SCHEMA user_<id> CASCADE`；保护规则：不能删除自己（400 `cannot_delete_self`），不能删除最后一个启用管理员（400 `last_admin`）；不存在 404 `not_found`；成功 200 `{ok:true}`；被删用户既有 Cookie/Bearer 立即 401
- POST /api/admin/users/:id/reset-password ［已实现·T-129］　需管理员；body `{new_password}`；写入 bcrypt 新哈希、更新 `password_changed_at`、`token_version+1`（目标用户旧 Cookie/Bearer 立即失效）；成功 200 `{ok:true}`；密码为空 400 `invalid_params`，不存在 404 `not_found`
- GET  /api/registration ［已实现·T-129］　公开（无需登录）；返回 `{enabled: boolean}`（开放自助注册开关，缺省 false）
- POST /api/register ［已实现·T-129］　公开（无需登录）；body `{username, password, name?}`；仅当开放自助注册时可用，创建普通用户（role=user、status=active）并自动初始化独立 `user_<id>` schema 与业务表，成功 201 返回 `{id, username, name, role, status}`（不返回密码哈希）；关闭时 403 `registration_disabled`；用户名重复 409 `username_conflict`；非法/缺失参数 400 `invalid_params`
- GET  /api/admin/registration ［已实现·T-129］　需管理员；返回 `{enabled: boolean}`
- PUT  /api/admin/registration ［已实现·T-129］　需管理员；body `{enabled: boolean}`；更新开放自助注册开关并立即生效，返回 `{enabled}`
- GET  /api/membership/plans ［已实现·T-135］　公开（无需登录）；返回会员套餐数组 `[{code, name, is_paid, sort_order, limits:{strategy_limit, monthly_backtest_limit, backtest_max_days, tracking_history_days}}]`；额度字段 0 表示不限
- GET  /api/membership/me ［已实现·T-135］　需登录；返回 `{membership:{active, plan_code, plan_name, is_paid, started_at, expires_at, expired, source}, limits:{...}, usage:{strategies:{used, limit, remaining}, backtests_this_month:{used, limit, remaining}, backtest_month, tracking_history_days, tracking_earliest_date, tracking_unlimited}, points:{balance}, checkin:{checked_in_today, current_streak, next_streak, next_reward, last_checkin_date}}`；`remaining=-1` 表示不限；免费策略追踪 `tracking_earliest_date` 为最近 20 个有日线成功台账交易日的起始日；管理员按全量权益返回、额度 0 表示不限
- POST /api/membership/checkin ［已实现·T-135］　需登录；执行北京时间当日签到并返回 `{checkin:{...}, reward, balance, already_checked_in}`；重复签到幂等（`already_checked_in=true`, `reward=0`，余额不变）；签到奖励口径见 `checkin_records`
- GET  /api/membership/points/ledger?limit= ［已实现·T-135］　需登录；`limit` 1..200 缺省 50；返回 `{balance, transactions:[{id, delta, balance_after, type, reason, ref_type?, ref_id?, created_at}]}`，按 id 倒序
- POST /api/admin/users/:id/membership/grant ［已实现·T-135］　需管理员；body `{plan_code, duration_days, extend?, reason}`；`plan_code` 必须为付费套餐、`duration_days` 1..3650、`reason` 必填；`extend=true` 且当前为同套餐有效会员时从原到期时间顺延，否则从当前时间起算；写入 `user_memberships` 与 `membership_audit`，返回 `MembershipStatus`；不存在 404 `not_found`，非法参数 400 `invalid_params`
- POST /api/admin/users/:id/membership/revoke ［已实现·T-135］　需管理员；body `{reason}`（必填）；将当前会员置为 `revoked` 并写审计，返回 `MembershipStatus`（有效套餐回到 `free`）；用户不存在 404，无会员记录或参数缺失 400 `invalid_params`
- POST /api/admin/users/:id/points ［已实现·T-135］　需管理员；body `{delta, reason}`；`delta` 非零整数（绝对值 ≤1,000,000）、`reason` 必填；事务内锁定/更新积分账户并写 `point_transactions`（`type=admin_adjust`, `actor_id`），返回 `{balance, transaction}`；扣减后余额为负 400 `insufficient_points` 且不落账；不存在 404，非法参数 400 `invalid_params`
- GET  /api/admin/users/:id/points/ledger?limit= ［已实现·T-135］　需管理员；返回目标用户积分余额与流水（结构同 `/api/membership/points/ledger`）；用户不存在 404
- GET  /api/membership/products ［已实现·T-137］　公开（无需登录）；返回上架商品数组 `[{code, kind, name, price_cents, duration_days, points, plan_code, active, sort_order}]`
- GET  /api/membership/payment/config ［已实现·T-137/T-138］　公开（无需登录）；返回 `{enabled, ios_enabled, configured, redemption_enabled, points_per_yuan}`；不返回任何密钥
- POST /api/membership/orders ［已实现·T-137/T-138］　需登录；body `{product_code, platform?}` 或 `{custom_amount_yuan, platform?}`（二者互斥；自定义金额为 1..100000 整数元（界面只展示最低 1 元，不展示上限），按 `points_per_yuan` 计算积分，生成 `custom_points` 积分订单，商品名为 `自定义充值 N 元`，金额为 `N*100` 分）；校验支付总开关（关闭 403 `payment_disabled`）、iOS 开关（iOS 且未启用 403 `payment_platform_disabled`）、商户配置（未配置 503 `payment_not_configured`）、商品上架/金额范围与用户真实微信 openid（无 openid 400 `wechat_identity_required`）；创建待支付订单并调用微信支付 API v3 JSAPI 下单，成功 201 返回 `{order:PaymentOrder, payment:{timeStamp, nonceStr, package, signType:"RSA", paySign}}`；保存订单快照、prepay_id、平台；微信支付失败 502 `payment_provider_failed` 并记录订单错误（订单保持待支付以便查单/回调）
- GET  /api/membership/orders?limit= ［已实现·T-137］　需登录；`limit` 1..200 缺省 50；返回当前用户订单数组（按 id 倒序）
- GET  /api/membership/orders/:id ［已实现·T-137］　需登录；返回当前用户订单；非本人或不存在 404 `not_found`
- POST /api/membership/orders/:id/close ［已实现·T-137］　需登录；仅 pending/failed 可关闭，调用微信关单并置 closed；返回订单；状态不允许 409 `invalid_state`
- POST /api/membership/redeem ［已实现·T-137］　需登录；body `{code}`；兑换码一次性核销，返回 `{kind, membership?, points_balance?, batch_no, note}`；无效/已用/停用/不存在 400 `redemption_invalid`，过期 400 `redemption_expired`
- GET  /api/admin/payment/config ［已实现·T-137］　需管理员；返回支付配置（含 `configured`）
- PUT  /api/admin/payment/config ［已实现·T-137/T-138］　需管理员；body `{enabled?, ios_enabled?, points_per_yuan?}`（至少一项；`points_per_yuan` 1..1000 整数）；写入 `app_settings` 并立即生效，返回最新配置
- GET  /api/admin/payment/products ［已实现·T-137］　需管理员；返回全部商品（含下架）
- PUT  /api/admin/payment/products/:code ［已实现·T-137］　需管理员；body 可含 `{name?, price_cents?, duration_days?, points?, active?, sort_order?}`；校验商品字段并更新，返回商品；商品不存在 404
- GET  /api/admin/payment/orders?status=&q=&limit= ［已实现·T-137］　需管理员；`status` 可选订单状态，`q` 模糊匹配订单号/用户名/显示名/商品名，`limit` 1..500 缺省 100；返回订单数组（含 `username`，按 id 倒序）
- GET  /api/admin/payment/orders/:id ［已实现·T-137］　需管理员；返回订单；不存在 404
- POST /api/admin/payment/orders/:id/sync ［已实现·T-137］　需管理员；主动查微信订单/退款状态：支付成功则幂等发货、CLOSED/REVOKED 置 closed、PAYERROR 置 failed、退款中则查退款；返回更新后的订单
- POST /api/admin/payment/orders/:id/close ［已实现·T-137］　需管理员；关闭 pending/failed 订单并调用微信关单，返回订单
- POST /api/admin/payment/orders/:id/refund ［已实现·T-137］　需管理员；body `{reason}`（必填）；仅 delivered 订单可全额退款，生成退款单并调用微信支付退款 API；返回订单（`refunding` 或 `refunded`）；重复退款/状态不允许 409 `invalid_state`，商户未配置 503，微信调用失败 502 且订单恢复 delivered、退款单记 failed
- GET  /api/admin/redemption-codes?status=&kind=&batch_no=&q=&limit= ［已实现·T-137］　需管理员；返回兑换码数组（按 id 倒序）
- POST /api/admin/redemption-codes/batch ［已实现·T-137］　需管理员；body `{kind, plan_code?, duration_days?, points?, count, batch_no?, note?, expires_at?}`；`count` 1..200、`expires_at` 为未来日期/RFC3339；成功 201 返回新生成的兑换码数组（仅本次响应含完整码）
- POST /api/admin/redemption-codes/:id/disable ［已实现·T-137］　需管理员；仅 unused 可停用，返回更新后的兑换码；已使用/已停用 409 `invalid_state`，不存在 404
- POST /api/payments/wechat/notify ［已实现·T-137］　公开（微信支付回调，无需登录）；原始 body 验签（`Wechatpay-Timestamp/Nonce/Signature`，时间窗 5 分钟）、AES-256-GCM 解密资源；`TRANSACTION.SUCCESS` 校验 appid/mchid/金额后幂等发货，`REFUND.SUCCESS/ABNORMAL/CLOSED` 更新退款与订单；成功 200 `{code:"SUCCESS", message:"成功"}`，验签/参数/金额不匹配 400 `{code:"FAIL", message}`，处理失败 5xx 供微信重试；不写日志中的密钥/完整回调敏感字段
- 鉴权与权限：除 `POST /api/login`、`GET /api/registration`、`POST /api/register`、`GET /api/version/check`、`GET /api/miniprogram/auth/config`、`POST /api/miniprogram/auth/wechat/login`、`GET /api/legal/docs`、`GET /api/legal/docs/:key`、`POST /api/contact/messages`、`GET /api/membership/plans`、`GET /api/membership/products`、`GET /api/membership/payment/config`、`POST /api/payments/wechat/notify`、`GET /api/indices`、`GET /api/indices/:symbol/bars`、`GET /api/miniprogram/public/dates`、`GET /api/miniprogram/public/overview`、`GET /api/miniprogram/public/market`、`GET /api/miniprogram/public/stocks/search`、`GET /api/miniprogram/public/stocks/:code`、`GET /api/miniprogram/public/stocks/:code/bars` 外全部 `/api/*` 需登录；Bearer 头优先于 Cookie；未登录/过期/被禁用/token_version 失效统一 401；普通用户访问管理员路由返回 403 `forbidden`。管理员专属路由：`/api/admin/*`、`/api/schedule/*`、`/api/datasource/*`（`GET /api/datasource/metadata` 除外，对所有登录用户开放）。前端导航按 `role` 隐藏管理员分组与路由；普通用户仅可见复盘与个人导出/主题等设置入口

### 执行队列与实时买卖（execution / live）［已实现］
- 数据模型见「数据模型」；执行单状态机：`pending`（待 Agent 接收）→ `received`（Agent 已接收）→ `filling`（已填单待人工确认/部分成交）→ `filled` / `skipped` / `failed`，任一未完成状态可 `cancelled`；`filled_shares` 累计达到计划股数才为终态 `filled`，部分成交保持 `filling`；`filled`/`skipped`/`failed`/`cancelled` 为终态，终态不可再变更（同状态 `filled` ack 幂等，不重复记账）。
- GET  /api/execution/intents?limit=&active= ［已实现］　需登录；`limit` 1..500 缺省 100；`active=1` 仅返回 `pending/received/filling`；返回 `{items:[ExecutionIntent], agent_online}`，`ExecutionIntent` 含 `id, code, name, side, action, source, shares, price_mode, limit_price, strategy_id, strategy_name, reason, note, config_id, signal_key?, status, message, filled_price, filled_shares, filled_fee, expires_at, created_by, created_at, acked_at, completed_at, updated_at`；按 id 倒序；`agent_online` 为当前用户已连接的 Agent 数。
- POST /api/execution/intents ［已实现］　需登录；手动新建，body `{code, name?, side, shares, price_mode?, limit_price?, strategy_id?, strategy_name?, reason?, note?, ttl_seconds?, expires_at?}`；`source=manual`、`action=manual`；`code` 必须为 6 位数字；`side` 为 `buy|sell`；`shares` 正整数；`price_mode` 缺省 `limit`，为 `manual` 时忽略 `limit_price`，为 `limit` 时必须提供大于 0 的 `limit_price`（保留 3 位小数）；`ttl_seconds` > 0 或 `expires_at`（RFC3339）设置有效期；成功 201 返回执行单并立即向该用户的在线 Agent 推送 `intent` 事件（无连接时保留 `pending`，连接后由 `snapshot` 补发）；非法 400 `invalid_params`。
- POST /api/execution/intents/:id/cancel ［已实现］　需登录；取消未完成执行单并置 `cancelled`，推送 `intent` 更新给 Agent；已终态 409 `invalid_state`，不存在 404 `not_found`。
- POST /api/execution/intents/:id/fill ［已实现］　需登录；Web 人工记录实际成交，body `{price, shares, fee?}`；`price` 保留 3 位小数（分笔时为本笔新增数量对应的成交价），`shares` 为累计实际成交数量（正整数，不得小于已记录累计数且不超过计划股数，等于计划股数时执行单置 `filled`，否则保持 `filling` 等待后续分笔），`fee` 可选（本笔实际费用，未传按 `live_account.fee_config` / 策略配置 / 默认费率计算）；写入 `live_trades` 并在同一事务内重放账本，推送 `intent` 更新；重复相同累计数幂等不重复入账；买入现金不足、卖出超持仓或 T+1 未解锁返回 409 `fill_rejected` 并整体回滚；非法 400 `invalid_params`，其他终态 409 `invalid_state`。
- GET  /api/execution/configs ［已实现］　需登录；返回 `{items:[ExecutionConfig]}`（`id, strategy_id, strategy_name, enabled, price_mode, config, live_params, backtest_run_id, created_at, updated_at`），按 id 升序。
- POST /api/execution/configs ［已实现］　需登录；body `{strategy_id, enabled, price_mode?, backtest_run_id?, config?, live_params?}`；`strategy_id` 必须存在；`price_mode` 缺省 `limit`；`config` 为完整 `BacktestConfig`（优先于 `backtest_run_id`），`backtest_run_id` 复制该回测运行配置，二者都没有时保留已有配置/使用默认模板；`live_params` 缺省保留已有参数，按默认值规范化并校验（`eval_mode` 枚举、HH:MM 时间窗、非负计数、`capital_weight` (0,1]、板块枚举、价格区间）；按 `strategy_id` upsert，校验通过后 200 返回配置；非法 400 `invalid_params`，策略/回测不存在 404。
- GET  /api/execution/account ［已实现］　需登录；返回实时账本 `{initial_capital, cash, positions:[{code, name, board, shares, cost, tranches, entry_date, last_price, available_shares, realized, config_id}], risk_config, fee_config, market_value, equity, realized_pnl, today_realized_pnl, unrealized_pnl, cash_flow_total, updated_at}`；`available_shares` 按当前日期 T+1 口径计算；`market_value/equity/unrealized_pnl` 按持仓 `last_price` 估算，`realized_pnl` 为流水已实现盈亏合计，`today_realized_pnl` 为当日 `trade_date` 已实现盈亏，`cash_flow_total` 为出入金净额。
- POST /api/execution/account/settings ［已实现］　需登录；body `{risk_config?, fee_config?}`；`risk_config` 校验比例 [0,1]、非负金额/次数、HH:MM 窗口；`fee_config` 设为对象启用账户级费率，`null` 清空（沿用策略/默认）；字段缺省保持原值；返回更新后的账本；非法 400 `invalid_params`。
- POST /api/execution/account/reset ［已实现］　需登录；body `{initial_capital}`（大于 0）；清空 `live_positions`/`live_trades`/`live_trade_corrections`/`live_cash_flows`/`live_guard_state` 并重置现金/初始资金（保留 `risk_config`/`fee_config` 与扫描日志），返回重置后的账本；非法 400 `invalid_params`。
- GET  /api/execution/cash-flows?limit= ［已实现］　需登录；返回最近出入金 `{items:[{id, amount, note, created_at}]}`（缺省 100，上限 500，id 倒序）。
- POST /api/execution/cash-flows ［已实现］　需登录；body `{amount, note?}`（非 0，正入负出）；写入 `live_cash_flows` 并重放账本校验现金非负，成功 201 返回流水；出金后现金为负 409 `fill_rejected` 并回滚；非法 400 `invalid_params`。
- GET  /api/execution/trades?limit=&date= ［已实现］　需登录；返回 `{items:[LiveTrade]}`（按 id 倒序，limit 1..500 缺省 100，date 为 `YYYY-MM-DD` 成交日过滤）；含流水全部字段与 `realized_pnl`。
- POST /api/execution/trades/:id/correct ［已实现］　需登录；body `{price, shares, fee?, reason?}`；更正单笔流水价格/数量/费用（`shares=0` 冲正作废该笔，`price` 记 0），写入 `live_trade_corrections` 审计并重放全账本；同步重算执行单累计成交数量/加权均价/费用/状态（累计为 0 置 `cancelled` 并记 `corrected to zero`，部分成交置 `filling`，达到计划置 `filled`）；重放校验失败（负现金/T+1 超卖）409 `fill_rejected` 并整体回滚；不存在 404，非法 400 `invalid_params`；返回 `{trade, intent}`。
- GET  /api/execution/live/status ［已实现］　需登录；返回盘中引擎状态 `{enabled, running, in_session, force_session, poll_seconds, active_configs, last_scan_at, last_error, last_message, data_status, data_age_seconds, data_source, snapshot_codes, expired_last}`；`LIVE_ENGINE_ENABLED` 缺省 true、`LIVE_ENGINE_POLL_SECONDS` 缺省 10、`LIVE_ENGINE_FORCE_SESSION=1` 可在非交易时段强制扫描、`LIVE_SNAPSHOT_MAX_AGE_SECONDS` 缺省 180、`LIVE_MIN_SNAPSHOT_COVERAGE` 缺省 0.5；定时循环仅在 `Asia/Shanghai` 交易日 09:30–11:30、13:00–15:00 工作，非交易时段仍执行过期执行单清理。
- POST /api/execution/live/scan ［已实现］　需登录；先清理过期执行单，再立即对当前用户执行一次盘中策略扫描（忽略交易时段限制，便于验证），返回 `{created, status}`；仅对 `enabled=true` 的 `execution_configs` 生效，按优先级从大到小、同优先级按 id 升序执行；数据未通过新鲜度/覆盖率/日期校验时返回错误并记录异常日志；生成信号进入同一执行队列，不自动下单。
- GET  /api/execution/live/logs?limit=&date=&config_id= ［已实现］　需登录；返回最近扫描日志 `{items:[LiveScanLog]}`（id 倒序，limit 1..500 缺省 100）；`outcome` 为 `created`/`skipped`/`error`，用于排查未出信号/风控/数据源原因；`/execution` 页面轮询该日志，对新 `created`/`error` 弹站内 toast 并在授权后发浏览器桌面通知（微信/邮件等外部渠道不在本期）。
- GET  /api/execution/ws ［已实现］　需登录（`Authorization: Bearer <token>`，Agent 握手头）；WebSocket 长连接。服务端消息：`{type:"snapshot", intents:[未完成执行单]}`（连接建立先发）、`{type:"intent", intent: ExecutionIntent}`（新建/状态变更/取消时主动推送）、`{type:"pong"}`；Agent 消息：`{type:"ack", intent_id, status:"received|filling|filled|skipped|failed", message?, filled_price?, filled_shares?, filled_fee?, client?, version?}`、`{type:"ping"}`；`filled` ack 的 `filled_shares` 为累计成交数量、`filled_price` 为本笔价格、`filled_fee` 为本笔费用，与 Web 记录成交走同一事务校验/记账；部分成交返回执行单仍为 `filling`；服务端每 25 秒发送 WebSocket Ping 保活、75 秒无读/无 Pong 断线；连接鉴权同普通 API（未登录/禁用/token 失效 401）；同一用户允许多个 Agent 连接（广播给所有连接）；WebSocket 期间占用一条请求绑定的数据库连接（个人自用单 Agent 场景可接受）。
- 盘中扫描数据：定时循环/`POST /api/execution/live/scan` 读取 `datasource.minute_bars` 当日已完成分钟的全量聚合（GROUP BY code，避免迟到分钟因增量水位漏读），再叠加数据源 `GET /intraday/snapshot` 的当前未闭合分钟；按上一交易日 `daily_bars` 静态属性 + 当前累计行情构造当日部分 `SelectionBar`；不读取未来分钟数据。快照必须通过日期一致性、`last_success_at` 新鲜度（`LIVE_SNAPSHOT_MAX_AGE_SECONDS`）、`codes` 覆盖率（`LIVE_MIN_SNAPSHOT_COVERAGE`）校验，否则跳过扫描并记录 `stale`/`low_coverage`/`date_mismatch`/`unavailable` 日志（`LIVE_ENGINE_FORCE_SESSION` 强制扫描模式可跳过年限新鲜度拒绝，仍校验日期/覆盖率）。
- 盘中评估模式（`live_params.eval_mode`）：`snapshot`（默认）用当前快照价做条件判断与成交价计算，不扫描日内历史高低点；`minute` 构造包含当日累计高低/量额的当前分钟供共享 `MinuteFill`（允许触板价等日内价格候选）；`bar` 用当日部分日线做原区间价格求解。`at=open` 规则仅在 `open_eval_until` 前允许，`at=close` 规则仅在 `close_eval_from` 后允许；开仓/加仓受配置与账户的 `no_open_before/no_open_after` 限制，清仓/减仓始终允许。
- 盘中信号生命周期：每个配置的命中池先用 IR 求值（`LiveParams` 板块/ST/上市天数/价格过滤后），交易计划复用共享 `trade.Engine`；每轮对已有持仓按 `clear → reduce → add` 顺序、对命中池生成 `open`；信号使用幂等键去重，已有活动执行单或相同信号的已成交单不再生成；`confirm_seconds>0` 需连续多轮观察到同一信号才派发（`live_pending_signals`），中途消失即清理；`max_signals_per_round`、`max_signals_per_day`、`max_triggers_per_code_per_day`、`cooldown_seconds`、`daily_max_opens`、`add_min_interval_minutes` 在服务端强制；撤单/失败后默认不重发，`retrigger_cancelled=true` 或 `requote_enabled` 且上次因 TTL `expired` 取消时允许生成 `:rN` 重试，并受追价阈值 `max_chase_slippage_pct`（相对上次限价）和 `price_deviation_pct`（相对当前价）约束；`order_ttl_seconds>0` 写入执行单 `expires_at`，到期未完成单置 `cancelled` + `expired`。
- 盘中止损止盈与移动止损（与回测共用 `trade.Engine.RiskExit`/`CapBuySharesByRisk`，T-147）：每轮扫描读取持仓峰值/建仓 ATR，按跳空开盘价→盘中触发价→时间止损优先级生成清仓执行单（单日/流控/冷却/幂等仍由实时信号管线约束）；买入/加仓先做共享风险仓位裁剪再进入账户风控。峰值变化写回 `live_positions.peak_price`，回测/历史重放按成交价重建峰值。
- 盘中账户级风控（与回测共用 `trade.Engine.ApplyBuyRisk`，T-146）：每轮扫描前从 `live_account` / `live_positions` / 活动执行单 / 当日 `live_trades` 计算可用现金（扣除活动买入单占用）、账户权益、持仓市值、总敞口与各配置敞口、当日买入金额/笔数、已实现盈亏、连续亏损次数和每只股票当日信号次数；新买入/加仓在执行单生成前按以下硬约束裁剪股数（按手取整）或跳过并记日志：账户 `max_total_pct` / `max_position_pct` / `max_positions` / `min_cash_reserve_pct` / `daily_max_buy_amount` / `daily_max_buy_count` / `daily_max_loss` / `max_consecutive_losses` / `max_order_amount` / `max_order_shares`，策略 `capital_weight` 与 `priority`（多策略共用账本时同一轮内的计划现金/敞口/持仓数即时计入共享状态）；卖出按 T+1 可卖份额；实际成交入账再次执行现金/T+1 校验。
- 盘中状态持久化：当日炸板风控状态按配置根据当日实际涨停买入成交与当前部分行情推导并写入 `live_guard_state`，每轮扫描加载到引擎 `DayBoardFills/DayBoardBroken`，因此 `intraday_guard.failed_board_stop` 在实时扫描中跨轮生效；持仓 `prev_sealed` 在交易日扫描开始时按上一交易日收盘封板状态刷新并落库；`intraday_guard` 买入拦截通过共享引擎统一判断。
- 鉴权：执行队列全部 API/WS 均需登录，执行人与当前登录用户隔离；本地 Agent 不获取其他用户数据。
- 本地 Agent 配置与离线行为：`tools/ths-agent/README.md` 记录安装、`--list-windows`、`--dry-run`、热键、同花顺远航版窗口关键词/打开弹窗快捷键/填单步骤调整；Agent 断线自动退避重连，连接后接收 snapshot 去重；填单只填到提交前，人工提交后按「完成」热键弹窗记录实际成交价/累计成交数量并回执 `filled`（可重复用于部分成交），跳过回执 `skipped`，填单失败回执 `failed`；不保存券商账号密码、不自动提交委托。

### 导出
- GET /api/export/metrics.csv ［已实现］　当前用户 schema 全部指标，CSV 含表头（UTF-8 BOM）
- GET /api/export/notes.md ［已实现］　当前用户 schema 全部复盘，zip（每日一个 .md）

### 数据源服务（datasource，独立端口 8090）［已实现］
对外按数据集命名，不暴露上游源名。以下为契约：
- GET  /healthz　［已实现］　返回服务与数据库连通状态 `{status, database, schema}`
- GET  /capabilities　［已实现］　诊断用：返回 `{sources, matrix}`，列出源与各数据集支持情况（诊断端点，非正式读取路径）
- GET  /memberships　［已实现·T-93］　查询参数 `date`（`YYYY-MM-DD`，缺省今天）、`limit`（默认 6000，上限 10000）；返回该日股票池区间：`{date, total, rows:[{code, name, board, list_date, is_st, valid_from, valid_to}]}`；口径 `valid_from <= date AND (valid_to IS NULL OR valid_to > date)`；日期非法 400 `invalid_params`
- GET  /intraday　［已实现·T-91］　分钟线采集线程诊断：`{enabled, running, phase, in_session, trading_day, interval_seconds, poll_seconds, fast_seconds, backoff_seconds, consecutive_success, polls, bars, codes_last, last_poll_at, last_success_at, last_source, last_minute, last_error, rate_limited_at, rate_limit, breakers, spool, ledger_at, reconcile}`；采集关闭时返回 `{enabled:false}`。`phase` 为 `morning`/`lunch`/`afternoon`/`closed`
- GET  /intraday/snapshot　［已实现］　返回当前未闭合分钟快照 `{date, as_of, last_success_at, source, codes, bars:[{code, ts:"HH:MM", open, high, low, close, volume, amount}]}`；采集器未运行时返回空 `bars` 与元数据，供 Go 盘中执行引擎读取当前分钟行情并校验新鲜度/覆盖率（不改变采集器状态）
- GET  /datasets　［已实现］　返回 `{datasets:[{name, supported, fetch_params, read_params, contract}]}`，覆盖全部规范数据集与当前可采集/可读取参数；`contract` 为该数据集的机器可读采集契约（见 `GET /contract`）
- GET  /metadata　［已实现·T-119］　返回展示元数据 `{datasets:{name:{label,purpose}}, fields:{column:中文名}, sources:{source:显示名}}`；这是数据集中文名/用途、字段中文名与诊断源名显示的唯一来源，与 `contract` / `READ_SPECS` / `WRITE_SPECS` 启动断言一致，前端经 Go 代理读取，不本地维护字典；`sources` 仅用于运行记录/路由诊断展示，上游源名不进入数据集契约与数据读取接口
- GET  /contract　［已实现］　返回 `{datasets:[{name, purpose, default_scheduled, min_rows, coverage_of, coverage_ratio, empty_ok, supports_range, backfillable, snapshot, table, date_col, has_fetched_at, row_scope, coverage_unit, close_check, no_data_on_out_of_range, accept_empty_rows, backfill_unit, ledger_source, min_schema_version, auto_backfill}]}`；这是数据集清单、调度齐全判据与采集/台账形状的唯一来源，主应用调度器、自动补齐、台账自愈及领域读取据此派生，不得内置副本；`purpose` 取自同一份数据集展示元数据
  - `default_scheduled`：是否纳入盘后自动采集；`SCHEDULE_DATASETS` 仅作显式覆盖
  - `min_rows` / `coverage_of` / `coverage_ratio`：齐全行数下限与相对覆盖要求
  - `empty_ok`：空结果是否合法（仍须有当日成功采集记录）
  - `supports_range`：fetch 是否支持 `start/end` 区间；`backfillable`：是否允许历史补齐；`snapshot`：是否无 date 列的全局快照
  - T-120 形状字段：`table` / `date_col` / `has_fetched_at`（读写存储形态）；`row_scope`（`date` / `as_of` 变更时点 / `snapshot_active` 活跃快照）；`coverage_unit`（`rows` / `codes`，分钟线按代码数计）；`close_check`（必须收盘后采集）；`no_data_on_out_of_range`（上游范围外记 `no_data`）；`accept_empty_rows`（空结果本身合法，与齐全判据 `empty_ok` 区分）；`backfill_unit`（`day` / `trading_day` / `code_batch` / `range`）；`ledger_source`（是否按日镜像台账自愈）；`min_schema_version`（数据可用最低 schema 版本，如 `limit_pool` 跌停池门槛）；`auto_backfill`（是否纳入自动补齐缺省集合；`AUTO_BACKFILL_DATASETS` 仅作显式覆盖）
  - 契约与 `DATASETS` / `READ_SPECS` / `WRITE_SPECS` 及展示元数据在服务启动时断言一致，形状枚举/日期语义不符直接报错
- GET  /datasets/{name}　［已实现］　读规范数据
  - 查询参数：`date`（精确日）/ `start` / `end`（区间，含端点）；`code`（单码）/ `codes`（逗号分隔多码）；`board`（securities 专用）/ `status`（limit_pool 专用）；`limit`（默认 200，最大 5000）/ `offset`（默认 0）
  - 返回 `{dataset, rows, total, limit, offset}`；排序固定（securities 按 code；minute_bars 按 date、code、ts；其余按 date、code 升序）
  - 日期参数须为合法 `YYYY-MM-DD`，否则 400
- POST /uploads　［已实现·T-107］　multipart 上传通达信文件（`.day` / `.lc1` / `.lc5` / `.zip`），表单字段 `files`（可多个）、`overwrite`；单次请求上限 4GB，ZIP 解压上限 12GB / 3 万个文件；创建 `import_jobs` 后台解析写库，返回 `{id, status, files_total, ignored}`；导入结束（含 partial）后按本次涉及日期从规范表回写 `dataset_days` 的 success 行与实际行数（`daily_bars` / `minute_bars`），数据健康页与数据库一致；回写失败记入作业明细 `ledger_error` 且作业标 partial
- GET /transfer/export　［已实现·本次］　查询参数 `dataset`（`minute_bars` / `daily_bars`）、`start` / `end`（YYYY-MM-DD，含端点）；返回规范列顺序的 gzip CSV（`.csv.gz`，含表头，`Content-Disposition` 文件名 `{dataset}_{start}_{end}.csv.gz`），用于跨服务器补数；主应用代理为 `GET /api/datasource/export` 并原样流式返回
- POST /transfer/import　［已实现·本次］　multipart 表单 `dataset`（`minute_bars` / `daily_bars`）、`overwrite`（默认 false 只补缺，true 覆盖已有）、`file`（对应导出 gzip CSV）；校验表头与 gzip 完整性，通过临时 staging 表按主键幂等写入（`minute_bars` `(code, ts)`，`daily_bars` `(date, code)`，日线写入前确保年份分区存在），导入后回写涉及日期的 `dataset_days` success 行与实际行数；返回 `{dataset, overwrite, rows_read, rows_written, rows_skipped, dates, min_date, max_date}`；表头不匹配/文件损坏/无数据行 400 `invalid_export_file`；主应用代理为 `POST /api/datasource/import`，单次上传上限 4GB
- GET /uploads?limit=　［已实现·T-107］　最近导入作业（默认 20，上限 200，id 倒序）
- GET /uploads/:id　［已实现·T-107］　单个导入作业的进度、统计与逐文件明细；不存在 404
- POST /datasets/{name}/fetch　［已实现］　触发采集并写库，body 只含数据集参数（不含源名）
  - 采集前置校验（T-92）：带单日 `date`、无 `codes` 的整日请求先按 canonical 实际数据判断是否已齐（门槛 `max(min_rows, coverage_of 行数 × coverage_ratio)`；`minute_bars` 以「不同代码数」计），已齐直接返回 `{skipped:"already_complete", existing_rows, rows_written:0}`，**不请求上游、不写 `fetch_runs`**
  - 强制重采（T-92）：body 加 `"force": true` 跳过前置校验，先读旧范围数据、拉新、做完整性校验（整日请求要求达到完整性门槛，否则判 `invalid_data` 且**不删除旧行**），通过后在同一事务内替换该范围并返回 `diff:{added, updated, deleted}`（同时写入 `fetch_runs.diff_json`）；快照与变更点数据集（`securities`/`free_float`）不走替换，只做 upsert
  - `minute_bars` 必须携带 `codes` 批次（建议每批 ≤50 只），服务按 `date` / `start`+`end` 逐股取上游 1 分钟历史并幂等 upsert；缺 `codes` 返回 400 `invalid_params`
  - 编排：串行执行（进程内锁，禁止并发压上游）→ 按源优先级与熔断状态选源回退 → 校验 → 幂等 upsert → 写 `fetch_runs`；返回 `{dataset, run_id, rows_written, schema_version, elapsed_ms, meta}`，不含源名
  - 多源回退：按优先级逐个尝试源，失败或校验不通过则回退下一源；回退链（每个源的 outcome/code）记入 `fetch_runs.attempts`（JSON）与返回的 `meta.attempts`，可追溯最终使用的 `source`
  - 幂等：按各表主键 upsert（securities 按 code；minute_bars 按 `(code, ts)`；其余按 date+code），重复触发不产生重复行，行内容与 `fetched_at` 更新（`minute_bars` 无逐行 `fetched_at`）
  - 校验兜底：空结果、数值全零、条数相对同数据集同参数上一次 success 骤降（< 50%）判 invalid，只写运行记录、不写数据；所有源均失败/无效时接口返回 502 `all_sources_failed`
  - 失败：上游/参数错误写 `failed` 运行记录并返回结构化错误；成功写 `success` 并记录 `rows_fetched`、`source`、原始响应截断（≤4000 字符）
  - 缺必选参数或未知参数返回 400；数据集无可用源返回 503
  - 调试钉源：仅当 `DATASOURCE_ALLOW_PIN_SOURCE=1` 时接受 body 里的 `source`（调试专用，绕过回退与熔断，正式读取路径不使用）；未开启时携带 `source` 返回 400
- 错误体统一 `{error, code}`；未知数据集 404，参数非法 400，无可用源 503，上游失败/校验未通过/全源失败 502

#### 主应用代理（Go，`/api/datasource/*`）［已实现］
主应用只做只读镜像与代理，不选源、不改写数据集契约。配置项 `DATASOURCE_URL`（后端环境变量，如 `http://datasource:8090`）；为空时相关接口统一返回 503 `datasource_unavailable`，不阻断主应用其余功能。
- GET  /api/datasource/capabilities　［已实现］　透传服务 `/capabilities`
- GET  /api/datasource/routing　［已实现］　透传服务 `/routing`
- POST /api/datasource/collect　［已实现］　body `{dataset, date?}`；对单个数据集执行一次正常采集（不透传 `force`，已齐时返回 `skipped:"already_complete"`）；快照数据集（如 `securities`）忽略 `date`，只刷新当日快照并回写快照台账；按日数据集透传 `date`；返回 `{dataset, run_id, rows_written, schema_version, skipped?, diff?}`；未知数据集 400，服务不可达 503。数据健康页「采集快照」与数据集详情页快照采集走此入口，不启动整轮调度采集
- POST /api/datasource/recollect　［已实现·T-92］　body `{dataset, date}`；对单数据集单日强制重采（透传服务 `force:true`），返回 `{dataset, run_id, rows_written, schema_version, skipped?, diff?}`；成功后会立即触发一次完整台账自愈；参数非法 400，服务不可达 503
- GET  /api/datasource/datasets　［已实现］　透传服务 `/datasets`
- GET  /api/datasource/metadata　［已实现·T-119］　透传服务 `/metadata`（数据集/字段/诊断源名展示元数据）
- GET  /api/datasource/runs　［已实现］　读 `datasource.fetch_runs`，查询参数 `dataset` / `status` / `from` / `to`（均可选，`from`/`to` 为 `YYYY-MM-DD` 含端点）/ `limit`（默认 50，上限 500）；返回运行记录数组，按 id 倒序（含 `attempts`、`raw_payload`）；`from`/`to` 非法返回 400 `invalid_params`
- GET  /api/datasource/runs/{id}　［已实现］　读单条运行记录；非法 id 400，不存在 404
- GET  /api/datasource/data/{dataset}　［已实现］　代理服务 `/datasets/{name}` 只读浏览，透传 `date/start/end/code/codes/board/status/limit/offset`；返回 `{dataset, rows, total, limit, offset}`；上游错误码与状态原样透传（未知数据集 404、参数非法 400）
- GET  /api/datasource/coverage　［已实现］　读 `datasource.dataset_days` 返回每数据集覆盖摘要，查询参数 `days`（近 N 个交易日，默认 7，范围 1–30）。返回 `{datasets:[{dataset, snapshot, status, latest_date, earliest_date, days, no_data_days, recent_missing, last_success_at, last_attempt_at, last_error_code, last_error_date, unresolved_failed, acknowledged_failed, expired_failed, snapshot_date, snapshot_rows, snapshot_added, snapshot_retired}]}`；`status` 为 `ok` / `missing` / `failed` / `no_data`；`days` 只计有数据的成功日，`no_data_days` 计上游确无数据日（两者都不计入 `recent_missing`）；近 N 天缺口由后端按内置交易日历计算；服务不可达 503 `datasource_unavailable`。T-76：`failed` 仅由「未确认且在关注窗口内」的失败触发（T-92 起窗口为 15 个自然日）（`unresolved_failed - expired_failed > 0`）；`last_error_code` / `last_error_date` 取窗口内未确认失败中最近一条，不再取任意状态的最近尝试；`acknowledged_failed` 为已人工确认的失败日数。T-77：快照数据集（`snapshot=true`）不参与按日缺口判断，`recent_missing` 恒空，状态只按快照新鲜度判定——无成功快照或最近快照早于最近交易日为 `missing`，有窗口内未确认失败为 `failed`，否则 `ok`；`snapshot_date` / `snapshot_rows` 为最近一次成功快照的日期与活跃票数，`snapshot_added` / `snapshot_retired` 为该次快照的新增与退市票数
- GET  /api/datasource/coverage/{dataset}/snapshot　［已实现］　返回快照数据集最近一次快照的新增/退市明细：`{dataset, date, added:[{code,name}], retired:[{code,name}]}`；非快照数据集或未知数据集 400 `invalid_params`，从未成功快照时 `date` 为空、两个数组为空，服务不可达 503
- GET  /api/datasource/coverage/{dataset}/failures　［已实现］　返回该数据集全部失败日，按确认状态分组：`{dataset, cutoff, unresolved:[{date, error_code, last_attempt_at, acknowledged_at, ack_note, expired}], acknowledged:[...]}`；`cutoff` 为关注窗口起点，`date < cutoff` 的未确认失败 `expired=true`（视为历史）；未知数据集 400 `invalid_params`，服务不可达 503
- POST /api/datasource/coverage/{dataset}/ack　［已实现］　body `{date?, note?}`；带 `date` 时确认该日失败，省略 `date` 时确认该数据集当前全部未解决失败；重复确认幂等。返回更新后的该数据集覆盖摘要（同 coverage 数组元素结构）；未知数据集/非法日期 400 `invalid_params`，该日不是失败台账 404 `not_found`，服务不可达 503
- DELETE /api/datasource/coverage/{dataset}/ack/{date}　［已实现］　撤销该日的确认（`acknowledged_at`/`ack_note` 置空），返回更新后的覆盖摘要；该日不是失败台账 404 `not_found`，未知数据集/非法日期 400 `invalid_params`
- POST /api/datasource/uploads　［已实现·T-107］　multipart 流式代理到 datasource `/uploads`；请求体上限 4GB，超过返回 413；数据源错误码与状态透传；服务不可达 503
- GET /api/datasource/uploads　［已实现·T-107］　代理最近导入作业
- GET /api/datasource/uploads/:id　［已实现·T-107］　代理单个导入作业
- POST /api/datasource/test　［已实现］　body `{dataset, params}`，转发服务 `/datasets/{name}/fetch`，返回 `{dataset, ok, status, elapsed_ms, sample, count, schema_version, attempts, error, error_code, raw}`；上游非 200 作为结构化失败返回（`ok:false`），非桥接错误
- POST /api/datasource/backfill　［已实现］　body `{dataset, from, to, params?}`；创建后台回填作业并**立即**返回 202 与作业对象 `{id, dataset, status, from, to, params, total_units, done_units, failed_units, rows_written, current_unit, failed_unit_keys, error, created_at, started_at, finished_at, updated_at}`；区间为 `YYYY-MM-DD`（最多 1095 天）。`daily_bars` 作业按「区间 + 代码批」规划：`params.codes` 缺省为 `securities` 全市场，`params.batch_size` 缺省 60（限定 10–100），`total_units` 为批数；`corporate_actions` 同样按 `code_batch` 区间规划（`params.codes` 可指定代码，缺省 `securities`；按代码拉取后仅保留除权日落在区间内的实施分红送转，空结果合法）；`free_float` 为股本变更点模型，整段区间作为 1 个单元（`params={start,end}`），`total_units=1`；`limit_pool` / `suspension` 仅按交易日历展开交易日，`total_units` 为交易日数（区间内无交易日则 400 `invalid_params`）；其余数据集按自然日展开，`total_units` 为天数。作业在后台单 worker 串行执行，逐单元复用同一采集逻辑、每单元持久化进度，不与自动采集并发压上游；已有 pending/running 作业时返回 409 `backfill_in_progress`；区间/代码非法 400 `invalid_params`；`params` 中的内部键（`_` 前缀，如 `_codes`/`_batch_size`/`_retry_units`）不返回前端；`limit_pool` / `suspension` 单元遇到上游 `out_of_range` 视为「该日上游无数据」，记 `dataset_days.status=no_data` 并继续，不判作业失败
- GET  /api/datasource/backfill　［已实现］　查询参数 `limit`（默认 20，上限 200）；返回最近作业数组，按 id 倒序
- GET  /api/datasource/backfill/{id}　［已实现］　返回单个作业（轮询进度用）；非法 id 400，不存在 404
- POST /api/datasource/backfill/{id}/cancel　［已实现］　请求取消 pending/running 作业；取消在单元边界生效，已写数据保留；返回更新后的作业；作业不存在或已终态 404
- POST /api/datasource/backfill/{id}/retry　［已实现］　为已结束作业创建只重跑 `failed_unit_keys` 的新作业（202），新作业 `total_units` = 失败单元数；成功单元不重复抓取（主键幂等）；作业无失败单元或仍在 pending/running 时返回 400 `invalid_params`；已有活动作业 409 `backfill_in_progress`
- 作业终态：全部成功 `success`；部分失败 `partial`；全部失败或数据源不可达 `failed`；取消 `cancelled`。旧同步 `POST /api/datasource/backfill`（逐日阻塞返回）已删除
- GET  /api/datasource/auto-backfill　［已实现·T-85/T-120］　返回自动补齐状态 `{enabled, paused, window, window_active, units_today, max_units, lookback_days, range_days, max_attempts, datasets, excluded_datasets, unknown_override, explicit_override, active_job_id, active_dataset, active_status, active_unit, active_done, active_total, last_plan, last_run_at, next_run_at}`；`datasets` 缺省由契约 `auto_backfill=true` 按规范顺序派生，`AUTO_BACKFILL_DATASETS` 为显式包含覆盖，被排除的缺省项与未知项分别可见
- POST /api/datasource/auto-backfill/pause　［已实现·T-85］　暂停自动创建作业（不影响手动回填与已在跑的作业），返回最新状态
- POST /api/datasource/auto-backfill/resume　［已实现·T-85］　恢复自动补齐，返回最新状态
- POST /api/datasource/auto-backfill/run　［已实现·T-85］　忽略时间窗立即规划一次（仍受暂停、配额、活动作业限制），返回最新状态；无缺口或无配额时状态不变
- 代理层错误：服务不可达/非 200（非浏览透传）→ 503 `datasource_unavailable`

#### 个股搜索与详情（Go，`/api/stocks/*`）［已实现］
主应用直接只读 `datasource` schema 做 join，不新增采集、不改表结构。默认最新交易日（`daily_bars` 最大 date）。
- GET /api/stocks/search　［已实现］　查询参数 `q`（代码或名称，名称模糊匹配，如「京」命中多只）、`date`（可选，缺省最新交易日）、`limit`（默认 200，最大 500）；返回 `{date, rows:[{code, name, board, close, pct_chg, turnover, amount, free_float_mktcap, free_float_turnover, is_limit_up, is_failed_limit, is_suspended}]}`，按 `pct_chg` 降序；`q` 为空返回空列表；无当日 `daily_bars` 返回 422 `no_data`
- GET /api/stocks/{code}　［已实现］　查询参数 `date`（可选，缺省最新交易日）；返回单只个股详情 `{date, code, name, board, list_date, is_st, industry, open, high, low, close, pre_close, pct_chg, volume, amount, turnover, free_float_mktcap, free_float_turnover, limit_status, consecutive_count, suspension:{is_suspended, suspend_start, suspend_end, suspend_duration, reason, market, resume_date}|null}`；无该代码当日行情 404 `no_data`
- GET /api/stocks/{code}/bars　［已实现］　日 K 线只读查询，参数 `from` / `to`（可选，`YYYY-MM-DD`，缺省不设限）、`limit`（默认 1000，上限 2000，取最近 N 根）；返回 `{code, from, to, bars:[{date, open, high, low, close, pre_close, pct_chg, volume, amount, turnover}]}`，按日期升序；参数非法 400 `invalid_params`；无数据返回空数组（不是 404）；只读 `datasource.daily_bars`，不推算缺失交易日
- `turnover` 为行情换手率（流通口径），`free_float_turnover` 为自由流通换手率（volume / free_float_shares × 100），两者分别命名；`free_float_mktcap` 由当日 close × 最新变更点股本派生
- 值由前端格式化（% / 亿 / 万 / 手），接口只回原始数值与状态标记
- 前端个股详情弹窗：复用 `GET /api/stocks/{code}` 与 `/bars`，展示详情、日 K 线与区间切换；弹窗不改变当前页面与日期状态。首页大盘搜索、策略追踪命中票、涨跌停清单条目均打开该弹窗；原右侧 Sheet 抽屉已删除，`/stocks/:code` 独立页不保留；日 K 线初始按所选区间加载，用户用滚轮缩小或左移露出左侧空白（可见逻辑区间 `from < -6`）时自动以 `to=最早日期前一天`、`limit=500` 向前补载更早历史，最多连续 8 批，填补后按新增根数平移视口保持当前画面，回到数据起点后停止；切换股票或区间时丢弃在途结果

#### 指数行情（Go，`/api/indices/*`）［已实现·T-139］
公开只读接口，直接读取 `datasource` schema 的指数表，不要求登录：
- GET /api/indices　返回 `{date, indices:[{symbol, name, market, sort_order, price, pre_close, open, high, low, pct_chg, volume, amount, quote_time?, date}]}`；清单取 `datasource.indices` 最新日期；每项优先取最新 `index_quotes`，无快照时回退最新 `index_daily_bars` 收盘；无数据时 `indices:[]`
- GET /api/indices/:symbol/bars?period=daily|minute&from=&to=&limit=　`period` 缺省 `daily`；`from/to` 为 `YYYY-MM-DD` 可选（from ≤ to），`limit` 1..2000 缺省 500（取最近 N 根后按时间升序返回）；返回 `{symbol, period, bars:[{date, ts?, open, high, low, close, pre_close?, pct_chg?, volume, amount}]}`；`daily` 的 `amount` 可为 `null`，`minute` 带 `ts`（+08:00 ISO8601）；参数非法 400 `invalid_params`，未知指数 404 `not_found`

#### 大盘全景（Go，`/api/market/*`）［已实现］
主应用直接只读 `datasource` schema 聚合，不新增采集、不改表结构。默认最新交易日（`daily_bars` 最大 date）。
- GET /api/market/overview　［已实现］　查询参数 `date`（可选，缺省最新交易日）；返回当日大盘全景 `{date, up, down, flat, suspended, limit_up, limit_down, limit_down_from_pool, up_buckets:[{label,count}], down_buckets:[{label,count}], suspended_stocks:[{code,name,reason,suspend_start,resume_date}], limit_up_stocks:[{code,name,board,pct_chg,consecutive_count,industry,reason,limit_type}], limit_down_stocks:[...], coverage:{bars,expected,bars_ratio,limit_pool_rows,limit_pool_ready,suspension_rows,bars_fetched_at,pool_fetched_at,complete}}`；`coverage` 用于前端提示数据是否完整（日线覆盖不足或池未采集时只统计已采集个股）；无当日 `daily_bars` 返回 422 `no_data`
- GET /api/miniprogram/overview ［已实现·T-132］　需登录；小程序首页精简聚合 `{date, market:{date,up,down,flat,suspended,limit_up,limit_down,limit_down_from_pool,coverage_complete,bars_ratio}, metrics_date, metrics:[StrategyMetric]}`；`date` 可选（缺省最新交易日），无当日 `daily_bars` 返回 422 `no_data`，`date` 非法 400 `invalid_params`
- GET /api/miniprogram/public/overview ［已实现·T-133］　公开；游客首页精简聚合 `{date, market:{date,up,down,flat,suspended,limit_up,limit_down,limit_down_from_pool,coverage_complete,bars_ratio}}`，不返回个人策略指标；date 参数规则同 overview
- GET /api/miniprogram/public/market ［已实现·T-133］　公开；语义同 `GET /api/market/overview`（含涨跌停/停牌名单与覆盖信息）
- GET /api/miniprogram/public/stocks/search、GET /api/miniprogram/public/stocks/:code、GET /api/miniprogram/public/stocks/:code/bars ［已实现·T-133］　公开；语义分别同 `/api/stocks/*`，只读公共行情，不含个人数据
- GET /api/miniprogram/public/dates?limit= ［已实现·T-133］　公开；返回 `{dates:[{date,bars}], earliest, latest, total, reference_rows}`：读取 `datasource.dataset_days` 台账（`dataset=daily_bars AND status=success AND rows>0`），仅列有日线数据的交易日（按日期倒序，limit 1..1000 缺省 500），`bars` 为当日日线行数，`total` 为历史有数据交易日总数，`reference_rows` 为当前活跃证券数，用于前端日期选择器仅提供有数据日期并提示覆盖较少的交易日；limit 非法 400 `invalid_params`
  - 涨跌停清单与计数同源：清单由统计涨跌停的同一根 `daily_bars` 循环产出，`limit_up_stocks.length === limit_up`、`limit_down_stocks.length === limit_down`；排序：涨跌幅档位（北交所 30% > 创业板/科创板 20% > 主板 10%）优先，同档位内按 `consecutive_count` 降序，最后才比精确涨跌幅（涨停降序、跌停升序）；`consecutive_count` 仅在涨停池/跌停池提供该行时有值，价格推算的跌停为 `null`；`industry` 优先取 `limit_pool.industry`（上游池自带），为空时回退 `securities_industry`；`reason` / `limit_type` 来自 `limit_reason`（无采集或上游无原因时为空串）
  - 涨跌家数：按 `daily_bars.pct_chg` 正/负/零统计；停牌股当日无行情，计入 `flat`，并单独计入 `suspended`
  - 涨停家数：取 `limit_pool.status='limit_up'` 的代码集合（只统计当日有 `daily_bars` 的代码；日线未齐时 `coverage.complete=false`，前端提示涨跌停名单少于全市场）
- 采集前置（T-106 修复）：`daily_bars`、`limit_pool`、`limit_reason` 的带 `date` 请求在当日 15:05（Asia/Shanghai）之前、或日期在未来时返回 `not_ready`，不请求上游、不写库；自动补齐只规划「已收盘」的交易日（15:05 前使用前一交易日），避免把上一交易日的池写入当天
  - 跌停家数：优先取 `limit_pool.status='limit_down'` 的代码集合（仅当该日池数据由含跌停池的 `schema_version >= 3` 写入时）；无池数据或仅有旧版池数据时回退按板块涨跌停比率（北交所 30%、创业板/科创板 20%、主板 10%，主板 ST 同样 10%）反推跌停价（四舍五入到分），收盘价触及即计，并以 `limit_down_from_pool=false` 说明是推算值
  - 涨跌幅分布：左闭右开分桶 `0-3/3-5/5-7/7-10/>10`，`>10` 含涨停；涨幅分布末位附「平」桶（= `flat` 家数）；跌幅分布用涨跌幅绝对值同规则分桶
  - 停牌判定复用 `suspension` 数据集，不从日线推断

### 通用约定
- 错误响应统一为 `{ "error": "...", "code": "..." }`；权益错误：数量超限 403 `quota_exceeded`（附 `feature`、`plan`、`limit`、`used`），范围/功能需会员 403 `membership_required`（附 `feature`、`plan`、`limit`、`required_plan:"pro"`），积分不足 400 `insufficient_points`；支付错误：`payment_disabled`(403)、`payment_platform_disabled`(403)、`payment_not_configured`(503)、`wechat_identity_required`(400)、`payment_provider_failed`(502)、`invalid_state`(409)、`payment_mismatch`(400)、`redemption_invalid`(400)、`redemption_expired`(400)
- 跨域（CORS）：后端全局中间件处理浏览器跨域；默认允许来源 `https://ceyan.ccwu.cc`、`http://ceyan.ccwu.cc`、`http://localhost`、`http://127.0.0.1` 及本地开发端口 `5173/10086`，可通过 `CORS_ALLOWED_ORIGINS`（逗号分隔）追加；对允许来源回显 `Origin` 并返回 `Access-Control-Allow-Credentials: true`、`Access-Control-Allow-Methods: GET, POST, PUT, DELETE, OPTIONS`、`Access-Control-Allow-Headers: Authorization, Content-Type`、`Access-Control-Max-Age: 600` 与 `Vary: Origin`；`OPTIONS /*` 返回 204；未授权来源不回显允许头；无 `Origin` 的原生小程序请求不受影响
- 冲突响应（409）需在 body 中携带足够前端做决策的上下文（如已有记录的 id 与关键数字）
