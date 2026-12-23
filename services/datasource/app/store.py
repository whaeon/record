"""Read repository for canonical datasets.

Read-only access to the ``datasource`` schema. Query building is restricted to
the column list and filters declared in :mod:`app.catalog`; identifiers are
inserted with psycopg's SQL composition so no user string reaches SQL as raw
identifier.
"""

from __future__ import annotations

from typing import Any

from psycopg import sql
from psycopg.rows import dict_row

from .catalog import MAX_LIMIT, ReadSpec
from .config import Settings
from .db import connect


def _schema_ident(settings: Settings) -> sql.Identifier:
    return sql.Identifier(settings.datasource_schema)


def read_dataset(
    settings: Settings,
    name: str,
    spec: ReadSpec,
    filters: dict[str, Any],
    limit: int,
    offset: int,
) -> dict[str, Any]:
    limit = max(1, min(limit, MAX_LIMIT))
    offset = max(0, offset)

    where: list[sql.Composable] = []
    params: dict[str, Any] = {}

    if spec.date_col:
        if filters.get("date"):
            where.append(sql.SQL("{} = %(date)s").format(sql.Identifier(spec.date_col)))
            params["date"] = filters["date"]
        if filters.get("start"):
            where.append(sql.SQL("{} >= %(start)s").format(sql.Identifier(spec.date_col)))
            params["start"] = filters["start"]
        if filters.get("end"):
            where.append(sql.SQL("{} <= %(end)s").format(sql.Identifier(spec.date_col)))
            params["end"] = filters["end"]

    if spec.has_code:
        code_col = sql.Identifier(spec.code_col)
        if filters.get("code"):
            where.append(sql.SQL("{} = %(code)s").format(code_col))
            params["code"] = filters["code"]
        codes = filters.get("codes")
        if codes:
            where.append(sql.SQL("{} = ANY(%(codes)s)").format(code_col))
            params["codes"] = codes

    for col in spec.extra_eq:
        value = filters.get(col)
        if value:
            where.append(sql.SQL("{} = {}").format(sql.Identifier(col), sql.Placeholder(col)))
            params[col] = value

    where_sql = (
        sql.SQL(" WHERE ") + sql.SQL(" AND ").join(where) if where else sql.SQL("")
    )

    table = sql.SQL("{}.{}").format(_schema_ident(settings), sql.Identifier(spec.table))
    columns = sql.SQL(", ").join(sql.Identifier(c) for c in spec.columns)
    order = sql.SQL(", ").join(sql.Identifier(c) for c in spec.sort)

    count_query = sql.SQL("SELECT COUNT(*) AS n FROM {}{}").format(table, where_sql)
    data_query = sql.SQL(
        "SELECT {} FROM {}{} ORDER BY {} LIMIT %(limit)s OFFSET %(offset)s"
    ).format(columns, table, where_sql, order)

    read_params = dict(params)
    read_params["limit"] = limit
    read_params["offset"] = offset

    with connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(count_query, params)
            total = int(cur.fetchone()["n"])
            cur.execute(data_query, read_params)
            rows = [dict(r) for r in cur.fetchall()]

    return {
        "rows": rows,
        "total": total,
        "limit": limit,
        "offset": offset,
    }
