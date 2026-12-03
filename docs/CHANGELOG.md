# CHANGELOG · 迭代变更记录

> 最后更新：2026-12-02 ｜ 只增不改，最新记录在最上方。
> 记录格式：`日期 ｜ 任务ID：名称 ｜ 改动文件 ｜ 验收结果 ｜ 已知问题 ｜ 契约变更（如有）`
> 超过约 300 行时，把更早的记录按年归档到 docs/archive/。

## 2026-12

- 2026-12-02 ｜ T-49：数据集通用 API ｜ services/datasource/app/{api_datasets,catalog,store,config,main}.py、docs/SPEC.md ｜ 验收通过 ｜ 读取仅覆盖已入库数据，持久化在 T-50 ｜ 新增 GET /datasets（四数据集+可采集/可读参数）、GET /datasets/{name}（日期范围/代码/board/status/分页，固定排序）、POST /datasets/{name}/fetch（body 仅数据集参数，响应不含源名）；统一错误体 {error,code}，未知数据集404/参数非法400/无可用源503/上游失败502；调试钉源需 DATASOURCE_ALLOW_PIN_SOURCE=1
- 2026-12-02 ｜ T-48：自由流通市值数据源适配器 ｜ services/datasource/app/{provider/{eastmoney_freefloat,csv_freefloat}.py,providers.py,config.py}、docker-compose.yml、.gitignore、docs/SPEC.md、docs/DATASETS.md、docs/archive/datasets/free_float-2026-12-02.json ｜ 验收通过 ｜ 东财 F10 单交易日快照仅覆盖当日有收盘价的可交易标的；CSV 通道不产市值（无收盘价） ｜ free_float 数据集 schema_version=2；新增 eastmoney_ff（HTTP 优先，FREELIQCI_SHARES 自由流通股本 + RPT_VALUEANALYSIS_DET 当日 close 派生市值）与 csv_free_float（目录 CSV 区间导入，兜底）两适配器；口径严格区分自由流通与普通流通（600000 12.44B vs 33.3B）；非交易日/低于健全下限 500 行判 out_of_range；新增 FREE_FLOAT_CSV_DIR 配置
- 2026-12-02 ｜ T-47：akshare 适配器：涨停池与炸板 ｜ services/datasource/app/provider/akshare_provider.py、docs/SPEC.md、docs/DATASETS.md、docs/archive/datasets/limit_pool-2026-12-02.json ｜ 验收通过（用户授权自检通过即收尾） ｜ 涨停池无涨停价（由涨跌幅反推前收计算）、炸板池无连板数（留空）；上游仅覆盖近期交易日 ｜ limit_pool 数据集 schema_version=1 落地；新增 limit_price(pre_close, board) 集中式涨停价函数（主板10%/创业科创20%/北交所30%）；涨停池→limit_up、炸板池→failed；空结果按 out_of_range；实测 2026-12-02 涨停85+炸板29，连板数与上游逐一比对一致
- 2026-12-02 ｜ T-46：akshare 适配器：证券基础与日线 ｜ services/datasource/app/{provider/akshare_provider.py,providers.py}、docs/SPEC.md、docs/DATASETS.md、docs/archive/datasets/{securities,daily_bars}-2026-12-02.json ｜ 验收通过 ｜ 东财 push2 行情接口存在 IP 限流，故日线默认走新浪、东财为备源 ｜ securities/daily_bars 两数据集 schema_version 升为 2；SECURITIES 走沪(主板/科创板)+深(A股列表)+京四接口聚合，board 按接口/板块/前缀映射，ST 由名称判定，实测 5583 支；DAILY_BARS 新浪主源+东财备源，30s 超时重试一次，pre_close 链式推导、pct_chg 计算、volume/turnover 单位统一；结构化错误 rate_limited/out_of_range/invalid_params/unsupported_dataset
- 2026-12-02 ｜ T-45：Provider 端口与能力矩阵 ｜ services/datasource/app/{provider/{base,registry,__init__}.py,providers.py,main.py}、docs/SPEC.md ｜ 验收通过 ｜ 适配器尚未注册，能力矩阵暂为空 ｜ 新增 Provider 端口（name/capabilities/fetch）、ParamSpec、FetchResult、结构化错误码（unknown_dataset/unsupported_dataset/out_of_range/invalid_params/unknown_source）；ProviderRegistry 按数据集聚合与能力矩阵；新增 GET /capabilities 诊断端点；SPEC 记录端口签名与能力矩阵表；选源与回退逻辑留 T-51
- 2026-12-02 ｜ T-44：规范数据集与运行记录表 ｜ services/datasource/app/{schema.sql,db.py}、docs/SPEC.md、docs/DATASETS.md、AGENTS.md ｜ 验收通过 ｜ 上游映射待 T-46/47/48 实测补全 ｜ 新增 datasource schema 五表（securities/daily_bars/limit_pool/free_float/fetch_runs）与 11 索引，幂等建表；SPEC 补全五表字段与约束；新建 docs/DATASETS.md 字段字典+上游映射+变更记录（各数据集 schema_version 1 起）；AGENTS 索引收录 DATASETS
- 2026-12-02 ｜ T-43：数据源服务骨架与 SPEC 登记 ｜ services/datasource/**（app/config、app/db、app/main、requirements.txt、.python-version、run.sh、Dockerfile、.gitignore）、docs/SPEC.md、docker-compose.yml、README.md ｜ 验收通过 ｜ 系统 Python 3.11.2 低于最新 akshare 要求（≥3.11.5），改用 uv 安装 CPython 3.14.10 建独立 venv ｜ 新增独立 datasource 服务（FastAPI + akshare，端口 8090），独立于 Go 主应用；Python 3.14.10 + akshare 1.20.73 + fastapi 0.165.0 + uvicorn 0.55.0 + pydantic 2.14.4 + psycopg 3.3.9；新增 GET /healthz；新增 datasource schema（全局共享，主应用只读）；compose 新增 datasource 服务
- 2026-12-02 ｜ T-42：网格补齐与工具栏批量写指标 ｜ frontend/src/pages/MetricsChart.tsx ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更；桌面两列各自独立向下排、矮侧不再留白；工具栏指标改为独立持久状态 chart.globalMetrics，只批量写入全部策略，不随分组回写；删除交集/mixed 逻辑
- 2026-12-02 ｜ T-41：策略图标题下数据条 ｜ frontend/src/pages/MetricsChart.tsx ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更；策略名下一行右对齐数据条（日期+周几、涨停、炸板、封板率当日·均及均值对最新日升降、高于/等于/低于阈值天数、共N天），Tooltip 激活驱动、只带动本组；名称优先显示不被说明挤占；全览同款
- 2026-12-02 ｜ T-40：近两月改为从今天回推两个月 ｜ frontend/src/{lib/date.ts,pages/MetricsChart.tsx}、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更；近两月 from=今天减 2 自然月对齐交易日；本月/近两月有记录则收束到窗口内首尾，无记录仍用日历区间；全部无记录时为日历起点至今天
- 2026-12-02 ｜ T-39：策略级指标勾选 ｜ frontend/src/pages/MetricsChart.tsx ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更；每组图自选指标，按策略 id 持久化；工具栏保留统一指标（公共勾选）；缺省封板率
- 2026-12-02 ｜ T-38：策略图表可调整顺序 ｜ docs/SPEC.md、internal/{db/schema.sql,model,repository,service,handler}、frontend/src/{api/strategies.ts,components/strategy-manage-dialog.tsx,pages/MetricsChart.tsx} ｜ 验收通过 ｜ 本环境不能删除文件，frontend/src/lib/strategy-order.ts 已掏空且无引用 ｜ strategies 增加 sort_order；新增 PUT /api/strategies/reorder；GET /api/strategies 按 sort_order、id 升序并返回 sort_order
- 2026-12-02 ｜ T-37：图表区间本月 / 近两月 / 全部 ｜ frontend/src/{lib/date.ts,pages/MetricsChart.tsx}、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更；快捷项改为本月/近两月/全部，无 URL 时默认近两月出图

## 2026-11

- 2026-11-17 ｜ 修复：api 镜像 pg_dump 与 PG16 版本不匹配 ｜ Dockerfile、docs/SPEC.md ｜ 已修复 ｜ 无 ｜ 无 API 路径/参数变更；api 镜像改装 postgresql-client-16，避免 pg_dump 15 dump 16 失败
- 2026-11-17 ｜ T-35：核心指标条区间均值 ｜ frontend/src/{components/today-stats.tsx,pages/MetricsChart.tsx} ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更；封板/炸板格增加图表区间+勾选策略的摸板加权均值
- 2026-11-17 ｜ T-34：交易日历完整版 ｜ internal/calendar/{calendar.go,holidays.go}、internal/handler/handler.go、frontend/src/{api/calendar.ts,lib/date.ts,components/date-picker.tsx,components/metrics-entry-dialog.tsx,pages/MetricsChart.tsx,pages/ReviewNotes.tsx,App.tsx}、docs/SPEC.md ｜ 验收通过 ｜ 2027 按国务院放假通知推导、待交易所公告；2028 按放假办法+票交所预设；年/月改为弹层内按钮面板（暗色下原生 select 白底） ｜ 新增 GET /api/calendar?from=&to=；日期体系切到内置 A 股交易日历（2020-01-01～2028-12-31）
- 2026-11-16 ｜ T-33：单用户登录门禁 ｜ internal/{auth/auth.go,db/db.go,handler/handler.go}、main.go、go.mod、Dockerfile、docker-compose.yml、README.md、docs/SPEC.md、frontend/src/{App.tsx,pages/Login.tsx,api/auth.ts,lib/http.ts,components/connection-banner.tsx,vite.config.ts} ｜ 验收通过 ｜ 无 ｜ 新增 POST /api/login、POST /api/logout、GET /api/me；users 增加 username、password_hash；Cookie 鉴权替换 DEFAULT_USER_ID 直通；不开放注册
- 2026-11-16 ｜ T-32：图表策略名旁简述 ｜ frontend/src/pages/MetricsChart.tsx、README.md、docker-compose.yml ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更；README 补全 Compose 一键启动；三服务 restart: unless-stopped
- 2026-11-16 ｜ T-31：封板率/炸板率按摸板重算 ｜ internal/service/service.go、frontend/src/pages/ReviewNotes.tsx、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ 派生指标改摸板分母：seal_rate/break_rate = 涨停或炸板 / (涨停+炸板)；total_picks 不再作分母；无 API 路径/参数变更、无存库字段变更
- 2026-11-16 ｜ T-30：复盘默认预览 + 新建 ｜ frontend/src/{pages/ReviewNotes.tsx,lib/date.ts}、frontend/package.json、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ Markdown 栈增加 remark-breaks；无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-29：策略×指标分组小图 ｜ frontend/src/{pages/MetricsChart.tsx,components/date-picker.tsx,App.tsx,index.css,pages/ReviewNotes.tsx} ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-28：合并为策略回顾 ｜ frontend/src/{App.tsx,lib/nav.ts,pages/MetricsChart.tsx,pages/MetricsEntry.tsx,components/{today-stats,metrics-entry-dialog,strategy-manage-dialog}.tsx}、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更；模块划分改为策略回顾 + 复盘记录两导航；录入与策略 CRUD 改为页内弹窗；删除每日明细与独立 MetricsEntry 页
- 2026-11-16 ｜ T-27：删除/弃用代码必须清掉 ｜ docs/WORKFLOW.md ｜ 验收通过 ｜ 无 ｜ 无契约变更；编码规范新增：被替换实现须同一任务内删除
- 2026-11-16 ｜ T-26：source 字段前端展示 ｜ frontend/src/{api/metrics.ts,components/source-badge.tsx,pages/MetricsChart.tsx,pages/MetricsEntry.tsx}、internal/{db/schema.sql,model,repository}、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ GET /api/metrics 返回 source；strategy_id=all 当日任一条 auto 则聚合 source=auto
- 2026-11-16 ｜ T-25：空状态 / 加载 / 错误处理统一 ｜ frontend/src/{App.tsx,api,lib/http.ts,lib/notify.ts,components/{empty-state,skeletons,connection-banner,ui/empty,ui/skeleton},pages} ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-24：图表可读性强化 ｜ frontend/src/pages/MetricsChart.tsx ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-23：首屏核心指标条 ｜ frontend/src/{components/today-stats.tsx,pages/MetricsEntry.tsx,lib/date.ts} ｜ 验收通过 ｜ 基础交易日历为周一至周五，不含节假日 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-22：策略启用/停用 + 列表搜索 ｜ internal/{db/schema.sql,model,repository,service,handler}、frontend/src/{api/strategies.ts,pages/MetricsEntry.tsx,pages/MetricsChart.tsx}、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ strategies 增加 is_active；新增 PUT /api/strategies/:id/active
- 2026-11-16 ｜ T-21：图表时间范围快捷选择 ｜ frontend/src/lib/date.ts、frontend/src/pages/MetricsChart.tsx ｜ 验收通过 ｜ 基础交易日历为周一至周五，不含节假日 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-20：全策略汇总视图 ｜ internal/{repository,service}、frontend/src/{pages/MetricsChart,pages/ReviewNotes,api/metrics,lib/nav}.ts、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ GET /api/metrics 的 strategy_id=all 按日聚合
- 2026-11-16 ｜ T-19：数据备份与导出 ｜ internal/backup、internal/handler、internal/service、main.go、Dockerfile、docker-compose.yml、frontend/src/{App.tsx,components/export-menu.tsx}、docs/SPEC.md ｜ 验收通过 ｜ 无 ｜ 新增 GET /api/export/metrics.csv、GET /api/export/notes.md
- 2026-11-16 ｜ T-18：图表与复盘双向联动 ｜ frontend/src/pages/{MetricsChart,ReviewNotes}.tsx、frontend/src/lib/nav.ts ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-17：指标批量录入 ｜ frontend/src/pages/MetricsEntry.tsx ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-16：手机端响应式适配 ｜ frontend/src/App.tsx、frontend/src/pages/{MetricsChart,MetricsEntry,ReviewNotes}.tsx、frontend/src/components/{date-picker,ui/button,ui/input}.tsx、frontend/src/index.css、frontend/src/hooks/use-media-query.ts ｜ 验收通过 ｜ 无 ｜ 无 API 路径/参数变更、无数据结构变更
- 2026-11-16 ｜ T-15：多用户 schema 隔离 + 默认用户免登录 ｜ internal/auth、internal/db、internal/repository、internal/handler、internal/service、main.go、docker-compose.yml、docs/SPEC.md ｜ 验收通过 ｜ 本环境无 Docker，按 WORKFLOW C 用本机 PostgreSQL 15 等价验证；`docker compose up` 待有 Docker 的环境再跑 ｜ 新增 public.users 与 user_<id> schema 隔离；auth 中间件读 DEFAULT_USER_ID（缺省 1）；无 API 路径/参数变更
- 2026-11-16 ｜ T-14b：文档体系收缩与 SPEC 合并 ｜ AGENTS.md、docs/SPEC.md、docs/WORKFLOW.md、docs/QUEUE.md、docs/CHANGELOG.md（由 01–05、07 收缩；06 仅顶部追加后改名为 CHANGELOG） ｜ 待验收 ｜ 无 ｜ 文档体系收缩 7→4；修正 T-14 遗留的 01 文档脱节；规则从锁定制改为登记制；无 API 路径/参数变更、无表结构语义变更
- 2026-11-16 ｜ T-14：PostgreSQL 容器化 + repository 层迁移 ｜ docker-compose.yml、Dockerfile、frontend/Dockerfile、frontend/nginx.conf、internal/db、internal/repository、internal/service、main.go、go.mod、scripts/、docs/01、docs/02、docs/04、.gitignore ｜ 验收通过 ｜ pgloader 无法直接写入 GENERATED ALWAYS 列，导入时需短暂改为 BY DEFAULT 并在结束后 setval；本机需 Compose v2（1.29 的 http+docker 不可用） ｜ 无 API 路径/参数变更；数据层方言 SQLite → PostgreSQL；01 技术栈同步；04 增补执行冲突处理
- 2026-11-16 ｜ 文档体系重构 ｜ AGENTS.md、docs/01–07 ｜ 约定/数据/接口/进度/变更/待办分离 ｜ 无 ｜ 无契约变更
- （阶段 0–3 的记录按同格式补录在此下方）
