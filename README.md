# 交易复盘

一套自托管的交易复盘服务：策略回顾、每日指标、复盘记录、数据源管理与定时调度。整体以 Docker Compose 编排，一条命令拉起前后端与数据库，长期运行、按需更新。

数据层 PostgreSQL 16；后端 Go；前端 React + Vite；数据采集由独立的 Python 数据源服务（FastAPI + akshare）承担。数据源服务独占写 `datasource` schema，主应用只读它，因此采集端升级或不可用都不会影响主应用读写。

规格与约定：`AGENTS.md` 入口；`docs/SPEC.md` 技术栈与数据/API；`docs/WORKFLOW.md` 协作流程；`docs/QUEUE.md` 任务队列；`docs/CHANGELOG.md` 变更记录；`docs/DATASETS.md` 数据集字段字典与上游映射。

## 架构与服务

| 服务 | 端口 | 技术栈 | 说明 |
|---|---|---|---|
| web | 80 | React + Vite + nginx | 前端；`/api` 反代到 `api:8080` |
| api | 8080 | Go | 主应用。策略、指标、复盘、排程；只读 `datasource` schema |
| datasource | 8090 | Python + FastAPI + akshare | 数据采集；独占写 `datasource` schema |
| db | 5432 | PostgreSQL 16 | 库名/用户/密码均为 `record` |

单用户、无注册。访问 http://localhost 用 `INITIAL_USERNAME`（缺省 `admin`）和 `INITIAL_PASSWORD` 登录。首次启动自动建库表、建 `datasource` schema，无需手动初始化。

## 启动

需要 Docker 与 Compose v2。必须设置 `INITIAL_PASSWORD`，否则 api 拒绝启动。

```bash
export INITIAL_PASSWORD=change-me
docker compose up -d --build
```

首次会构建镜像，之后直接用已有镜像启动即可。查看状态与日志：

```bash
docker compose ps
docker compose logs -f
```

## 更新与构建策略

镜像采用分层缓存：依赖清单（`go.mod`/`requirements.txt`/`package*.json`）与源码分开复制，只有改动的那一层会重建，其余命中缓存。因此**日常使用无需反复全量编译**。

```bash
# 只改了某服务的代码：只重建该服务
docker compose build api
docker compose up -d

# 改了依赖清单：对应服务的依赖层会重建，其余仍缓存
docker compose build datasource

# 仅重启，不重建镜像
docker compose up -d
```

不加 `--build` 时 `docker compose up` 复用现有镜像，不会触发编译。只有带了 `--build` 或某服务镜像不存在时才会构建。

## 数据持久化

数据存放在卷或绑定挂载中，与镜像、容器生命周期无关。重建镜像或重启容器都不会影响数据。

| 内容 | 位置 | 类型 |
|---|---|---|
| 全部业务数据与已采集的数据 | `pgdata` 命名卷 | named volume |
| 数据库备份（保留 14 天） | `./backups` | bind mount |
| 免费流通 CSV（手动导入） | `./services/datasource/data` | bind mount |

`docker compose down` 只删容器和网络，保留卷，数据安全。**唯一会丢失数据的是删除卷**：

```bash
# 停服务，保留数据
docker compose down

# 连同命名卷一起删除，数据库（含已采集数据）全部清空
docker compose down -v
```

同理，不要对 `pgdata` 执行 `docker volume prune`。

## 定时调度

api 在每个交易日收盘后自动执行「采集全市场数据 + 计算自动选股指标」，结果写入 `datasource` schema 和用户 schema 的策略指标。相关环境变量可在 `.env` 或 `docker compose` 环境中覆盖；缺省值以 `docs/SPEC.md`「定时调度」为准（compose 留空时由后端内置缺省接管）：

| 变量 | 缺省 | 说明 |
|---|---|---|
| `SCHEDULE_ENABLED` | `true` | 关闭后不自动触发，仍可在页面手动执行 |
| `SCHEDULE_TIME` | `15:30` | 交易日到达该北京时间后开始当日自动会话 |
| `SCHEDULE_DEADLINE` | `23:00` | 当晚截止时间；到截止仍不齐则标记需人工关注并停止重试 |
| `SCHEDULE_RETRY_INTERVAL_SECONDS` | `900` | 每轮重试间隔（秒） |
| `SCHEDULE_DATASETS` | 空（按数据源契约 `default_scheduled`） | 显式覆盖采集集合；被排除的应采集数据集会在启动日志与 `/api/schedule/config` 可见 |
| `TZ` | `Asia/Shanghai` | 容器时区；排程按北京时间计算，与宿主机时区无关 |

页面「定时调度」可查看每次执行的状态与各步骤结果，失败可一键重试。

## 环境变量

| 变量 | 适用 | 缺省 | 说明 |
|---|---|---|---|
| `INITIAL_PASSWORD` | api | 无（必填） | 首次建用户的密码；已有密码后重启忽略 |
| `INITIAL_USERNAME` | api | `admin` | 首次建用户的用户名 |
| `DEFAULT_USER_ID` | api | `1` | 首次建 schema 的归属用户 |
| `SESSION_SECRET` | api | compose 内为 `compose-session-secret`；二进制未设时随机生成 | 会话签名密钥；对外部署建议显式设置 |
| `DATABASE_URL` | api / datasource | 见 compose | PostgreSQL 连接串 |
| `DATASOURCE_URL` | api | 见 compose | 数据源服务地址；缺失时采/选股不可用，其余功能正常 |
| `BACKUP_DIR` | api | `/backups` | 备份输出目录 |
| `TZ` | api / datasource | `Asia/Shanghai` | 容器时区 |
| `SCHEDULE_*` | api | 见上节 | 定时调度 |
| `DATASOURCE_SCHEMA` | datasource | `datasource` | 写入的 schema |
| `FREE_FLOAT_CSV_DIR` | datasource | `/app/data/free_float` | 免费流通 CSV 目录 |

## 备份与恢复

api 每小时对数据库做一次 `pg_dump`，每天保留一份、最多 14 天，落在 `./backups/record-YYYY-MM-DD.sql`。恢复示例：

```bash
docker compose exec -T db psql -U record -d record < backups/record-2026-12-03.sql
```

## 数据源服务说明

独立进程，Python + FastAPI + akshare，独占写 PostgreSQL `datasource` schema。对外只暴露「数据集」契约（`securities` / `daily_bars` / `limit_pool` / `free_float` / `suspension`），不暴露上游数据源名称；新增数据源只增加适配器。运行时为 CPython 3.14，依赖锁定在 `services/datasource/requirements.txt`。

健康检查：

```bash
curl -sS http://127.0.0.1:8090/healthz
```

免费流通数据首选东方财富 F10 HTTP 数据源；当该源不可用时可回退到 CSV 手动导入，把文件放进 `./services/datasource/data/free_float/` 即可。

## 本地开发（不走 Compose）

需本机已有 PostgreSQL 16，库名/用户/密码均为 `record`。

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

前端开发服务器默认把 `/api` 转到 `http://localhost:8080`。数据源服务：

```bash
cd services/datasource
uv venv --python 3.14 .venv
uv pip install --python .venv -r requirements.txt
DATABASE_URL=postgres://record:record@127.0.0.1:5432/record?sslmode=disable ./run.sh
```

缺省监听 `:8090`。未启动数据源服务时，采集与自动选股不可用，其余功能正常。

## SQLite 迁移

若仍有旧的 `data.db` 快照：

```bash
./scripts/migrate-sqlite.sh
```

迁移前脚本会对 SQLite 做只读快照，放在 `backups/`（已 gitignore）。
