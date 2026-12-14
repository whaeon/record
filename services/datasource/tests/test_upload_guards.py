"""Guards for the TDX upload endpoint (T-107): staging, ZIP limits, traversal.

Run from ``services/datasource``:
    python -m unittest discover -s tests -t .
"""

from __future__ import annotations

import io
import os
import tempfile
import unittest
import zipfile
from unittest import mock

from app import api_uploads


class FakeUpload:
    def __init__(self, filename: str, payload: bytes) -> None:
        self.filename = filename
        self.file = io.BytesIO(payload)


class UploadGuardTest(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = tempfile.mkdtemp(prefix="tdx-test-")
        self.addCleanup(lambda: __import__("shutil").rmtree(self.directory, ignore_errors=True))

    def write_zip(self, entries: dict[str, bytes]) -> str:
        path = os.path.join(self.directory, "upload.zip")
        with zipfile.ZipFile(path, "w") as zf:
            for name, payload in entries.items():
                zf.writestr(name, payload)
        return path

    def test_save_upload_rejects_oversized_file(self) -> None:
        upload = FakeUpload("sh600519.day", b"\x00" * 64)
        with mock.patch.object(api_uploads, "MAX_REQUEST_BYTES", 32):
            with self.assertRaises(ValueError):
                api_uploads._save_upload(upload, self.directory, 0)

    def test_zip_skips_traversal_and_junk(self) -> None:
        path = self.write_zip(
            {
                "vipdoc/sh/lday/sh600519.day": b"\x00" * 32,
                "../../etc/sh600519.day": b"\x00" * 32,
                "vipdoc/sh/lday/notes.txt": b"ignore",
                "__MACOSX/._sh600519.day": b"meta",
            }
        )
        out = api_uploads._extract_zip(path, self.directory, 0)
        names = sorted(name for _, name in out)
        # Traversal and Apple metadata are dropped; extension filtering happens
        # later in _collect, so the plain notes.txt is already returned here.
        self.assertEqual(names, ["notes.txt", "sh600519.day"])
        for target, _ in out:
            self.assertTrue(os.path.realpath(target).startswith(os.path.realpath(self.directory)))

    def test_zip_uncompressed_limit(self) -> None:
        path = self.write_zip({"sh600519.day": b"\x00" * 64})
        with mock.patch.object(api_uploads, "MAX_UNCOMPRESSED_BYTES", 16):
            with self.assertRaises(ValueError):
                api_uploads._extract_zip(path, self.directory, 0)

    def test_zip_file_count_limit(self) -> None:
        path = self.write_zip({"sh600519.day": b"\x00" * 32, "sz000001.day": b"\x00" * 32})
        with mock.patch.object(api_uploads, "MAX_FILES", 1):
            with self.assertRaises(ValueError):
                api_uploads._extract_zip(path, self.directory, 0)


if __name__ == "__main__":
    unittest.main()
