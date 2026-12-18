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
        {"id": "close_vs_ma_pct", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": True, "windows": [5, 10, 20, 60, 120, 250]},
        {"id": "ma_compare_pct", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": True, "window2": True, "windows": [5, 10, 20, 60, 120, 250]},
        {"id": "price_cross_up_ma", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening", "trade_trigger"], "window": True, "windows": [5, 10, 20, 60, 120, 250]},
        {"id": "price_cross_down_ma", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening", "trade_trigger"], "window": True, "windows": [5, 10, 20, 60, 120, 250]},
        {"id": "ma_cross_up", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening", "trade_trigger"], "window": True, "window2": True, "windows": [5, 10, 20, 60, 120, 250]},
        {"id": "ma_cross_down", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening", "trade_trigger"], "window": True, "window2": True, "windows": [5, 10, 20, 60, 120, 250]},
        {"id": "total_mktcap", "value_type": "number", "ops": ["gt", "gte", "lt", "lte", "eq", "neq", "in", "between"], "domains": ["screening", "trade_trigger"], "window": False},
        {"id": "had_consecutive_board", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening"], "window": True},
        {"id": "had_limit_down", "value_type": "bool", "ops": ["eq", "neq"], "domains": ["screening"], "window": True},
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

    def test_ma_templates_periods_crosses(self) -> None:
        definition = json.loads(json.dumps(GRAMMAR_V1))
        definition["templates"].extend([
            {
                "id": "price_vs_ma", "category": "均线", "priority": 130, "enabled": True,
                "pattern": [
                    {"kind": "literal", "values": ["股价", "价格", "收盘价"]},
                    {"kind": "literal", "values": ["高于", "大于", "站上", "低于", "小于", "跌破"]},
                    {"kind": "capture", "name": "p", "type": "period"},
                ],
                "emit": [{"field": "close_vs_ma_pct", "op": {"default": "gt", "text_contains": [{"words": ["低于", "小于", "跌破"], "op": "lt"}]}, "value": 0, "window": "p"}],
                "examples": ["股价低于10日线", "股价站上5日线"],
            },
            {
                "id": "price_cross_up_ma", "category": "均线", "priority": 140, "enabled": True,
                "pattern": [
                    {"kind": "literal", "values": ["股价", "价格", "收盘价"]},
                    {"kind": "literal", "values": ["上穿"]},
                    {"kind": "capture", "name": "p", "type": "period"},
                ],
                "emit": [{"field": "price_cross_up_ma", "op": "eq", "value": True, "window": "p"}],
                "examples": ["股价上穿5日线"],
            },
            {
                "id": "price_cross_down_ma", "category": "均线", "priority": 140, "enabled": True,
                "pattern": [
                    {"kind": "literal", "values": ["股价", "价格", "收盘价"]},
                    {"kind": "literal", "values": ["下穿"]},
                    {"kind": "capture", "name": "p", "type": "period"},
                ],
                "emit": [{"field": "price_cross_down_ma", "op": "eq", "value": True, "window": "p"}],
                "examples": ["股价下穿20日线"],
            },
            {
                "id": "ma_vs_ma", "category": "均线", "priority": 130, "enabled": True,
                "pattern": [
                    {"kind": "capture", "name": "p1", "type": "period"},
                    {"kind": "literal", "values": ["高于", "大于", "低于", "小于"]},
                    {"kind": "capture", "name": "p2", "type": "period"},
                ],
                "emit": [{"field": "ma_compare_pct", "op": {"default": "gt", "text_contains": [{"words": ["低于", "小于"], "op": "lt"}]}, "value": 0, "window": "p1", "window2": "p2"}],
                "examples": ["5日线高于10日线", "10日线低于20日线"],
            },
            {
                "id": "ma_chain_3", "category": "均线", "priority": 140, "enabled": True,
                "pattern": [
                    {"kind": "capture", "name": "p1", "type": "period"},
                    {"kind": "literal", "values": ["高于", "大于"]},
                    {"kind": "capture", "name": "p2", "type": "period"},
                    {"kind": "literal", "values": ["高于", "大于"]},
                    {"kind": "capture", "name": "p3", "type": "period"},
                ],
                "emit": [
                    {"field": "ma_compare_pct", "op": "gt", "value": 0, "window": "p1", "window2": "p2"},
                    {"field": "ma_compare_pct", "op": "gt", "value": 0, "window": "p2", "window2": "p3"},
                ],
                "examples": ["5日线高于10日线高于20日线"],
            },
            {
                "id": "ma_cross_up", "category": "均线", "priority": 140, "enabled": True,
                "pattern": [
                    {"kind": "capture", "name": "p1", "type": "period"},
                    {"kind": "literal", "values": ["上穿", "金叉"]},
                    {"kind": "capture", "name": "p2", "type": "period"},
                ],
                "emit": [{"field": "ma_cross_up", "op": "eq", "value": True, "window": "p1", "window2": "p2"}],
                "examples": ["5日线上穿10日线", "5日线金叉10日线"],
            },
            {
                "id": "ma_cross_down", "category": "均线", "priority": 140, "enabled": True,
                "pattern": [
                    {"kind": "capture", "name": "p1", "type": "period"},
                    {"kind": "literal", "values": ["下穿", "死叉"]},
                    {"kind": "capture", "name": "p2", "type": "period"},
                ],
                "emit": [{"field": "ma_cross_down", "op": "eq", "value": True, "window": "p1", "window2": "p2"}],
                "examples": ["5日线下穿10日线", "5日线死叉10日线"],
            },
        ])
        report = validate_definition(definition, FIELD_CONTRACT)
        self.assertTrue(report["valid"], report)

        g = Grammar(definition)
        cases = [
            ("股价低于10日线", [{"field": "close_vs_ma_pct", "op": "lt", "value": 0, "window": 10}]),
            ("股价站上5日线", [{"field": "close_vs_ma_pct", "op": "gt", "value": 0, "window": 5}]),
            ("股价高于半年线", [{"field": "close_vs_ma_pct", "op": "gt", "value": 0, "window": 120}]),
            ("股价上穿20日均线", [{"field": "price_cross_up_ma", "op": "eq", "value": True, "window": 20}]),
            ("股价下穿5日线", [{"field": "price_cross_down_ma", "op": "eq", "value": True, "window": 5}]),
            ("5日线高于10日线", [{"field": "ma_compare_pct", "op": "gt", "value": 0, "window": 5, "window2": 10}]),
            ("10日线低于月线", [{"field": "ma_compare_pct", "op": "lt", "value": 0, "window": 10, "window2": 20}]),
            ("5日线高于10日线高于20日线", [
                {"field": "ma_compare_pct", "op": "gt", "value": 0, "window": 5, "window2": 10},
                {"field": "ma_compare_pct", "op": "gt", "value": 0, "window": 10, "window2": 20},
            ]),
            ("5日线上穿10日线", [{"field": "ma_cross_up", "op": "eq", "value": True, "window": 5, "window2": 10}]),
            ("5日线金叉10日线", [{"field": "ma_cross_up", "op": "eq", "value": True, "window": 5, "window2": 10}]),
            ("5日线死叉10日线", [{"field": "ma_cross_down", "op": "eq", "value": True, "window": 5, "window2": 10}]),
        ]
        for text, want in cases:
            res = g.parse(text)
            self.assertEqual(res["warnings"], [], text)
            self.assertEqual(res["ir"]["conditions"], want, text)
        self.assertIn("5日线相对10日线(%) > 0", g.parse("5日线高于10日线")["explanation"])
        self.assertIn("5日线上穿10日线", g.parse("5日线上穿10日线")["explanation"])

    def test_window_events_total_mktcap_and_price_range(self) -> None:
        definition = json.loads(json.dumps(GRAMMAR_V1))
        definition["aliases"].append({"phrase": "总市值", "target": "total_mktcap"})
        definition["synonyms"].append({"from": "连扳", "to": "连板"})
        definition["templates"].extend([
            {
                "id": "total_mktcap_range", "category": "市值", "priority": 110, "enabled": True,
                "pattern": [
                    {"kind": "field", "field": "total_mktcap"},
                    {"kind": "gap", "max": 8, "non_digits": True},
                    {"kind": "capture", "name": "lo", "type": "number"},
                    {"kind": "literal", "text": "亿", "optional": True},
                    {"kind": "gap", "max": 8, "non_digits": True, "min": 1},
                    {"kind": "capture", "name": "hi", "type": "number"},
                    {"kind": "literal", "text": "亿", "optional": True},
                ],
                "emit": [{"field": "total_mktcap", "op": "between", "value": ["lo", "hi"], "sort": True}],
                "examples": ["总市值大于20亿小于150亿"],
            },
            {
                "id": "total_mktcap_single", "category": "市值", "priority": 100, "enabled": True,
                "pattern": [
                    {"kind": "field", "field": "total_mktcap"},
                    {"kind": "gap", "max": 8, "non_digits": True},
                    {"kind": "capture", "name": "value", "type": "number"},
                    {"kind": "literal", "text": "亿", "optional": True},
                ],
                "emit": [{
                    "field": "total_mktcap",
                    "op": {"default": "gte", "text_contains": [{"words": ["小于", "低于", "不超过", "不高于", "少于", "以下", "以内"], "op": "lte"}]},
                    "value": "value",
                }],
                "examples": ["总市值低于300亿"],
            },
            {
                "id": "close_price_range", "category": "价格", "priority": 120, "enabled": True,
                "pattern": [
                    {"kind": "field", "field": "close"},
                    {"kind": "gap", "max": 8, "non_digits": True},
                    {"kind": "capture", "name": "v1", "type": "number"},
                    {"kind": "gap", "max": 8, "non_digits": True, "min": 1},
                    {"kind": "capture", "name": "v2", "type": "number"},
                    {"kind": "literal", "text": "元", "optional": True},
                    {"kind": "literal", "values": ["以上", "以下", "以内"], "optional": True},
                ],
                "emit": [{"field": "close", "op": "between", "value": ["v1", "v2"], "sort": True}],
                "examples": ["股价在25元以下2元以上", "股价在2元以上25元以下"],
            },
            {
                "id": "window_had_consecutive_board", "category": "涨跌停", "priority": 120, "enabled": True,
                "pattern": [
                    {"kind": "literal", "values": ["最近", "近", "前"], "optional": True},
                    {"kind": "capture", "name": "n", "type": "int"},
                    {"kind": "literal", "text": "个", "optional": True},
                    {"kind": "literal", "text": "交易", "optional": True},
                    {"kind": "literal", "text": "日"},
                    {"kind": "literal", "values": ["内", "中", "里"], "optional": True},
                    {"kind": "literal", "text": "的", "optional": True},
                    {"kind": "literal", "values": ["曾", "曾经", "有过"], "optional": True},
                    {"kind": "literal", "text": "连板"},
                ],
                "emit": [{"field": "had_consecutive_board", "op": "eq", "value": True, "window": "n"}],
                "examples": ["前6个交易日曾连板", "近15个交易日曾连板"],
            },
            {
                "id": "window_had_limit_down", "category": "涨跌停", "priority": 120, "enabled": True,
                "pattern": [
                    {"kind": "literal", "values": ["最近", "近", "前"], "optional": True},
                    {"kind": "capture", "name": "n", "type": "int"},
                    {"kind": "literal", "text": "个", "optional": True},
                    {"kind": "literal", "text": "交易", "optional": True},
                    {"kind": "literal", "text": "日"},
                    {"kind": "literal", "values": ["内", "中", "里"], "optional": True},
                    {"kind": "literal", "text": "的", "optional": True},
                    {"kind": "literal", "values": ["有", "出现", "曾", "曾出现", "有过"], "optional": True},
                    {"kind": "literal", "text": "跌停"},
                ],
                "emit": [{"field": "had_limit_down", "op": "eq", "value": True, "window": "n"}],
                "examples": ["近5个交易日有跌停"],
            },
        ])
        report = validate_definition(definition, FIELD_CONTRACT)
        self.assertTrue(report["valid"], report)
        g = Grammar(definition)

        # Existing free-float wording keeps working unchanged.
        res = g.parse("自由流通市值大于20亿小于150亿")
        self.assertEqual(res["warnings"], [])
        self.assertEqual(res["ir"]["conditions"], [
            {"field": "free_float_mktcap", "op": "between", "value": [20, 150]}
        ])

        # Any positive N works for the consecutive-board window, including typo 连扳.
        for n in (1, 2, 3, 5, 6, 8, 10, 15, 20, 37, 60, 120, 250):
            for text in (
                f"前{n}个交易日曾连板",
                f"前{n}个交易日的曾连板",
                f"前{n}个交易日内曾连板",
                f"前{n}个交易日内的曾连板",
                f"前{n}个交易日曾连扳",
                f"前{n}个交易日的曾连扳",
                f"最近{n}个交易日的曾连板",
            ):
                res = g.parse(text)
                self.assertEqual(res["warnings"], [], text)
                self.assertEqual(res["ir"]["conditions"], [
                    {"field": "had_consecutive_board", "op": "eq", "value": True, "window": n}
                ], text)
        self.assertIn("近6日曾连板", g.parse("前6个交易日曾连扳")["explanation"])
        self.assertIn("近8日曾连板", g.parse("前8个交易日的曾连板")["explanation"])

        cases = [
            ("近5个交易日有跌停", [{"field": "had_limit_down", "op": "eq", "value": True, "window": 5}]),
            ("近5个交易日的跌停", [{"field": "had_limit_down", "op": "eq", "value": True, "window": 5}]),
            ("前8个交易日内的跌停", [{"field": "had_limit_down", "op": "eq", "value": True, "window": 8}]),
            ("最近20个交易日出现跌停", [{"field": "had_limit_down", "op": "eq", "value": True, "window": 20}]),
            ("总市值低于300亿", [{"field": "total_mktcap", "op": "lte", "value": 300}]),
            ("总市值大于20亿小于150亿", [{"field": "total_mktcap", "op": "between", "value": [20, 150]}]),
            ("股价在25元以下2元以上", [{"field": "close", "op": "between", "value": [2, 25]}]),
            ("股价在2元以上25元以下", [{"field": "close", "op": "between", "value": [2, 25]}]),
        ]
        for text, want in cases:
            res = g.parse(text)
            self.assertEqual(res["warnings"], [], text)
            self.assertEqual(res["ir"]["conditions"], want, text)
        self.assertIn("近5日有跌停", g.parse("近5个交易日有跌停")["explanation"])
        self.assertIn("总市值(亿) ≤ 300", g.parse("总市值低于300亿")["explanation"])
        self.assertIn("股价(元) 2 ~ 25", g.parse("股价在25元以下2元以上")["explanation"])
        # Single-threshold price wording must not be swallowed by the range template.
        single = g.parse("股价低于25元")
        self.assertEqual(single["warnings"], [])
        self.assertEqual(single["ir"]["conditions"], [{"field": "close", "op": "lte", "value": 25}])
        single2 = g.parse("股价低于2元")
        self.assertEqual(single2["ir"]["conditions"], [{"field": "close", "op": "lte", "value": 2}])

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
