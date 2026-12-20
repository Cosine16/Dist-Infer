import hashlib
import io
import json
from itertools import product
import tempfile
import unittest
from pathlib import Path
from threading import Event
from unittest.mock import patch

import models


class ModelTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(dir=Path(__file__).parent)
        self.addCleanup(tmp.cleanup)
        self.store = Path(tmp.name)
        self.enterContext(patch.object(models, "STORE", self.store))
        self.opener = self.enterContext(patch.object(models, "build_opener"))
        self.data = b"GGUF" + bytes(128)
        self.digest = hashlib.sha256(self.data).hexdigest()

    def fetch(self, digest=None, source=models.OFFICIAL):
        self.opener.return_value.open.return_value = io.BytesIO(self.data)
        return models.download("demo/model.gguf", digest or self.digest, source,
                               "http://localhost:7890", lambda _: None, Event())

    def test_sources_proxy_and_delete(self):
        for source in (models.OFFICIAL, "https://mirror.example"):
            path = self.fetch(source=source)
            self.opener.return_value.open.assert_called_with(source + "/demo/model.gguf", timeout=30)
            self.assertEqual(self.opener.call_args.args[0].proxies["https"], "http://localhost:7890")
            self.assertEqual(path.read_bytes(), self.data)
            self.assertTrue(models.owned(path))
            models.remove(path)
            self.assertFalse(path.exists())

    def test_failed_verification(self):
        with self.assertRaises(ValueError):
            self.fetch("0" * 64)
        self.assertFalse(list(self.store.iterdir()))

    def test_existing_file(self):
        path = self.store / "model.gguf"
        path.write_bytes(b"existing")
        with self.assertRaises(FileExistsError):
            self.fetch()
        with self.assertRaises(ValueError):
            models.remove(path)
        self.assertEqual(path.read_bytes(), b"existing")

    def test_modified_file(self):
        path = self.fetch()
        path.write_bytes(b"changed")
        with self.assertRaises(ValueError):
            models.remove(path)
        self.assertTrue(path.exists())

    def test_all_delete_combinations(self):
        for flags in product((False, True), repeat=3):
            if not any(flags):
                continue
            with self.subTest(flags=flags):
                path = self.fetch()
                models.remove(path, *flags)
                data = models.info(path)
                self.assertEqual(path.exists(), not flags[0])
                self.assertEqual(models.owned(path), not flags[0])
                self.assertEqual("config" in data, not flags[1])
                self.assertEqual("record" in data, not flags[2])
                if data:
                    models.remove(path)

    def test_busy(self):
        path = self.fetch()
        with path.open("rb"):
            for flags in [(True, True, True), (False, False, True)]:
                with self.assertRaises(OSError):
                    models.remove(path, *flags)
        self.assertTrue(models.owned(path))
        self.assertIn("record", models.info(path))

    def test_missing_and_redownload(self):
        path = self.fetch()
        path.unlink()
        self.assertIn(path, models.entries())
        self.assertTrue(models.owned(self.fetch()))
        models.remove(path, True, False, False)
        self.assertIn(path, models.entries())
        self.assertTrue(models.owned(self.fetch()))

    def test_legacy_and_directory(self):
        with patch.object(models, "DEFAULT", self.store), patch.object(
                models, "SETTING", self.store / "storage.json"):
            path = self.store / "old.gguf"
            path.write_bytes(self.data)
            path.with_suffix(".json").write_text(json.dumps(models.identity(path)))
            self.assertTrue(models.owned(path))
            folder = self.store / "new"
            folder.mkdir()
            models.select(folder)
            self.assertFalse(models.owned(path))
            models.STORE = self.store
            models.restore()
            self.assertEqual(models.STORE, folder)
            models.select(self.store)
            models.remove(path, False, False, True)
            self.assertTrue(models.owned(path))
            self.assertNotIn("record", models.info(path))
