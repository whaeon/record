"""Unit tests for the security-pool membership diff (T-93).

Run from ``services/datasource``:
    python -m unittest discover -s tests -t .
"""

from __future__ import annotations

import unittest

from app.memberships import Membership, diff_memberships


def member(code: str, name: str = "X", board: str = "main", list_date: str = "2010-01-04", is_st: bool = False):
    return Membership(code=code, name=name, board=board, list_date=list_date, is_st=is_st)


def row(code: str, name: str = "X", board: str = "main", list_date: str = "2010-01-04", is_st: bool = False):
    return {
        "code": code,
        "name": name,
        "board": board,
        "list_date": list_date,
        "is_st": is_st,
    }


class DiffTest(unittest.TestCase):
    def test_new_code_opens_interval(self) -> None:
        diff = diff_memberships({}, [row("000001")], "2026-12-14")
        self.assertEqual([m.code for m in diff.opened], ["000001"])
        self.assertEqual(diff.closed, [])
        self.assertEqual(diff.replaced, [])
        self.assertEqual(diff.total, 1)

    def test_unchanged_code_writes_nothing(self) -> None:
        current = {"000001": member("000001")}
        diff = diff_memberships(current, [row("000001")], "2026-12-14")
        self.assertEqual(diff.total, 0)

    def test_missing_code_closes_interval(self) -> None:
        current = {"000001": member("000001"), "000002": member("000002")}
        diff = diff_memberships(current, [row("000001")], "2026-12-14")
        self.assertEqual(diff.closed, ["000002"])
        self.assertEqual(diff.opened, [])

    def test_rename_replaces_interval(self) -> None:
        current = {"000001": member("000001", name="旧名")}
        diff = diff_memberships(current, [row("000001", name="新名")], "2026-12-14")
        self.assertEqual(diff.closed, [])
        self.assertEqual([m.name for m in diff.replaced], ["新名"])
        self.assertEqual(diff.total, 1)

    def test_st_change_replaces_interval(self) -> None:
        current = {"000001": member("000001")}
        diff = diff_memberships(current, [row("000001", is_st=True)], "2026-12-14")
        self.assertEqual(len(diff.replaced), 1)
        self.assertTrue(diff.replaced[0].is_st)

    def test_list_date_change_replaces_interval(self) -> None:
        current = {"000001": member("000001", list_date="2010-01-04")}
        diff = diff_memberships(current, [row("000001", list_date="2010-01-05")], "2026-12-14")
        self.assertEqual(len(diff.replaced), 1)

    def test_reentry_after_retirement_opens_new_interval(self) -> None:
        # A retired code is no longer in the open set, so a snapshot that brings
        # it back simply opens a fresh interval.
        current = {"000002": member("000002")}
        diff = diff_memberships(current, [row("000002"), row("000001")], "2026-12-14")
        self.assertEqual([m.code for m in diff.opened], ["000001"])

    def test_duplicate_rows_in_snapshot_are_deduped(self) -> None:
        diff = diff_memberships({}, [row("000001"), row("000001")], "2026-12-14")
        self.assertEqual(len(diff.opened), 1)

    def test_empty_snapshot_is_ignored(self) -> None:
        # An empty/failed snapshot never reaches the diff (validation gates it),
        # but the pure function must still be total.
        diff = diff_memberships({"000001": member("000001")}, [], "2026-12-14")
        self.assertEqual(diff.closed, ["000001"])

    def test_rows_without_code_are_skipped(self) -> None:
        diff = diff_memberships({}, [{"code": "", "name": "x"}, row("000001")], "2026-12-14")
        self.assertEqual([m.code for m in diff.opened], ["000001"])


if __name__ == "__main__":
    unittest.main()
