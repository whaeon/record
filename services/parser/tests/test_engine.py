"""Unit tests for the declarative parser engine and grammar v1."""

from __future__ import annotations

import json
import unittest
from pathlib import Path

from app.engine import (
    Grammar,
    GrammarError,
    explain_conditions,
    guide_from_definition,
    validate_definition,
)

APP_DIR = Path(__file__).resolve().parent.parent / "app"
GRAMMAR_V1 = json.loads((APP_DIR / "grammar_v1.json").read_text(encoding="utf-8"))

FIELD_CONTRACT = {
    "version": 1,
    "fields": [
        {"id": "pct_chg", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "amplitude", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "open_pct", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "high_ratio", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "close", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening"], "window": False},
        {"id": "free_float_mktcap", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "consecutive_count", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "list_days", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening"], "window": False},
        {"id": "prev_limit_up", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening"], "window": False},
        {"id": "prev_consecutive_count", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening"], "window": False},
        {"id": "is_st", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "board", "value_type": "board", "ops": ["in", "eq", "neq"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "open_limit", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "window_range_pct", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening"], "window": True},
        {"id": "window_amplitude_pct", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening"], "window": True},
    ],
}


def cond_set(conditions):
    return {(c["field"], c["op"], c.get("window", 0), json.dumps(c["value"], ensure_ascii=False, sort_keys=True)) for c in conditions}


class EngineTest(unittest.TestCase):
    def setUp(self) -> None:
        self.g = Grammar(GRAMMAR_V1)

    def test_v1_validates_against_contract(self) -> None:
        report = validate_definition(GRAMMAR_V1, FIELD_CONTRACT)
        self.assertTrue(report["valid"], report)
        self.assertEqual(report["errors"], [])

    def test_current_strategy_details_parse_like_before(self) -> None:
        res = self.g.parse(
            "最近10个交易日内区间最高价超过区间最低价15%,非ST,非新股与次新股,主板,开盘价不等于涨停价,"
            "自由流通市值大于20亿小于150亿,上个交易日未涨停,股价在25元以下"
        )
        self.assertEqual(res["warnings"], [])
        got = cond_set(res["ir"]["conditions"])
        want = cond_set([
            {"field": "window_amplitude_pct", "op": "gt", "window": 10, "value": 15},
            {"field": "is_st", "op": "eq", "value": False},
            {"field": "list_days", "op": "gte", "value": 60},
            {"field": "board", "op": "in", "value": ["main"]},
            {"field": "open_limit", "op": "eq", "value": False},
            {"field": "free_float_mktcap", "op": "between", "value": [20, 150]},
            {"field": "prev_limit_up", "op": "eq", "value": False},
            {"field": "close", "op": "lte", "value": 25},
        ])
        self.assertEqual(got, want)
        self.assertEqual(res["ir"]["logic"], "and")

        res2 = self.g.parse("昨日的涨停，主板，非ST，股价低于25，当日开盘价大于3个点")
        self.assertEqual(res2["warnings"], [])
        want2 = cond_set([
            {"field": "prev_limit_up", "op": "eq", "value": True},
            {"field": "board", "op": "in", "value": ["main"]},
            {"field": "is_st", "op": "eq", "value": False},
            {"field": "close", "op": "lte", "value": 25},
            {"field": "open_pct", "op": "gt", "value": 3},
        ])
        self.assertEqual(cond_set(res2["ir"]["conditions"]), want2)

    def test_synonyms_and_chinese_numbers(self) -> None:
        for text in ("非ST", "不是ST", "去除ST", "排除ST", "不要ST", "避开ST", "规避ST"):
            res = self.g.parse(text)
            self.assertEqual(res["warnings"], [], text)
            self.assertEqual(cond_set(res["ir"]["conditions"]), cond_set([
                {"field": "is_st", "op": "eq", "value": False}
            ]))
        res = self.g.parse("自由流通市值二十亿到一百五十亿")
        self.assertEqual(res["warnings"], [])
        self.assertEqual(res["ir"]["conditions"], [
            {"field": "free_float_mktcap", "op": "between", "value": [20, 150]}
        ])
        res = self.g.parse("自由流通市值低于十亿")
        self.assertEqual(res["ir"]["conditions"], [
            {"field": "free_float_mktcap", "op": "lte", "value": 10}
        ])

    def test_comparators_and_ranges(self) -> None:
        cases = [
            ("股价高于25元", "close", "gte", 25),
            ("涨幅低于3%", "pct_chg", "lt", 3),
            ("涨幅大于5%", "pct_chg", "gt", 5),
            ("连板大于2", "consecutive_count", "gt", 2),
            ("连板小于3", "consecutive_count", "lt", 3),
            ("开盘涨幅大于3个点", "open_pct", "gt", 3),
        ]
        for text, field, op, value in cases:
            res = self.g.parse(text)
            self.assertEqual(res["warnings"], [], text)
            self.assertEqual(res["ir"]["conditions"], [{"field": field, "op": op, "value": value}], text)
        res = self.g.parse("振幅5%-15%")
        self.assertEqual(res["ir"]["conditions"], [
            {"field": "amplitude", "op": "between", "value": [5, 15]}
        ])

    def test_window_amplitude_vs_range(self) -> None:
        res = self.g.parse("近10个交易日区间振幅(%) > 15")
        self.assertEqual(res["warnings"], [])
        self.assertEqual(res["ir"]["conditions"][0], {
            "field": "window_amplitude_pct", "op": "gt", "window": 10, "value": 15
        })
        res2 = self.g.parse("最近10个交易日内区间最高价超过区间最低价15%")
        self.assertEqual(res2["warnings"], [])
        self.assertEqual(res2["ir"]["conditions"][0], {
            "field": "window_amplitude_pct", "op": "gt", "window": 10, "value": 15
        })

    def test_prev_limit_up_true_false(self) -> None:
        cases = {
            "昨日涨停": True,
            "昨日的涨停": True,
            "昨日的涨停板": True,
            "上一交易日的涨停": True,
            "上个交易日未涨停": False,
            "昨天没涨停": False,
            "昨日没有涨停": False,
        }
        for text, want in cases.items():
            res = self.g.parse(text)
            self.assertEqual(res["warnings"], [], text)
            self.assertEqual(res["ir"]["conditions"], [
                {"field": "prev_limit_up", "op": "eq", "value": want}
            ], text)

    def test_first_board_and_prev_first_board_templates(self) -> None:
        definition = json.loads(json.dumps(GRAMMAR_V1))
        definition["templates"].append({
            "id": "shouban_first_board",
            "category": "连板与振幅",
            "priority": 100,
            "enabled": True,
            "pattern": [{"kind": "literal", "text": "首板"}],
            "emit": [{"field": "consecutive_count", "op": "eq", "value": 1}],
            "examples": ["首板"],
        })
        definition["templates"].append({
            "id": "zuori_shouban",
            "category": "连板与振幅",
            "priority": 110,
            "enabled": True,
            "pattern": [{"kind": "literal", "text": "昨日首板"}],
            "emit": [{"field": "prev_consecutive_count", "op": "eq", "value": 1}],
            "examples": ["昨日首板"],
        })
        report = validate_definition(definition, FIELD_CONTRACT)
        self.assertTrue(report["valid"], report)

        g = Grammar(definition)
        today = g.parse("首板，非ST，股价低于25")
        self.assertEqual(today["warnings"], [])
        self.assertEqual(cond_set(today["ir"]["conditions"]), cond_set([
            {"field": "consecutive_count", "op": "eq", "value": 1},
            {"field": "is_st", "op": "eq", "value": False},
            {"field": "close", "op": "lte", "value": 25},
        ]))
        yesterday = g.parse("昨日首板，非ST")
        self.assertEqual(yesterday["warnings"], [])
        # Higher-priority literal "昨日首板" must win over substring "首板".
        self.assertEqual(cond_set(yesterday["ir"]["conditions"]), cond_set([
            {"field": "prev_consecutive_count", "op": "eq", "value": 1},
            {"field": "is_st", "op": "eq", "value": False},
        ]))
        self.assertIn("昨日连板数 = 1", explain_conditions(yesterday["ir"]["conditions"]))

    def test_unknown_is_not_fatal(self) -> None:
        res = self.g.parse("非ST,近期有资金流入")
        self.assertEqual(len(res["ir"]["conditions"]), 1)
        self.assertEqual(res["warnings"], ["未识别：近期有资金流入"])
        res2 = self.g.parse("有资金流入")
        self.assertEqual(res2["ir"], {"version": 1, "logic": "and", "conditions": []})
        self.assertEqual(res2["explanation"], [])
        self.assertEqual(len(res2["warnings"]), 1)

    def test_connectors_and_or(self) -> None:
        res = self.g.parse("非ST或主板")
        self.assertEqual(res["warnings"], [])
        self.assertEqual(res["ir"]["logic"], "or")
        self.assertEqual(len(res["ir"]["conditions"]), 2)
        res_and = self.g.parse("非ST且主板")
        self.assertEqual(res_and["ir"]["logic"], "and")
        self.assertEqual(len(res_and["ir"]["conditions"]), 2)
        # Mixed punctuation + connector cannot be represented flat: keep AND.
        mixed = self.g.parse("开盘涨幅大于3个点，非ST或主板")
        self.assertEqual(mixed["ir"]["logic"], "and")
        # A bare "次新" is not one of the old standalone templates.
        bare = self.g.parse("次新")
        self.assertEqual(len(bare["warnings"]), 1)

    def test_explanations(self) -> None:
        exploded = explain_conditions([
            {"field": "window_amplitude_pct", "op": "gt", "window": 10, "value": 15},
            {"field": "free_float_mktcap", "op": "between", "value": [20, 150]},
            {"field": "open_limit", "op": "eq", "value": False},
            {"field": "prev_limit_up", "op": "eq", "value": False},
            {"field": "board", "op": "in", "value": ["main", "gem"]},
        ])
        self.assertEqual(exploded, [
            "近10日区间振幅(%) > 15",
            "自由流通市值(亿) 20 ~ 150",
            "开盘价 ≠ 涨停价",
            "昨日未涨停",
            "板块 ∈ 主板/创业板",
        ])

    def test_validation_errors(self) -> None:
        bad = json.loads(json.dumps(GRAMMAR_V1))
        bad["templates"][0]["emit"][0]["field"] = "no_such_field"
        report = validate_definition(bad, FIELD_CONTRACT)
        self.assertFalse(report["valid"])
        self.assertTrue(any("unknown field" in e for e in report["errors"]))
        dup = json.loads(json.dumps(GRAMMAR_V1))
        dup["templates"].append(json.loads(json.dumps(dup["templates"][0])))
        self.assertFalse(validate_definition(dup, FIELD_CONTRACT)["valid"])
        bad_schema = json.loads(json.dumps(GRAMMAR_V1))
        bad_schema["schema_version"] = 2
        self.assertFalse(validate_definition(bad_schema, FIELD_CONTRACT)["valid"])
        with self.assertRaises(GrammarError):
            Grammar({"schema_version": 1})

    def test_guide(self) -> None:
        guide = guide_from_definition(1, GRAMMAR_V1)
        self.assertEqual(guide["grammar_version"], 1)
        self.assertGreaterEqual(len(guide["templates"]), 15)
        self.assertTrue(all(t["examples"] for t in guide["templates"]))
        self.assertIn("aliases", guide)
        self.assertIn("synonyms", guide)


if __name__ == "__main__":
    unittest.main()
