from __future__ import annotations

import json
import threading
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from psycopg import sql
from psycopg.rows import dict_row

from . import db
from .config import Settings
from .engine import (
    Grammar,
    GrammarError,
    guide_from_definition,
    validate_definition,
)

_SEED_PATH = Path(__file__).parent / "grammar_v1.json"


class ParserServiceError(Exception):
    def __init__(self, status: int, code: str, message: str):
        super().__init__(message)
        self.status = status
        self.code = code
        self.message = message


@dataclass
class ActiveGrammar:
    id: int
    version: int
    definition: dict[str, Any]
    grammar: Grammar


_cache_lock = threading.Lock()
_compiled_cache: dict[tuple[str, str, int], ActiveGrammar] = {}


def now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _seed_definition() -> dict[str, Any]:
    return json.loads(_SEED_PATH.read_text(encoding="utf-8"))


def ensure_schema(settings: Settings) -> None:
    """Create the parser schema/tables and seed grammar v1 on a fresh DB."""
    db.ensure_schema(settings)
    with db.connect(settings) as conn:
        row = conn.execute(
            sql.SQL("SELECT count(*) FROM {}").format(sql.Identifier(settings.parser_schema, "grammar_versions"))
        ).fetchone()
        if int(row[0] or 0) == 0:
            definition = _seed_definition()
            now = now_iso()
            conn.execute(
                sql.SQL(
                    "INSERT INTO {} (version, status, definition, note, created_at, published_at)"
                    " VALUES (1, 'active', %s, 'seed grammar v1', %s, %s)"
                ).format(sql.Identifier(settings.parser_schema, "grammar_versions")),
                (json.dumps(definition, ensure_ascii=False), now, now),
            )


def _grammar_row(row: Any) -> dict[str, Any]:
    # rows are dict-row or tuple (id, version, status, definition, note, created_at, published_at)
    return {
        "id": int(row["id"]),
        "version": int(row["version"]),
        "status": str(row["status"]),
        "definition": json.loads(row["definition"]) if isinstance(row["definition"], str) else row["definition"],
        "note": str(row["note"] or ""),
        "created_at": str(row["created_at"] or ""),
        "published_at": str(row["published_at"] or ""),
    }


def _summary(row: dict[str, Any]) -> dict[str, Any]:
    return {k: row[k] for k in ("id", "version", "status", "note", "created_at", "published_at")}


def _select_version(settings: Settings, where: str, params: tuple[Any, ...] = ()) -> Any:
    query = sql.SQL(
        "SELECT id, version, status, definition, note, created_at, published_at "
        "FROM {} " + where
    ).format(sql.Identifier(settings.parser_schema, "grammar_versions"))
    with db.connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(query, params)
            return cur.fetchone()


def get_active(settings: Settings) -> ActiveGrammar:
    row = _select_version(settings, "WHERE status = 'active' ORDER BY id DESC LIMIT 1")
    if row is None:
        raise ParserServiceError(503, "no_active_grammar", "no active grammar version")
    data = _grammar_row(row)
    key = (settings.database_url, settings.parser_schema, data["id"])
    with _cache_lock:
        cached = _compiled_cache.get(key)
    if cached is not None:
        return cached
    try:
        compiled = Grammar(data["definition"])
    except GrammarError as exc:
        raise ParserServiceError(500, "invalid_active_grammar", str(exc)) from exc
    active = ActiveGrammar(
        id=data["id"], version=data["version"], definition=data["definition"], grammar=compiled
    )
    with _cache_lock:
        # Keep only a small cache; a new active version replaces the old entry
        # naturally via the id key.
        _compiled_cache[key] = active
    return active


def _invalidate_cache(settings: Settings) -> None:
    with _cache_lock:
        for key in [k for k in _compiled_cache if k[0] == settings.database_url and k[1] == settings.parser_schema]:
            _compiled_cache.pop(key, None)


# ---- parsing ----

def parse_text(settings: Settings, text: str, record: bool = False) -> dict[str, Any]:
    if not isinstance(text, str) or not text.strip():
        raise ParserServiceError(400, "invalid_params", "text is required")
    active = get_active(settings)
    result = active.grammar.parse(text)
    out = {"grammar_version": active.version, **result}
    if record:
        _record_unknowns(settings, active.version, text, result["clauses"])
    return out


def guide(settings: Settings) -> dict[str, Any]:
    active = get_active(settings)
    return guide_from_definition(active.version, active.definition)


def _record_unknowns(
    settings: Settings, grammar_version: int, text: str, clauses: list[dict[str, Any]]
) -> None:
    unrecognized = [c for c in clauses if c.get("status") == "unrecognized"]
    if not unrecognized:
        return
    now = now_iso()
    sample = text[: settings.unknown_sample_max_chars]
    with db.connect(settings) as conn:
        for clause in unrecognized:
            normalized = str(clause.get("normalized") or "").strip()
            if not normalized:
                continue
            fragment = str(clause.get("raw") or normalized)
            conn.execute(
                sql.SQL(
                    "INSERT INTO {u} (normalized, fragment, count, first_seen, last_seen,"
                    " first_grammar_version, last_grammar_version, status)"
                    " VALUES (%s, %s, 1, %s, %s, %s, %s, 'open')"
                    " ON CONFLICT (normalized) DO UPDATE SET"
                    " fragment = EXCLUDED.fragment,"
                    " count = {u}.count + 1,"
                    " last_seen = EXCLUDED.last_seen,"
                    " last_grammar_version = EXCLUDED.last_grammar_version,"
                    " status = CASE WHEN {u}.status = 'ignored' THEN 'ignored' ELSE 'open' END,"
                    " resolved_version = CASE WHEN {u}.status = 'ignored' THEN {u}.resolved_version ELSE NULL END"
                ).format(u=sql.Identifier(settings.parser_schema, "parse_unknowns")),
                (normalized, fragment, now, now, grammar_version, grammar_version),
            )
            conn.execute(
                sql.SQL(
                    "INSERT INTO {s} (normalized, sample_text, grammar_version, seen_at)"
                    " VALUES (%s, %s, %s, %s)"
                ).format(s=sql.Identifier(settings.parser_schema, "parse_unknown_samples")),
                (normalized, sample, grammar_version, now),
            )
            # Retain only the newest N samples per fragment.
            conn.execute(
                sql.SQL(
                    "DELETE FROM {s} WHERE normalized = %s AND id NOT IN ("
                    " SELECT id FROM {s} WHERE normalized = %s ORDER BY seen_at DESC, id DESC LIMIT %s)"
                ).format(s=sql.Identifier(settings.parser_schema, "parse_unknown_samples")),
                (normalized, normalized, settings.unknown_sample_limit),
            )


# ---- admin: grammar versions ----

def list_grammars(settings: Settings, status: str | None = None) -> list[dict[str, Any]]:
    if status and status not in ("draft", "active", "archived"):
        raise ParserServiceError(400, "invalid_params", "invalid grammar status")
    where = "WHERE status = %s " if status else ""
    params: tuple[Any, ...] = (status,) if status else ()
    query = sql.SQL(
        "SELECT id, version, status, definition, note, created_at, published_at "
        "FROM {} " + where + "ORDER BY version DESC"
    ).format(sql.Identifier(settings.parser_schema, "grammar_versions"))
    from psycopg.rows import dict_row

    with db.connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(query, params)
            rows = cur.fetchall()
    return [_summary(_grammar_row(r)) for r in rows]


def get_grammar(settings: Settings, grammar_id: int) -> dict[str, Any]:
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    return _grammar_row(row)


def _parse_definition_body(definition: Any) -> dict[str, Any]:
    if not isinstance(definition, dict):
        raise ParserServiceError(400, "invalid_grammar", "definition must be a JSON object")
    return definition


def create_draft(
    settings: Settings, note: str = "", definition: Any | None = None
) -> dict[str, Any]:
    if definition is None:
        active = _select_version(settings, "WHERE status = 'active' ORDER BY id DESC LIMIT 1")
        if active is None:
            raise ParserServiceError(503, "no_active_grammar", "no active grammar version to copy")
        definition = _grammar_row(active)["definition"]
    definition = _parse_definition_body(definition)
    # Structurally validate the draft so invalid JSON cannot enter history.
    report = validate_definition(definition, None)
    if not report["valid"]:
        raise ParserServiceError(400, "invalid_grammar", "; ".join(report["errors"]))
    now = now_iso()
    table = sql.Identifier(settings.parser_schema, "grammar_versions")
    with db.connect(settings) as conn:
        row = conn.execute(
            sql.SQL(
                "INSERT INTO {} (version, status, definition, note, created_at, published_at)"
                " SELECT COALESCE(MAX(version), 0) + 1, 'draft', %s, %s, %s, '' FROM {}"
                " RETURNING id"
            ).format(table, table),
            (json.dumps(definition, ensure_ascii=False), note or "", now),
        ).fetchone()
        grammar_id = int(row[0])
    return get_grammar(settings, grammar_id)


def update_draft(
    settings: Settings, grammar_id: int, definition: Any, note: str | None = None
) -> dict[str, Any]:
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    current = _grammar_row(row)
    if current["status"] != "draft":
        raise ParserServiceError(409, "not_draft", "only draft grammar versions can be edited")
    definition = _parse_definition_body(definition)
    report = validate_definition(definition, None)
    if not report["valid"]:
        raise ParserServiceError(400, "invalid_grammar", "; ".join(report["errors"]))
    next_note = current["note"] if note is None else note
    with db.connect(settings) as conn:
        conn.execute(
            sql.SQL("UPDATE {} SET definition = %s, note = %s WHERE id = %s AND status = 'draft'").format(
                sql.Identifier(settings.parser_schema, "grammar_versions")
            ),
            (json.dumps(definition, ensure_ascii=False), next_note or "", grammar_id),
        )
    return get_grammar(settings, grammar_id)


def delete_draft(settings: Settings, grammar_id: int) -> dict[str, Any]:
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    current = _grammar_row(row)
    if current["status"] != "draft":
        raise ParserServiceError(
            409, "not_draft", "only draft grammar versions can be deleted"
        )
    table = sql.Identifier(settings.parser_schema, "grammar_versions")
    with db.connect(settings) as conn:
        conn.execute(
            sql.SQL("DELETE FROM {} WHERE id = %s AND status = 'draft'").format(table),
            (grammar_id,),
        )
    _invalidate_cache(settings)
    return {"deleted": True, "id": current["id"], "version": current["version"]}


def validate_grammar(
    settings: Settings, grammar_id: int, field_contract: Any | None = None
) -> dict[str, Any]:
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    current = _grammar_row(row)
    return validate_definition(current["definition"], field_contract)


def test_grammar(
    settings: Settings,
    grammar_id: int,
    texts: list[str],
    compare_active: bool = False,
) -> dict[str, Any]:
    if not isinstance(texts, list) or any(not isinstance(t, str) for t in texts):
        raise ParserServiceError(400, "invalid_params", "texts must be a string array")
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    current = _grammar_row(row)
    try:
        draft_grammar = Grammar(current["definition"])
    except GrammarError as exc:
        raise ParserServiceError(400, "invalid_grammar", str(exc)) from exc
    baseline_grammar: ActiveGrammar | None = None
    if compare_active:
        baseline_grammar = get_active(settings)

    results: list[dict[str, Any]] = []
    recognized_clauses = 0
    unrecognized_clauses = 0
    changed = 0
    for text in texts:
        parsed = draft_grammar.parse(text)
        entry: dict[str, Any] = {"text": text, "grammar_version": current["version"], **parsed}
        recognized_clauses += sum(1 for c in parsed["clauses"] if c["status"] == "recognized")
        unrecognized_clauses += sum(1 for c in parsed["clauses"] if c["status"] == "unrecognized")
        if baseline_grammar is not None:
            baseline = baseline_grammar.grammar.parse(text)
            entry["baseline"] = {"grammar_version": baseline_grammar.version, **baseline}
            if parsed["ir"] != baseline["ir"] or parsed["warnings"] != baseline["warnings"]:
                changed += 1
        results.append(entry)
    return {
        "results": results,
        "summary": {
            "recognized_clauses": recognized_clauses,
            "unrecognized_clauses": unrecognized_clauses,
            "changed": changed,
        },
    }


def publish_grammar(
    settings: Settings, grammar_id: int, field_contract: Any | None = None
) -> dict[str, Any]:
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    current = _grammar_row(row)
    if current["status"] != "draft":
        raise ParserServiceError(409, "not_draft", "only draft grammar versions can be published")
    report = validate_definition(current["definition"], field_contract)
    if not report["valid"]:
        raise ParserServiceError(400, "invalid_grammar", "; ".join(report["errors"]))
    now = now_iso()
    table = sql.Identifier(settings.parser_schema, "grammar_versions")
    with db.connect(settings) as conn:
        conn.execute(sql.SQL("UPDATE {} SET status = 'archived' WHERE status = 'active'").format(table))
        conn.execute(
            sql.SQL(
                "UPDATE {} SET status = 'active',"
                " published_at = CASE WHEN published_at = '' THEN %s ELSE published_at END"
                " WHERE id = %s AND status = 'draft'"
            ).format(table),
            (now, grammar_id),
        )
    _invalidate_cache(settings)
    return _summary(get_grammar(settings, grammar_id))


def activate_grammar(
    settings: Settings, grammar_id: int, field_contract: Any | None = None
) -> dict[str, Any]:
    row = _select_version(settings, "WHERE id = %s", (grammar_id,))
    if row is None:
        raise ParserServiceError(404, "not_found", "grammar version not found")
    current = _grammar_row(row)
    if current["status"] == "draft":
        raise ParserServiceError(409, "not_archived", "publish draft versions instead of activating them")
    if current["status"] == "active":
        return _summary(current)
    report = validate_definition(current["definition"], field_contract)
    if not report["valid"]:
        raise ParserServiceError(400, "invalid_grammar", "; ".join(report["errors"]))
    now = now_iso()
    table = sql.Identifier(settings.parser_schema, "grammar_versions")
    with db.connect(settings) as conn:
        conn.execute(sql.SQL("UPDATE {} SET status = 'archived' WHERE status = 'active'").format(table))
        conn.execute(
            sql.SQL(
                "UPDATE {} SET status = 'active',"
                " published_at = CASE WHEN published_at = '' THEN %s ELSE published_at END"
                " WHERE id = %s AND status = 'archived'"
            ).format(table),
            (now, grammar_id),
        )
    _invalidate_cache(settings)
    return _summary(get_grammar(settings, grammar_id))


# ---- admin: unknown fragments ----

def list_unknowns(
    settings: Settings,
    limit: int = 100,
    status: str | None = None,
    grammar_version: int | None = None,
    q: str | None = None,
) -> dict[str, Any]:
    limit = max(1, min(int(limit or 100), 500))
    if status and status not in ("open", "resolved", "ignored"):
        raise ParserServiceError(400, "invalid_params", "invalid unknown status")
    where: list[str] = ["TRUE"]
    params: list[Any] = []
    if status:
        where.append("u.status = %s")
        params.append(status)
    if grammar_version is not None:
        where.append("u.first_grammar_version <= %s AND u.last_grammar_version >= %s")
        params.extend([grammar_version, grammar_version])
    if q:
        where.append("(u.fragment ILIKE %s OR u.normalized ILIKE %s)")
        like = f"%{q}%"
        params.extend([like, like])
    where_sql = " AND ".join(where)
    table = sql.Identifier(settings.parser_schema, "parse_unknowns")
    sample_table = sql.Identifier(settings.parser_schema, "parse_unknown_samples")
    from psycopg.rows import dict_row

    with db.connect(settings) as conn:
        total = int(
            conn.execute(sql.SQL("SELECT count(*) FROM {} u WHERE " + where_sql).format(table), params).fetchone()[0]
            or 0
        )
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(
                sql.SQL(
                    "SELECT u.normalized, u.fragment, u.count, u.first_seen, u.last_seen,"
                    " u.first_grammar_version, u.last_grammar_version, u.status, u.resolved_version,"
                    " (SELECT count(*) FROM {s} s WHERE s.normalized = u.normalized) AS sample_count"
                    " FROM {u} u WHERE " + where_sql +
                    " ORDER BY u.count DESC, u.last_seen DESC LIMIT %s"
                ).format(u=table, s=sample_table),
                (*params, limit),
            )
            items = []
            for row in cur.fetchall():
                item = dict(row)
                item["count"] = int(item.get("count") or 0)
                item["first_grammar_version"] = int(item.get("first_grammar_version") or 0)
                item["last_grammar_version"] = int(item.get("last_grammar_version") or 0)
                item["sample_count"] = int(item.get("sample_count") or 0)
                items.append(item)
    return {"items": items, "total": total}


def unknown_samples(
    settings: Settings, normalized: str, limit: int = 20
) -> dict[str, Any]:
    limit = max(1, min(int(limit or 20), 500))
    from psycopg.rows import dict_row

    unknown_table = sql.Identifier(settings.parser_schema, "parse_unknowns")
    sample_table = sql.Identifier(settings.parser_schema, "parse_unknown_samples")
    with db.connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(
                sql.SQL("SELECT normalized, fragment FROM {} WHERE normalized = %s").format(unknown_table),
                (normalized,),
            )
            row = cur.fetchone()
            if row is None:
                raise ParserServiceError(404, "not_found", "unknown fragment not found")
            cur.execute(
                sql.SQL(
                    "SELECT sample_text, grammar_version, seen_at FROM {} WHERE normalized = %s"
                    " ORDER BY seen_at DESC, id DESC LIMIT %s"
                ).format(sample_table),
                (normalized, limit),
            )
            samples = [
                {
                    "sample_text": str(r["sample_text"]),
                    "grammar_version": int(r["grammar_version"] or 0),
                    "seen_at": str(r["seen_at"]),
                }
                for r in cur.fetchall()
            ]
    return {"normalized": str(row["normalized"]), "fragment": str(row["fragment"]), "samples": samples}


def set_unknown_status(settings: Settings, normalized: str, status: Any) -> dict[str, Any]:
    if status not in ("open", "ignored", "resolved"):
        raise ParserServiceError(400, "invalid_params", "status must be open, ignored or resolved")
    table = sql.Identifier(settings.parser_schema, "parse_unknowns")
    with db.connect(settings) as conn:
        res = conn.execute(
            sql.SQL("UPDATE {} SET status = %s WHERE normalized = %s").format(table),
            (status, normalized),
        )
        if res.rowcount == 0:
            raise ParserServiceError(404, "not_found", "unknown fragment not found")
    return {"normalized": normalized, "status": status}


def recheck_unknowns(
    settings: Settings, grammar_id: int | None = None, apply: bool = False
) -> dict[str, Any]:
    if grammar_id is not None:
        row = _select_version(settings, "WHERE id = %s", (grammar_id,))
        if row is None:
            raise ParserServiceError(404, "not_found", "grammar version not found")
        current = _grammar_row(row)
        try:
            grammar = Grammar(current["definition"])
        except GrammarError as exc:
            raise ParserServiceError(400, "invalid_grammar", str(exc)) from exc
        version = current["version"]
    else:
        active = get_active(settings)
        grammar = active.grammar
        version = active.version

    from psycopg.rows import dict_row

    unknown_table = sql.Identifier(settings.parser_schema, "parse_unknowns")
    sample_table = sql.Identifier(settings.parser_schema, "parse_unknown_samples")
    with db.connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(
                sql.SQL(
                    "SELECT normalized, fragment, status FROM {} WHERE status <> 'ignored'"
                    " ORDER BY count DESC, normalized"
                ).format(unknown_table)
            )
            unknowns = cur.fetchall()
        resolved: list[str] = []
        still: list[str] = []
        for item in unknowns:
            normalized = str(item["normalized"])
            fragment = str(item["fragment"])
            # Re-evaluate the fragment itself under the target grammar; a
            # synonym may normalize it into a recognized phrase, which is the
            # expected way a historical unknown gets resolved.
            parsed = grammar.parse(fragment or normalized)
            clause_list = parsed["clauses"]
            can_recognize = bool(clause_list) and all(
                c["status"] == "recognized" for c in clause_list
            )
            if not can_recognize:
                with conn.cursor() as cur:
                    cur.execute(
                        sql.SQL(
                            "SELECT sample_text FROM {} WHERE normalized = %s ORDER BY seen_at DESC, id DESC"
                        ).format(sample_table),
                        (normalized,),
                    )
                    samples = [str(r[0]) for r in cur.fetchall()]
                for sample_text in samples:
                    sample_parsed = grammar.parse(sample_text)
                    # The sample has no unrecognized clause left at all: this
                    # fragment (and anything sharing its sentence) resolved.
                    if sample_parsed["clauses"] and all(
                        c["status"] == "recognized" for c in sample_parsed["clauses"]
                    ):
                        can_recognize = True
                        break
            if can_recognize:
                resolved.append(normalized)
            else:
                still.append(normalized)
        if apply and resolved:
            with conn.cursor() as cur:
                cur.execute(
                    sql.SQL(
                        "UPDATE {} SET status = 'resolved', resolved_version = %s"
                        " WHERE normalized = ANY(%s) AND status <> 'ignored'"
                    ).format(unknown_table),
                    (version, resolved),
                )
    return {
        "grammar_version": version,
        "checked": len(unknowns),
        "resolved": resolved,
        "still_unrecognized": still,
    }
