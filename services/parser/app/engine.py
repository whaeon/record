"""Declarative grammar parser: prose -> Strategy IR.

The grammar definition (JSON) is data, not code: aliases/synonyms, operator
words/units, exclude words and ordered templates made of declarative slots.
Each template compiles to an internal regular pattern at load time; templates
never execute arbitrary code. Fields and operator codes refer to the canonical
condition contract from the main application (see docs/PARSER.md).
"""

from __future__ import annotations

import json
import math
import re
from dataclasses import dataclass, field
from typing import Any

ALLOWED_OPS = ("gt", "gte", "lt", "lte", "eq", "neq", "in", "between")

SEGMENT_SPLIT = re.compile(r"[,，;；。、\n]+")
CONNECTOR_RE = re.compile(r"(并且|而且|以及|同时|或者|且|或)")

# Chinese numeral normalization mirrors the previous Go parser so existing
# strategy texts parse identically after the service split.
_CHINESE_NUM = re.compile(
    r"([零〇一二三四五六七八九十百千两]+)(\s*(?:亿|万|元|%|个点|天|日|板))"
)
_CHINESE_RANGE = re.compile(
    r"([零〇一二三四五六七八九十百千两]+)(\s*(?:至|到|~|—|-|～)\s*)([零〇一二三四五六七八九十百千两]+)"
)
_CN_DIGITS = {
    "零": 0,
    "〇": 0,
    "一": 1,
    "二": 2,
    "两": 2,
    "三": 3,
    "四": 4,
    "五": 5,
    "六": 6,
    "七": 7,
    "八": 8,
    "九": 9,
}


class GrammarError(ValueError):
    """Invalid grammar definition (schema, template, or field/op reference)."""


def cn_to_int(s: str) -> int | None:
    if not s:
        return None
    total, section, number = 0, 0, 0
    for ch in s:
        if ch in _CN_DIGITS:
            number = _CN_DIGITS[ch]
            continue
        if ch == "十":
            if number == 0:
                number = 1
            section += number * 10
            number = 0
        elif ch == "百":
            section += number * 100
            number = 0
        elif ch == "千":
            section += number * 1000
            number = 0
        elif ch == "万":
            section += number
            total += section * 10000
            section, number = 0, 0
        elif ch == "亿":
            section += number
            total += section * 100000000
            section, number = 0, 0
        else:
            return None
    return total + section + number


def normalize_chinese_numbers(text: str) -> str:
    def range_repl(match: re.Match[str]) -> str:
        lo = cn_to_int(match.group(1))
        hi = cn_to_int(match.group(3))
        if lo is None or hi is None:
            return match.group(0)
        return f"{lo}{match.group(2)}{hi}"

    text = _CHINESE_RANGE.sub(range_repl, text)

    def num_repl(match: re.Match[str]) -> str:
        n = cn_to_int(match.group(1))
        if n is None:
            return match.group(0)
        return f"{n}{match.group(2)}"

    return _CHINESE_NUM.sub(num_repl, text)


@dataclass
class TokenSpec:
    raw: dict[str, Any]


@dataclass
class CompiledTemplate:
    id: str
    category: str
    priority: int
    index: int
    enabled: bool
    regex: re.Pattern[str]
    captures: dict[str, str]  # capture name -> type
    emit: list[dict[str, Any]]
    examples: list[str]
    pattern_text: str
    same_period: list[tuple[str, str]] = field(default_factory=list)


def _literal_pattern(values: list[str]) -> str:
    vals = sorted({str(v) for v in values if str(v) != ""}, key=len, reverse=True)
    if not vals:
        raise GrammarError("template literal has no non-empty values")
    return "(?:" + "|".join(re.escape(v) for v in vals) + ")"


def _token_values(tok: dict[str, Any], grammar: "Grammar") -> list[str]:
    kind = tok.get("kind")
    if kind == "literal":
        if isinstance(tok.get("values"), list):
            return [str(v) for v in tok["values"]]
        return [str(tok.get("text", ""))]
    if kind == "field":
        target = tok.get("field")
        vals = grammar.aliases_by_field.get(str(target), [])
        if not vals:
            raise GrammarError(f"field token {target!r} has no aliases in grammar")
        return vals
    if kind == "exclude":
        return list(grammar.exclude_words)
    raise GrammarError(f"unknown token kind {kind!r}")


def compile_template(
    template: dict[str, Any], grammar: "Grammar", index: int
) -> CompiledTemplate:
    if not isinstance(template, dict):
        raise GrammarError(f"template {index}: must be an object")
    tid = str(template.get("id") or "").strip()
    if not tid:
        raise GrammarError(f"template {index}: id is required")
    pattern = template.get("pattern")
    if not isinstance(pattern, list) or not pattern:
        raise GrammarError(f"template {tid}: pattern must be a non-empty array")
    emit = template.get("emit")
    if not isinstance(emit, list) or not emit:
        raise GrammarError(f"template {tid}: emit must be a non-empty array")
    priority = template.get("priority", 100)
    if not isinstance(priority, int):
        raise GrammarError(f"template {tid}: priority must be an integer")
    enabled = template.get("enabled", True)
    if not isinstance(enabled, bool):
        raise GrammarError(f"template {tid}: enabled must be a boolean")
    examples = template.get("examples") or []
    if not isinstance(examples, list) or any(not isinstance(x, str) for x in examples):
        raise GrammarError(f"template {tid}: examples must be a string array")

    parts: list[str] = []
    captures: dict[str, str] = {}
    for pos, tok in enumerate(pattern):
        if not isinstance(tok, dict):
            raise GrammarError(f"template {tid}: token {pos + 1} must be an object")
        if pos > 0:
            parts.append(r"\s*")
        kind = tok.get("kind")
        optional = bool(tok.get("optional", False))
        if kind in ("literal", "field", "exclude"):
            vals = _token_values(tok, grammar)
            piece = _literal_pattern(vals)
            if optional:
                piece = "(?:" + piece + ")?"
            parts.append(piece)
        elif kind == "gap":
            max_len = tok.get("max")
            min_len = tok.get("min", 0)
            non_digits = bool(tok.get("non_digits", False))
            cls = "[^0-9]" if non_digits else "."
            if not isinstance(min_len, int) or min_len < 0:
                raise GrammarError(f"template {tid}: gap min must be a non-negative integer")
            if max_len is not None:
                if not isinstance(max_len, int) or max_len < 0 or max_len < min_len:
                    raise GrammarError(f"template {tid}: gap max must be an integer >= min")
                if min_len == 0:
                    piece = cls + "{0," + str(max_len) + "}?"
                else:
                    piece = cls + "{" + str(min_len) + "," + str(max_len) + "}?"
            else:
                if min_len == 0:
                    piece = cls + "*?"
                else:
                    piece = cls + "{" + str(min_len) + ",}?"
            parts.append(piece)
        elif kind == "capture":
            name = str(tok.get("name") or "").strip()
            if not name or not re.match(r"^[A-Za-z_][A-Za-z0-9_]*$", name):
                raise GrammarError(f"template {tid}: capture name is invalid")
            if name in captures:
                raise GrammarError(f"template {tid}: duplicate capture {name!r}")
            ctype = str(tok.get("type") or "text")
            if ctype == "int":
                pat = r"[0-9]+"
            elif ctype == "number":
                pat = r"[0-9]+(?:\.[0-9]+)?"
            elif ctype == "period":
                # Fixed A-share moving-average periods (5/10/20/60/120/250 trading
                # days) plus common Chinese names. Require a period marker or MA
                # prefix so ordinary numbers (prices, thresholds) never match.
                numeric = r"(?:250|120|60|20|10|5)"
                pat = (
                    r"(?:ma\s*" + numeric + r")"
                    r"|(?:" + numeric + r"(?:个)?(?:交易)?(?:日|天)(?:均线|线)?)"
                    r"|(?:" + numeric + r"(?:均线|线))"
                    r"|(?:(?:半年|季|月|年)(?:均线|线))"
                )
            elif ctype == "text":
                vals = tok.get("values")
                if isinstance(vals, list) and vals:
                    pat = _literal_pattern([str(v) for v in vals])
                else:
                    pat = r".+?"
            else:
                raise GrammarError(f"template {tid}: unknown capture type {ctype!r}")
            captures[name] = ctype
            group = f"(?P<{name}>{pat})"
            if optional:
                group += "?"
            parts.append(group)
        elif kind == "op":
            ops = tok.get("ops")
            if not isinstance(ops, list) or not ops or any(op not in ALLOWED_OPS for op in ops):
                raise GrammarError(f"template {tid}: op token needs valid ops")
            words: list[str] = []
            for op in ops:
                words.extend(grammar.operator_words.get(op, []))
            if not words:
                raise GrammarError(f"template {tid}: op token has no operator words")
            name = str(tok.get("capture") or "op").strip()
            if not name or not re.match(r"^[A-Za-z_][A-Za-z0-9_]*$", name):
                raise GrammarError(f"template {tid}: op capture name is invalid")
            if name in captures:
                raise GrammarError(f"template {tid}: duplicate capture {name!r}")
            captures[name] = "op"
            group = f"(?P<{name}>{_literal_pattern(words)})"
            if optional:
                group += "?"
            parts.append(group)
        else:
            raise GrammarError(f"template {tid}: unknown token kind {kind!r}")

    same_period_raw = template.get("same_period") or []
    if not isinstance(same_period_raw, list):
        raise GrammarError(f"template {tid}: same_period must be an array")
    same_period: list[tuple[str, str]] = []
    for pair in same_period_raw:
        if not isinstance(pair, (list, tuple)) or len(pair) != 2:
            raise GrammarError(f"template {tid}: same_period entries must be two capture names")
        left, right = str(pair[0]), str(pair[1])
        if captures.get(left) != "period" or captures.get(right) != "period":
            raise GrammarError(f"template {tid}: same_period requires two period captures")
        same_period.append((left, right))
    pattern_text = "".join(parts)
    try:
        regex = re.compile(pattern_text)
    except re.error as exc:
        raise GrammarError(f"template {tid}: invalid compiled pattern: {exc}") from exc
    return CompiledTemplate(
        id=tid,
        category=str(template.get("category") or ""),
        priority=priority,
        index=index,
        enabled=enabled,
        regex=regex,
        captures=captures,
        emit=emit,
        examples=[str(x) for x in examples],
        pattern_text=pattern_text,
        same_period=same_period,
    )


def _same_period_ok(tpl: CompiledTemplate, match: re.Match[str]) -> bool:
    for left, right in tpl.same_period:
        raw_left = match.groupdict().get(left) or ""
        raw_right = match.groupdict().get(right) or ""
        try:
            if _period_to_window(raw_left, tpl.id) != _period_to_window(raw_right, tpl.id):
                return False
        except GrammarError:
            return False
    return True


class Grammar:
    """Compiled immutable grammar definition."""

    def __init__(self, definition: dict[str, Any]):
        if not isinstance(definition, dict):
            raise GrammarError("grammar definition must be a JSON object")
        if definition.get("schema_version") != 1:
            raise GrammarError("grammar schema_version must be 1")
        self.definition = definition
        self.schema_version = 1

        op_words = definition.get("operator_words")
        if not isinstance(op_words, dict):
            raise GrammarError("operator_words must be an object")
        self.operator_words: dict[str, list[str]] = {}
        self.op_word_to_code: dict[str, str] = {}
        for op, words in op_words.items():
            if op not in ALLOWED_OPS:
                raise GrammarError(f"unknown operator code {op!r}")
            if not isinstance(words, list) or any(not isinstance(w, str) or not w for w in words):
                raise GrammarError(f"operator_words[{op!r}] must be a string array")
            self.operator_words[op] = list(words)
            for word in words:
                self.op_word_to_code.setdefault(word, op)

        self.units = definition.get("units") or {}
        if not isinstance(self.units, dict):
            raise GrammarError("units must be an object")

        aliases = definition.get("aliases") or []
        if not isinstance(aliases, list):
            raise GrammarError("aliases must be an array")
        self.aliases: list[dict[str, str]] = []
        self.aliases_by_field: dict[str, list[str]] = {}
        for entry in aliases:
            if not isinstance(entry, dict):
                raise GrammarError("alias entry must be an object")
            phrase = str(entry.get("phrase") or "").strip()
            target = str(entry.get("target") or "").strip()
            if not phrase or not target:
                raise GrammarError("alias needs phrase and target")
            self.aliases.append({"phrase": phrase, "target": target})
            self.aliases_by_field.setdefault(target, []).append(phrase)
        for target in self.aliases_by_field:
            self.aliases_by_field[target] = sorted(
                set(self.aliases_by_field[target]), key=len, reverse=True
            )

        synonyms = definition.get("synonyms") or []
        if not isinstance(synonyms, list):
            raise GrammarError("synonyms must be an array")
        self.synonyms: list[tuple[str, str]] = []
        for entry in synonyms:
            if not isinstance(entry, dict):
                raise GrammarError("synonym entry must be an object")
            src = str(entry.get("from") or "")
            dst = str(entry.get("to") or "")
            if not src:
                raise GrammarError("synonym from is required")
            self.synonyms.append((src, dst))

        exclude = definition.get("exclude_words") or []
        if not isinstance(exclude, list) or any(not isinstance(x, str) or not x for x in exclude):
            raise GrammarError("exclude_words must be a string array")
        self.exclude_words = list(exclude)

        templates = definition.get("templates")
        if not isinstance(templates, list) or not templates:
            raise GrammarError("templates must be a non-empty array")
        seen_ids: set[str] = set()
        self.templates: list[CompiledTemplate] = []
        for idx, raw in enumerate(templates):
            compiled = compile_template(raw, self, idx)
            if compiled.id in seen_ids:
                raise GrammarError(f"duplicate template id {compiled.id!r}")
            seen_ids.add(compiled.id)
            self.templates.append(compiled)
        # Higher priority first; equal priority keeps definition order.
        self.templates.sort(key=lambda t: (-t.priority, t.index))
        # Detect exact duplicate patterns at the same priority (ambiguous order).
        pattern_keys: dict[tuple[int, str], str] = {}
        for tpl in self.templates:
            key = (tpl.priority, tpl.pattern_text)
            if key in pattern_keys and pattern_keys[key] != tpl.id:
                raise GrammarError(
                    f"templates {pattern_keys[key]!r} and {tpl.id!r} conflict: same priority and pattern"
                )
            pattern_keys[key] = tpl.id

    # ---- normalization ----
    def normalize(self, detail: str) -> str:
        text = detail
        for src, dst in (
            ("％", "%"),
            ("，", ","),
            ("；", ";"),
            ("。", "."),
            ("、", ","),
            ("（", "("),
            ("）", ")"),
            ("：", ":"),
            ("～", "~"),
            ("—", "-"),
            ("－", "-"),
        ):
            text = text.replace(src, dst)
        text = text.lower()
        text = normalize_chinese_numbers(text)
        for src, dst in self.synonyms:
            text = text.replace(src, dst)
        return text

    # ---- parse ----
    def parse(self, detail: str) -> dict[str, Any]:
        text = self.normalize(detail)
        clauses: list[dict[str, Any]] = []
        warnings: list[str] = []
        conditions: list[dict[str, Any]] = []
        seen: set[str] = set()
        connectors: list[str] = []
        segment_count = 0

        raw_segments = [s.strip() for s in SEGMENT_SPLIT.split(text) if s.strip()]
        segment_count = len(raw_segments)
        for segment in raw_segments:
            pieces = CONNECTOR_RE.split(segment)
            # pieces alternates text/connector/text...
            for i in range(0, len(pieces), 2):
                piece = pieces[i].strip()
                if i + 1 < len(pieces):
                    connectors.append(pieces[i + 1])
                if not piece:
                    continue
                matched_tpl: CompiledTemplate | None = None
                match: re.Match[str] | None = None
                for tpl in self.templates:
                    if not tpl.enabled:
                        continue
                    m = tpl.regex.search(piece)
                    if m is not None and not _same_period_ok(tpl, m):
                        m = None
                    if m is not None:
                        matched_tpl = tpl
                        match = m
                        break
                if matched_tpl is None or match is None:
                    clauses.append(
                        {
                            "raw": piece,
                            "normalized": piece,
                            "status": "unrecognized",
                            "rule_id": None,
                            "matched_text": "",
                            "conditions": [],
                            "reason": "no_template",
                        }
                    )
                    warnings.append("未识别：" + piece)
                    continue
                emitted = self._emit_conditions(matched_tpl, match)
                clause_conditions: list[dict[str, Any]] = []
                for cond in emitted:
                    key = json.dumps(cond, ensure_ascii=False, sort_keys=True)
                    if key in seen:
                        continue
                    seen.add(key)
                    conditions.append(cond)
                    clause_conditions.append(cond)
                clauses.append(
                    {
                        "raw": piece,
                        "normalized": piece,
                        "status": "recognized",
                        "rule_id": matched_tpl.id,
                        "matched_text": match.group(0),
                        "conditions": clause_conditions,
                        "reason": "",
                    }
                )

        # IR has one top-level logic. Pure "A 或 B" can be expressed as OR; once
        # punctuation creates multiple groups, mixing OR/AND cannot be
        # represented flat, so keep AND (future grammar versions may extend the
        # expression tree).
        logic = (
            "or"
            if segment_count == 1 and connectors and all(c in ("或", "或者") for c in connectors)
            else "and"
        )
        ir = {"version": 1, "logic": logic, "conditions": conditions}
        return {
            "ir": ir,
            "explanation": explain_conditions(conditions),
            "clauses": clauses,
            "warnings": warnings,
        }

    def _emit_conditions(
        self, tpl: CompiledTemplate, match: re.Match[str]
    ) -> list[dict[str, Any]]:
        matched_text = match.group(0)
        out: list[dict[str, Any]] = []
        for raw in tpl.emit:
            if not isinstance(raw, dict):
                raise GrammarError(f"template {tpl.id}: emit entry must be an object")
            field = str(raw.get("field") or "").strip()
            if not field:
                raise GrammarError(f"template {tpl.id}: emit field is required")
            op = _resolve_op(raw.get("op"), tpl, match, matched_text, self)
            value_spec = raw.get("value")
            transform = raw.get("value_transform")
            if transform == "bool_absent":
                capture = str(value_spec)
                raw_val = match.groupdict().get(capture)
                value: Any = not bool(raw_val)
            else:
                value = _resolve_value(value_spec, tpl, match)
                if isinstance(raw.get("value_map"), dict) and isinstance(value, str):
                    value = raw["value_map"].get(value, value)
            if raw.get("sort") and isinstance(value, list):
                try:
                    value = sorted(float(v) for v in value)
                except (TypeError, ValueError) as exc:
                    raise GrammarError(f"template {tpl.id}: cannot sort value {value!r}") from exc
                value = [int(v) if v.is_integer() else v for v in value]
            cond: dict[str, Any] = {"field": field, "op": op, "value": value}
            for key in ("window", "window2"):
                window_spec = raw.get(key)
                if window_spec is None:
                    continue
                cond[key] = _resolve_window_value(window_spec, tpl, match)
            if "offset" in raw:
                offset = _resolve_offset(raw.get("offset"), tpl, match, matched_text)
                if offset:
                    cond["offset"] = offset
            out.append(cond)
        return out


def _resolve_offset(spec: Any, tpl: CompiledTemplate, match: re.Match[str], matched_text: str) -> int:
    if isinstance(spec, int):
        value = spec
    elif isinstance(spec, dict):
        value = int(spec.get("default", 0))
        for rule in spec.get("text_contains") or []:
            if not isinstance(rule, dict):
                raise GrammarError(f"template {tpl.id}: invalid offset rule")
            if any(str(w) in matched_text for w in rule.get("words") or []):
                value = int(rule.get("value", 0))
                break
    else:
        raise GrammarError(f"template {tpl.id}: invalid offset spec {spec!r}")
    if value not in (0, 1):
        raise GrammarError(f"template {tpl.id}: offset must be 0 or 1")
    return value


def _resolve_window_value(spec: Any, tpl: CompiledTemplate, match: re.Match[str]) -> int:
    if isinstance(spec, str):
        raw = match.groupdict().get(spec)
        if raw is None or raw == "":
            raise GrammarError(f"template {tpl.id}: missing {spec!r} capture")
        if tpl.captures.get(spec) == "period":
            return _period_to_window(raw, tpl.id)
        try:
            return int(raw)
        except ValueError as exc:
            raise GrammarError(f"template {tpl.id}: window capture {spec!r} is not an integer") from exc
    try:
        return int(spec)
    except (TypeError, ValueError) as exc:
        raise GrammarError(f"template {tpl.id}: invalid window value {spec!r}") from exc


def _period_to_window(raw: str, tpl_id: str) -> int:
    text = raw.strip().lower().replace(" ", "")
    if text.startswith("ma"):
        text = text[2:]
    digits = "".join(ch for ch in text if ch.isdigit())
    if digits:
        value = int(digits)
    elif "半年" in text:
        value = 120
    elif "季" in text:
        value = 60
    elif "月" in text:
        value = 20
    elif "年" in text:
        value = 250
    else:
        raise GrammarError(f"template {tpl_id}: unsupported period {raw!r}")
    if value not in (5, 10, 20, 60, 120, 250):
        raise GrammarError(f"template {tpl_id}: unsupported moving-average period {raw!r}")
    return value


def _resolve_op(
    spec: Any,
    tpl: CompiledTemplate,
    match: re.Match[str],
    matched_text: str,
    grammar: Grammar,
) -> str:
    if isinstance(spec, dict):
        default = str(spec.get("default") or "")
        if default not in ALLOWED_OPS:
            raise GrammarError(f"template {tpl.id}: invalid default op {default!r}")
        for rule in spec.get("text_contains") or []:
            if not isinstance(rule, dict):
                raise GrammarError(f"template {tpl.id}: invalid op rule")
            op = str(rule.get("op") or "")
            if op not in ALLOWED_OPS:
                raise GrammarError(f"template {tpl.id}: invalid op {op!r}")
            words = rule.get("words") or []
            if any(str(w) in matched_text for w in words):
                return op
        return default
    if isinstance(spec, str):
        if spec in tpl.captures:
            raw = match.groupdict().get(spec)
            if raw is None or raw == "":
                raise GrammarError(f"template {tpl.id}: missing op capture {spec!r}")
            op = grammar.op_word_to_code.get(raw)
            if op is None:
                raise GrammarError(f"template {tpl.id}: unknown operator word {raw!r}")
            return op
        if spec in ALLOWED_OPS:
            return spec
    raise GrammarError(f"template {tpl.id}: invalid op spec {spec!r}")


def _resolve_value(spec: Any, tpl: CompiledTemplate, match: re.Match[str]) -> Any:
    if isinstance(spec, str):
        if spec in tpl.captures:
            raw = match.groupdict().get(spec)
            ctype = tpl.captures[spec]
            if ctype == "int":
                return int(raw) if raw not in (None, "") else None
            if ctype == "number":
                val = float(raw) if raw not in (None, "") else None
                if val is None:
                    return None
                return int(val) if val.is_integer() else val
            return raw
        return spec
    if isinstance(spec, list):
        return [_resolve_value(item, tpl, match) for item in spec]
    if isinstance(spec, bool) or isinstance(spec, (int, float)):
        return spec
    if spec is None:
        return None
    raise GrammarError(f"template {tpl.id}: invalid value spec {spec!r}")


# ---- explanation (matches the Go implementation's Chinese wording) ----
_FIELD_LABELS = {
    "pct_chg": "涨幅(%)",
    "amplitude": "振幅(%)",
    "open_pct": "开盘涨幅(%)",
    "high_ratio": "最高/昨收",
    "close": "股价(元)",
    "free_float_mktcap": "自由流通市值(亿)",
    "total_mktcap": "总市值(亿)",
    "consecutive_count": "连板数",
    "list_days": "上市天数",
    "prev_limit_up": "昨日涨停",
    "prev_limit_down": "昨日跌停",
    "prev_consecutive_count": "昨日连板数",
    "is_st": "ST",
    "board": "板块",
    "open_limit": "开盘涨停",
    "window_range_pct": "区间高低差(%)",
    "window_amplitude_pct": "区间振幅(%)",
    "close_vs_ma_pct": "股价相对均线(%)",
    "ma_compare_pct": "均线相对均线(%)",
    "ma_vs_prev_ma_pct": "均线相对昨日均线(%)",
    "price_cross_up_ma": "股价上穿均线",
    "price_cross_down_ma": "股价下穿均线",
    "ma_cross_up": "均线上穿（金叉）",
    "ma_cross_down": "均线下穿（死叉）",
    "had_consecutive_board": "曾连板",
    "had_limit_up": "曾涨停",
    "had_limit_down": "有跌停",
}
_BOARD_LABELS = {"main": "主板", "gem": "创业板", "star": "科创板", "bse": "北交所"}
_OP_TEXT = {"gt": ">", "gte": "≥", "lt": "<", "lte": "≤", "eq": "=", "neq": "≠"}
_DIRECT_OPS = {"gt", "gte", "lt", "lte"}


def _fmt_num(v: Any) -> str:
    if isinstance(v, float) and v.is_integer():
        return str(int(v))
    if isinstance(v, (int, float)) and math.isfinite(v):
        return f"{v:g}"
    return str(v)


def explain_condition(cond: dict[str, Any]) -> str:
    field = str(cond.get("field") or "")
    name = _FIELD_LABELS.get(field, field)
    window = cond.get("window")
    if field == "window_range_pct" and isinstance(window, int) and window > 0:
        name = f"近{window}日区间高低差(%)"
    if field == "window_amplitude_pct" and isinstance(window, int) and window > 0:
        name = f"近{window}日区间振幅(%)"
    window2 = cond.get("window2")
    offset = int(cond.get("offset") or 0)
    range_prefix = "前" if offset == 1 else "近"
    if field == "close_vs_ma_pct" and isinstance(window, int) and window > 0:
        name = f"股价相对{window}日均线(%)"
    elif field == "ma_compare_pct" and isinstance(window, int) and isinstance(window2, int) and window > 0 and window2 > 0:
        name = f"{window}日线相对{window2}日线(%)"
    elif field == "ma_vs_prev_ma_pct" and isinstance(window, int) and window > 0:
        name = f"{window}日均线相对昨日{window}日均线(%)"
    elif field == "price_cross_up_ma" and isinstance(window, int) and window > 0:
        name = f"股价上穿{window}日均线"
    elif field == "price_cross_down_ma" and isinstance(window, int) and window > 0:
        name = f"股价下穿{window}日均线"
    elif field == "ma_cross_up" and isinstance(window, int) and isinstance(window2, int) and window > 0 and window2 > 0:
        name = f"{window}日线上穿{window2}日线"
    elif field == "ma_cross_down" and isinstance(window, int) and isinstance(window2, int) and window > 0 and window2 > 0:
        name = f"{window}日线下穿{window2}日线"
    elif field == "had_consecutive_board" and isinstance(window, int) and window > 0:
        name = f"{range_prefix}{window}日曾连板"
    elif field == "had_limit_up" and isinstance(window, int) and window > 0:
        name = f"{range_prefix}{window}日曾涨停"
    elif field == "had_limit_down" and isinstance(window, int) and window > 0:
        name = f"{range_prefix}{window}日有跌停"
    op = str(cond.get("op") or "")
    value = cond.get("value")
    if (
        field == "ma_compare_pct"
        and isinstance(window, int) and isinstance(window2, int) and window > 0 and window2 > 0
        and op in _DIRECT_OPS and isinstance(value, (int, float)) and value == 0
    ):
        return f"{window}日线 {_OP_TEXT[op]} {window2}日线"
    if (
        field == "close_vs_ma_pct"
        and isinstance(window, int) and window > 0
        and op in _DIRECT_OPS and isinstance(value, (int, float)) and value == 0
    ):
        return f"股价 {_OP_TEXT[op]} {window}日均线"
    if (
        field == "ma_vs_prev_ma_pct"
        and isinstance(window, int) and window > 0
        and op in _DIRECT_OPS and isinstance(value, (int, float)) and value == 0
    ):
        return f"{window}日均线 {_OP_TEXT[op]} 昨日{window}日均线"
    if op == "between" and isinstance(value, list) and len(value) == 2:
        return f"{name} {_fmt_num(value[0])} ~ {_fmt_num(value[1])}"
    if op == "in":
        if isinstance(value, list):
            if field == "board":
                return f"{name} ∈ " + "/".join(_BOARD_LABELS.get(str(b), str(b)) for b in value)
            return f"{name} ∈ " + "/".join(_fmt_num(v) for v in value)
        if field == "board":
            return f"{name} ∈ {_BOARD_LABELS.get(str(value), str(value))}"
        return f"{name} ∈ {_fmt_num(value)}"
    if op in ("eq", "neq"):
        if isinstance(value, bool):
            if field == "open_limit":
                return "开盘价 = 涨停价" if value else "开盘价 ≠ 涨停价"
            if field == "prev_limit_up":
                return "昨日涨停" if value else "昨日未涨停"
            if field == "prev_limit_down":
                return "昨日跌停" if value else "昨日未跌停"
            if field in ("price_cross_up_ma", "price_cross_down_ma", "ma_cross_up", "ma_cross_down"):
                want = value if op == "eq" else (not value)
                if want:
                    return name
                return name.replace("上穿", "未上穿", 1) if "上穿" in name else name.replace("下穿", "未下穿", 1)
            if field in ("had_consecutive_board", "had_limit_up", "had_limit_down"):
                want = value if op == "eq" else (not value)
                if want:
                    return name
                if field == "had_consecutive_board":
                    return name.replace("曾连板", "未连板", 1)
                if field == "had_limit_up":
                    return name.replace("曾涨停", "未涨停", 1)
                return name.replace("有跌停", "无跌停", 1)
            return name if value else "非" + name
        if isinstance(value, str):
            return f"{name} {_OP_TEXT.get(op, op)} {_BOARD_LABELS.get(value, value)}"
        return f"{name} {_OP_TEXT.get(op, op)} {_fmt_num(value)}"
    return f"{name} {_OP_TEXT.get(op, op)} {_fmt_num(value)}"


def explain_conditions(conditions: list[dict[str, Any]]) -> list[str]:
    return [explain_condition(c) for c in conditions]


# ---- definition validation ----
def validate_definition(
    definition: Any, field_contract: dict[str, Any] | None = None
) -> dict[str, Any]:
    errors: list[str] = []
    warnings: list[str] = []
    try:
        grammar = Grammar(definition)
    except GrammarError as exc:
        return {"valid": False, "errors": [str(exc)], "warnings": []}

    # Per-template emit/capture structural validation (with or without contract).
    contract_fields: dict[str, dict[str, Any]] = {}
    if isinstance(field_contract, dict) and isinstance(field_contract.get("fields"), list):
        for f in field_contract["fields"]:
            if isinstance(f, dict) and isinstance(f.get("id"), str):
                contract_fields[f["id"]] = f
    if field_contract is not None and not contract_fields:
        errors.append("field_contract has no fields")
    if field_contract is None:
        warnings.append("field_contract not provided; field/op references were not verified")

    if field_contract is not None:
        for alias in grammar.aliases:
            if alias["target"] not in contract_fields:
                errors.append(f"alias {alias['phrase']!r} references unknown field {alias['target']!r}")

    for tpl in grammar.templates:
        if not tpl.examples:
            warnings.append(f"template {tpl.id}: no examples")
        for raw in tpl.emit:
            if not isinstance(raw, dict):
                errors.append(f"template {tpl.id}: emit entry must be an object")
                continue
            field = str(raw.get("field") or "")
            if not field:
                errors.append(f"template {tpl.id}: emit field is required")
                continue
            for key in ("op", "value"):
                if key not in raw:
                    errors.append(f"template {tpl.id}: emit {key} is required")
            op_spec = raw.get("op")
            possible_ops: list[str] = []
            if isinstance(op_spec, dict):
                default = str(op_spec.get("default") or "")
                if default not in ALLOWED_OPS:
                    errors.append(f"template {tpl.id}: invalid default op {default!r}")
                else:
                    possible_ops.append(default)
                for rule in op_spec.get("text_contains") or []:
                    if not isinstance(rule, dict) or str(rule.get("op") or "") not in ALLOWED_OPS:
                        errors.append(f"template {tpl.id}: invalid op rule")
                    else:
                        possible_ops.append(str(rule["op"]))
            elif isinstance(op_spec, str):
                if op_spec in tpl.captures:
                    if tpl.captures[op_spec] != "op":
                        errors.append(f"template {tpl.id}: op capture {op_spec!r} is not an op slot")
                    # ops known from the op token; collect from token definition.
                    for tok in _template_tokens(definition, tpl.id):
                        if tok.get("kind") == "op" and str(tok.get("capture") or "op") == op_spec:
                            possible_ops.extend(str(x) for x in tok.get("ops") or [])
                elif op_spec in ALLOWED_OPS:
                    possible_ops.append(op_spec)
                else:
                    errors.append(f"template {tpl.id}: invalid op {op_spec!r}")
            else:
                errors.append(f"template {tpl.id}: op is required")
            value_spec = raw.get("value")
            # Literal values/list (e.g. board ["main"]) and capture-name lists
            # (e.g. ["lo","hi"]) are both valid; captures were checked at compile.
            window_spec = raw.get("window")
            if isinstance(window_spec, str) and window_spec not in tpl.captures:
                errors.append(f"template {tpl.id}: unknown window capture {window_spec!r}")
            window2_spec = raw.get("window2")
            if isinstance(window2_spec, str) and window2_spec not in tpl.captures:
                errors.append(f"template {tpl.id}: unknown window2 capture {window2_spec!r}")
            if "offset" in raw:
                offset_spec = raw.get("offset")
                if isinstance(offset_spec, int):
                    if offset_spec not in (0, 1):
                        errors.append(f"template {tpl.id}: offset must be 0 or 1")
                elif isinstance(offset_spec, dict):
                    values = [offset_spec.get("default", 0)]
                    for rule in offset_spec.get("text_contains") or []:
                        if not isinstance(rule, dict):
                            errors.append(f"template {tpl.id}: invalid offset rule")
                        else:
                            values.append(rule.get("value", 0))
                    for value in values:
                        if value not in (0, 1):
                            errors.append(f"template {tpl.id}: offset must be 0 or 1")
                else:
                    errors.append(f"template {tpl.id}: invalid offset spec")
            if field_contract is not None:
                meta = contract_fields.get(field)
                if meta is None:
                    errors.append(f"template {tpl.id}: unknown field {field!r}")
                    continue
                domains = meta.get("domains") or []
                if domains and "screening" not in domains:
                    errors.append(f"template {tpl.id}: field {field!r} is not a screening field")
                allowed_ops = meta.get("ops") or ALLOWED_OPS
                for op in possible_ops:
                    if op not in allowed_ops:
                        errors.append(
                            f"template {tpl.id}: op {op!r} not allowed for field {field!r}"
                        )
                meta_window = bool(meta.get("window", False))
                if meta_window and window_spec is None:
                    errors.append(f"template {tpl.id}: field {field!r} requires window")
                if not meta_window and window_spec is not None:
                    errors.append(f"template {tpl.id}: field {field!r} does not support window")
                meta_window2 = bool(meta.get("window2", False))
                if meta_window2 and window2_spec is None:
                    errors.append(f"template {tpl.id}: field {field!r} requires window2")
                if not meta_window2 and window2_spec is not None:
                    errors.append(f"template {tpl.id}: field {field!r} does not support window2")
                if "offset" in raw:
                    offset_spec = raw.get("offset")
                    if not meta_window:
                        errors.append(f"template {tpl.id}: field {field!r} does not support offset")
                    elif not meta.get("offset_support"):
                        errors.append(f"template {tpl.id}: field {field!r} does not support offset")
                    elif isinstance(offset_spec, int):
                        if offset_spec not in (0, 1):
                            errors.append(f"template {tpl.id}: offset must be 0 or 1")
                    elif isinstance(offset_spec, dict):
                        values = [offset_spec.get("default", 0)]
                        for rule in offset_spec.get("text_contains") or []:
                            if not isinstance(rule, dict):
                                errors.append(f"template {tpl.id}: invalid offset rule")
                            else:
                                values.append(rule.get("value", 0))
                        for value in values:
                            if value not in (0, 1):
                                errors.append(f"template {tpl.id}: offset must be 0 or 1")
                    else:
                        errors.append(f"template {tpl.id}: invalid offset spec")
                allowed_windows = meta.get("windows") or []
                if allowed_windows:
                    for key, spec in (("window", window_spec), ("window2", window2_spec)):
                        if isinstance(spec, int) and spec not in allowed_windows:
                            errors.append(
                                f"template {tpl.id}: {key} {spec} is not a supported period for {field!r}"
                            )
    return {"valid": not errors, "errors": errors, "warnings": warnings}


def _template_tokens(definition: Any, template_id: str) -> list[dict[str, Any]]:
    if not isinstance(definition, dict):
        return []
    for raw in definition.get("templates") or []:
        if isinstance(raw, dict) and str(raw.get("id") or "") == template_id:
            pattern = raw.get("pattern")
            if isinstance(pattern, list):
                return [t for t in pattern if isinstance(t, dict)]
    return []


def guide_from_definition(version: int, definition: dict[str, Any]) -> dict[str, Any]:
    """Public read-only summary of an active grammar version."""
    templates = definition.get("templates") or []
    out_templates = []
    for raw in templates:
        if not isinstance(raw, dict):
            continue
        fields: list[str] = []
        for emit in raw.get("emit") or []:
            if isinstance(emit, dict) and emit.get("field"):
                f = str(emit["field"])
                if f not in fields:
                    fields.append(f)
        out_templates.append(
            {
                "id": str(raw.get("id") or ""),
                "category": str(raw.get("category") or ""),
                "priority": raw.get("priority", 100),
                "enabled": bool(raw.get("enabled", True)),
                "fields": fields,
                "examples": list(raw.get("examples") or []),
            }
        )
    return {
        "grammar_version": version,
        "schema_version": definition.get("schema_version", 1),
        "operator_words": definition.get("operator_words") or {},
        "units": definition.get("units") or {},
        "aliases": definition.get("aliases") or [],
        "synonyms": definition.get("synonyms") or [],
        "exclude_words": definition.get("exclude_words") or [],
        "templates": out_templates,
        "examples": definition.get("examples") or [],
    }
