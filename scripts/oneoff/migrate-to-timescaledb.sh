#!/usr/bin/env bash
#
# 一次性版本迁移脚本：旧 PostgreSQL 库 → 当前 TimescaleDB HA 集群
# ============================================================================
# 这是一次性脚本，只用于「postgres:16 / 旧 Timescale 卷 → 新 HA 镜像」这次版本
# 变迁。迁移完成并确认数据无误后可以删除本文件；不要接入 compose、CI 或常设文档。
#
# 为什么不能直接复用旧数据目录：
#   - 旧卷挂载在 /var/lib/postgresql/data，新 HA 镜像的 PGDATA 是
#     /home/postgres/pgdata/data；
#   - 旧集群由 glibc 2.41（Debian trixie）以 en_US.utf8 创建，新镜像是
#     Ubuntu glibc 2.35 + C.UTF-8，直接复用会触发 collation 版本不一致，
#     文本索引可能失效；
#   - 两个镜像的 postgres uid 不同。
# 所以唯一干净路径是 dump → 新空库 → restore。
#
# 用法：
#   scripts/oneoff/migrate-to-timescaledb.sh --from-container record-db-old
#   scripts/oneoff/migrate-to-timescaledb.sh --from-dump backups/record-old.dump
#
# 前置条件：
#   1. 新 compose 已 `docker compose up -d db`，目标库是空的（没有 public/datasource 表）；
#   2. 旧库仍可访问（--from-container），或已有 custom 格式的 pg_dump（--from-dump）；
#   3. 磁盘留出 dump 体积（带分钟线约 40MB custom / 270MB plain）。
#
# 失败回滚：
#   旧卷/旧库全程只读，没有被修改。新库导入失败时：
#     docker compose down
#     docker volume rm <项目>_pgdata_ts      # 丢弃半成品新卷
#     docker compose up -d db                # 重新初始化空库，再来一次
#
# ============================================================================
set -euo pipefail

NEW_CONTAINER="${NEW_CONTAINER:-record-db-1}"
DB_USER="${DB_USER:-record}"
DB_NAME="${DB_NAME:-record}"
BACKUP_DIR="${BACKUP_DIR:-backups}"

SOURCE_CONTAINER=""
SOURCE_DUMP=""

usage() {
	sed -n '3,30p' "$0" | sed 's/^# \{0,1\}//'
	exit "${1:-0}"
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--from-container) SOURCE_CONTAINER="${2:-}"; shift 2 ;;
	--from-dump) SOURCE_DUMP="${2:-}"; shift 2 ;;
	--new-container) NEW_CONTAINER="${2:-}"; shift 2 ;;
	-h | --help) usage 0 ;;
	*) echo "unknown argument: $1" >&2; usage 1 ;;
	esac
done

say() { printf '\n==> %s\n' "$*"; }
die() {
	printf '\n[FAIL] %s\n' "$*" >&2
	exit 1
}

psql_new() { docker exec -i "$NEW_CONTAINER" psql -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" "$@"; }

# --- 0. 基本检查 ------------------------------------------------------------
command -v docker >/dev/null || die "docker not found"

say "检查目标容器 $NEW_CONTAINER"
docker inspect -f '{{.State.Running}}' "$NEW_CONTAINER" 2>/dev/null | grep -q true ||
	die "容器 $NEW_CONTAINER 未运行；先执行 docker compose up -d db"

if [[ -n "$SOURCE_CONTAINER" && "$SOURCE_CONTAINER" == "$NEW_CONTAINER" ]]; then
	die "--from-container 不能与目标容器相同"
fi

say "确认目标库为空（不允许覆盖已有数据）"
EXISTING=$(psql_new -tAc \
	"SELECT count(*) FROM information_schema.tables
	 WHERE table_schema IN ('public','datasource') AND table_type='BASE TABLE';")
if [[ "$EXISTING" != "0" ]]; then
	die "目标库已有 $EXISTING 张表，拒绝导入。
	新环境请先 docker compose down 并删除新卷后重来；
	只想覆盖部分数据请手动操作，不要用这个脚本。"
fi

# --- 1. 导出旧库 ------------------------------------------------------------
if [[ -z "$SOURCE_DUMP" ]]; then
	[[ -n "$SOURCE_CONTAINER" ]] || die "需要 --from-container 或 --from-dump"
	say "从旧容器 $SOURCE_CONTAINER 导出（custom 格式）"
	mkdir -p "$BACKUP_DIR"
	STAMP=$(date +%Y%m%d-%H%M%S)
	SOURCE_DUMP="$BACKUP_DIR/migrate-${STAMP}.dump"
	docker exec "$SOURCE_CONTAINER" pg_dump -U "$DB_USER" -d "$DB_NAME" -Fc >"$SOURCE_DUMP"
	echo "dump 已写入 $SOURCE_DUMP ($(du -h "$SOURCE_DUMP" | cut -f1))"
else
	[[ -f "$SOURCE_DUMP" ]] || die "找不到 dump 文件：$SOURCE_DUMP"
	say "使用已有 dump：$SOURCE_DUMP"
fi

# --- 2. 准备扩展与 Timescale 恢复模式 ---------------------------------------
say "安装 timescaledb 扩展并进入恢复模式"
psql_new -c "CREATE EXTENSION IF NOT EXISTS timescaledb;"
psql_new -tAc "SELECT timescaledb_pre_restore();" >/dev/null

# --- 3. 导入 ----------------------------------------------------------------
say "导入数据（owner/权限不迁移，扩展已存在导致的报错可忽略）"
set +e
docker exec -i "$NEW_CONTAINER" pg_restore \
	-U "$DB_USER" -d "$DB_NAME" --no-owner --no-privileges <"$SOURCE_DUMP" 2>&1 |
	tee /tmp/migrate-restore.log | tail -5
set -e
if grep -qE '^pg_restore: error: could not execute query: ERROR:  (role|extension).*already exists' /tmp/migrate-restore.log; then
	echo "（忽略「扩展/角色已存在」的报错，这是预期行为）"
fi

say "退出 Timescale 恢复模式"
psql_new -tAc "SELECT timescaledb_post_restore();" >/dev/null

# --- 4. 校验 ----------------------------------------------------------------
say "校验结果"
psql_new <<'SQL'
SELECT 'hypertables' AS item, count(*)::text AS value FROM timescaledb_information.hypertables
UNION ALL SELECT 'daily_bars', count(*)::text FROM datasource.daily_bars
UNION ALL SELECT 'minute_bars', count(*)::text FROM datasource.minute_bars
UNION ALL SELECT 'users', count(*)::text FROM public.users
UNION ALL SELECT 'strategies', count(*)::text FROM user_1.strategies
UNION ALL SELECT 'dataset_days', count(*)::text FROM datasource.dataset_days
ORDER BY item;
SQL

say "完成"
cat <<'EOF'
下一步：
  1. docker compose up -d          # api/datasource 启动时会补齐新表与 daily_bars 分区
  2. 登录确认历史数据、策略、复盘都在
  3. 确认无误后，旧卷可以删除（删除前建议再留一份 dump）

如果 daily_bars 还是普通表，说明启动迁移没跑；查看 datasource 日志里的
"partitions:" 行，或重启 datasource 一次。
EOF
