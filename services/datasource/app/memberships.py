"""Security-pool membership intervals (T-93).

``securities`` keeps one row per code: the *current* name/board/ST state plus the
first/last seen dates. That cannot answer "what was the universe on 2024-06-03",
nor "what was this code called then". ``securities_memberships`` stores that as
intervals: one row per (code, valid_from) with an open ``valid_to`` while the
membership is current.

The daily snapshot is diffed against the open intervals:

- a code that was not active opens a new interval;
- a code whose name/board/list_date/ST changed closes the old interval at the
  snapshot day and opens a new one (the change point is the snapshot day);
- a code that disappeared closes its interval;
- an unchanged code writes nothing.

The diff is a pure function so it can be tested without a database, and the
apply step runs in one transaction.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Iterable

from psycopg import sql

from .config import Settings
from .db import connect

MEMBERSHIP_SCHEMA_VERSION = 1

# Attributes that make a membership a different interval when they change.
TRACKED_FIELDS = ("name", "board", "list_date", "is_st")


@dataclass(frozen=True)
class Membership:
    code: str
    name: str
    board: str
    list_date: str | None
    is_st: bool

    def signature(self) -> tuple[str, str, str | None, bool]:
        return (self.name, self.board, self.list_date, self.is_st)


@dataclass
class MembershipDiff:
    """What one snapshot changes about the interval table."""

    opened: list[Membership]
    closed: list[str]
    replaced: list[Membership]  # closed + reopened because attributes changed

    @property
    def total(self) -> int:
        return len(self.opened) + len(self.closed) + len(self.replaced)


def _normalise(row: dict[str, Any]) -> Membership | None:
    code = str(row.get("code") or "").strip()
    if not code:
        return None
    name = str(row.get("name") or "").strip()
    board = str(row.get("board") or "").strip()
    list_date = row.get("list_date")
    return Membership(
        code=code,
        name=name,
        board=board,
        list_date=str(list_date) if list_date else None,
        is_st=bool(row.get("is_st")),
    )


def diff_memberships(
    open_rows: dict[str, Membership],
    snapshot: Iterable[dict[str, Any]],
    day: str,
) -> MembershipDiff:
    """Compare the current open intervals with one validated snapshot.

    ``open_rows`` maps code -> the currently open interval. Codes in the snapshot
    but not open are new; codes open but absent were delisted/retired.
    """
    seen: dict[str, Membership] = {}
    for row in snapshot:
        member = _normalise(row)
        if member is not None:
            seen[member.code] = member

    opened: list[Membership] = []
    replaced: list[Membership] = []
    closed: list[str] = []
    for code, member in seen.items():
        current = open_rows.get(code)
        if current is None:
            opened.append(member)
        elif current.signature() != member.signature():
            replaced.append(member)
    for code in open_rows:
        if code not in seen:
            closed.append(code)
    return MembershipDiff(opened=opened, closed=sorted(closed), replaced=replaced)


def open_memberships(settings: Settings) -> dict[str, Membership]:
    """Current open intervals, keyed by code."""
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "SELECT code, name, board, list_date, is_st "
                    "FROM {}.securities_memberships WHERE valid_to IS NULL"
                ).format(sql.Identifier(settings.datasource_schema))
            )
            return {
                str(row[0]): Membership(
                    code=str(row[0]),
                    name=str(row[1]),
                    board=str(row[2]),
                    list_date=None if row[3] is None else str(row[3]),
                    is_st=bool(row[4]),
                )
                for row in cur.fetchall()
            }


def apply_diff(
    settings: Settings,
    diff: MembershipDiff,
    day: str,
    *,
    conn: Any | None = None,
) -> int:
    """Persist a diff: close/replace intervals at ``day``, open new ones.

    Closing an interval that opened on the same day deletes it instead of
    writing a zero-length interval (``valid_to > valid_from`` is enforced).
    """
    if diff.total == 0:
        return 0
    table = sql.Identifier(settings.datasource_schema, "securities_memberships")
    changed = 0

    def run(connection: Any) -> int:
        nonlocal changed
        with connection.cursor() as cur:
            close_codes = list(diff.closed) + [m.code for m in diff.replaced]
            if close_codes:
                # A same-day open interval has no valid range left; drop it.
                cur.execute(
                    sql.SQL(
                        "DELETE FROM {table} WHERE code = ANY(%s) "
                        "AND valid_to IS NULL AND valid_from = %s"
                    ).format(table=table),
                    (close_codes, day),
                )
                cur.execute(
                    sql.SQL(
                        "UPDATE {table} SET valid_to = %s "
                        "WHERE code = ANY(%s) AND valid_to IS NULL AND valid_from < %s"
                    ).format(table=table),
                    (day, close_codes, day),
                )
                changed += len(close_codes)
            for member in diff.opened + diff.replaced:
                cur.execute(
                    sql.SQL(
                        "INSERT INTO {table} "
                        "(code, valid_from, valid_to, name, board, list_date, is_st, "
                        " schema_version, fetched_at) "
                        "VALUES (%s, %s, NULL, %s, %s, %s, %s, %s, %s) "
                        "ON CONFLICT (code, valid_from) DO NOTHING"
                    ).format(table=table),
                    (
                        member.code,
                        day,
                        member.name,
                        member.board,
                        member.list_date,
                        member.is_st,
                        MEMBERSHIP_SCHEMA_VERSION,
                        day,
                    ),
                )
                changed += 1
        return changed

    if conn is not None:
        return run(conn)
    with connect(settings) as connection:
        return run(connection)


def sync_memberships(
    settings: Settings, snapshot: list[dict[str, Any]], day: str
) -> MembershipDiff:
    """Diff + apply in one call; returns the diff for logging/diagnostics."""
    current = open_memberships(settings)
    diff = diff_memberships(current, snapshot, day)
    apply_diff(settings, diff, day)
    return diff


def as_of(settings: Settings, day: str, limit: int = 6000) -> list[dict[str, Any]]:
    """The universe as it stood on ``day`` (inclusive of that day)."""
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "SELECT code, name, board, COALESCE(list_date, ''), is_st, "
                    "valid_from, COALESCE(valid_to, '') "
                    "FROM {}.securities_memberships "
                    "WHERE valid_from <= %s AND (valid_to IS NULL OR valid_to > %s) "
                    "ORDER BY code LIMIT %s"
                ).format(sql.Identifier(settings.datasource_schema)),
                (day, day, limit),
            )
            return [
                {
                    "code": str(row[0]),
                    "name": str(row[1]),
                    "board": str(row[2]),
                    "list_date": str(row[3]),
                    "is_st": bool(row[4]),
                    "valid_from": str(row[5]),
                    "valid_to": str(row[6]),
                }
                for row in cur.fetchall()
            ]
