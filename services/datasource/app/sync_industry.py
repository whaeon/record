"""同步全市场行业映射（申万行业分类）。

`securities` 只保存交易所给出的板块（主板/创业板/科创板/北交所），没有行业。
这个脚本把申万行业分类写成 ``securities_industry``：一只票一行，按 code 覆盖更新。
行业是慢变量，按月刷新即可。

    python -m app.sync_industry            # 全量刷新
    python -m app.sync_industry --dry-run  # 只打印统计

数据来源两份公开文件，均无频率限制：

* 申万宏源《个股行业分类变动历史》——每只票的行业代码与生效日期，取每只票最新一条；
* 巨潮《申万行业分类标准》——行业代码树，用于把行业代码还原成名称（取二级行业，
  例如「半导体」「软件开发」「汽车零部件」，粒度与涨跌停池的行业口径接近）。

两份文件都拉取成功后才会写库；中途失败直接退出，不写半张表。
"""

from __future__ import annotations

import argparse
import json
import re
from datetime import datetime, timezone
from typing import Any

from psycopg import sql

from .config import load_settings
from .db import connect

settings = load_settings()

SOURCE = "sw_2021"
# 展示用行业取第几级（申万分类：1=一级，2=二级，3=三级）。
DISPLAY_LEVEL = 2


def fetch_classification() -> dict[str, str]:
    """code -> 申万二级行业名称，覆盖申万分类文件里的全部 A 股。"""
    import warnings

    import akshare as ak

    # 申万文件是 http 站点的自签名证书，akshare 会打印一条 InsecureRequestWarning。
    warnings.filterwarnings("ignore", message="Unverified HTTPS request")

    history = ak.stock_industry_clf_hist_sw()
    if history is None or history.empty:
        raise SystemExit("申万个股行业分类为空，未写入任何数据")
    needed = {"symbol", "start_date", "industry_code"}
    if not needed.issubset(history.columns):
        raise SystemExit(f"申万个股行业分类字段变化：{list(history.columns)}")
    history["symbol"] = history["symbol"].astype(str).str.zfill(6)
    history["industry_code"] = history["industry_code"].astype(str)
    # 每只票取生效日期最新的一条。
    latest = history.sort_values("start_date").groupby("symbol", as_index=False).tail(1)

    tree = ak.stock_industry_category_cninfo(symbol="申银万国行业分类标准")
    if tree is None or tree.empty:
        raise SystemExit("申万行业分类树为空，未写入任何数据")
    if not {"类目编码", "类目名称", "父类编码", "分级"}.issubset(tree.columns):
        raise SystemExit(f"申万行业分类树字段变化：{list(tree.columns)}")
    by_code = {str(r["类目编码"]): r for _, r in tree.iterrows()}

    def name_of(code: str) -> str | None:
        node = by_code.get("S" + code)
        if node is None:
            return None
        for _ in range(5):
            if int(node["分级"]) == DISPLAY_LEVEL:
                # 申万给重名行业加罗马数字后缀（白酒Ⅱ），展示时去掉。
                name = re.sub(r"[ⅠⅡⅢ]+$", "", str(node["类目名称"]).strip())
                return name or None
            parent = str(node["父类编码"] or "").replace("S", "").strip()
            node = by_code.get("S" + parent)
            if node is None:
                return None
        return None

    mapping: dict[str, str] = {}
    for symbol, code in zip(latest["symbol"], latest["industry_code"]):
        name = name_of(code)
        if name:
            mapping[str(symbol)] = name
    if not mapping:
        raise SystemExit("行业名称映射为空，未写入任何数据")
    return mapping


def sync(dry_run: bool = False) -> dict[str, Any]:
    mapping = fetch_classification()

    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL("SELECT COUNT(*) FROM {}.securities WHERE retired_date IS NULL").format(
                    sql.Identifier(settings.datasource_schema)
                )
            )
            active = int(cur.fetchone()[0])
        covered = 0
        if not dry_run:
            now = datetime.now(timezone.utc).isoformat()
            with conn.transaction():
                with conn.cursor() as cur:
                    cur.executemany(
                        sql.SQL(
                            "INSERT INTO {}.securities_industry (code, industry, source, fetched_at) "
                            "VALUES (%s, %s, %s, %s) "
                            "ON CONFLICT (code) DO UPDATE SET industry = EXCLUDED.industry, "
                            "source = EXCLUDED.source, fetched_at = EXCLUDED.fetched_at"
                        ).format(sql.Identifier(settings.datasource_schema)),
                        [(code, name, SOURCE, now) for code, name in mapping.items()],
                    )
                    cur.execute(
                        sql.SQL(
                            "SELECT COUNT(*) FROM {}.securities_industry i "
                            "JOIN {}.securities s ON s.code = i.code WHERE s.retired_date IS NULL"
                        ).format(
                            sql.Identifier(settings.datasource_schema),
                            sql.Identifier(settings.datasource_schema),
                        )
                    )
                    covered = int(cur.fetchone()[0])
    return {
        "industries": len(set(mapping.values())),
        "codes": len(mapping),
        "active_securities": active,
        "covered_active": covered,
        "coverage": round(covered / active, 3) if active else 0,
        "dry_run": dry_run,
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Sync the industry mapping")
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()
    print(json.dumps(sync(dry_run=args.dry_run), ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
