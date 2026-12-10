import base64
import importlib.util
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("card", Path(__file__).with_name("read-card.py"))
card = importlib.util.module_from_spec(spec)
spec.loader.exec_module(card)


class CardTests(unittest.TestCase):
    def test_identity_and_rotation(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            key = root / "key.pub"
            key.write_text("ssh-ed25519 " + base64.b64encode(b"test fixture").decode())
            (root / "config.json").write_text(json.dumps(dict(hotspotSsid="lab<&>",
                fallbackCidr="192.168.137.203/24", revision=7)))
            secret = root / "hotspot.psk"
            secret.write_text("sample-only")
            secret.chmod(0o600)
            first = card.read_card(root, key)
            secret.write_text("new-sample-only")
            second = card.read_card(root, key)
            self.assertEqual(first["device"], second["device"])
            self.assertNotEqual(first["credentialVersion"], second["credentialVersion"])
            self.assertEqual(first["ssid"], "lab<&>")
            secret.write_text("x")
            with self.assertRaises(ValueError):
                card.read_card(root, key)
            if os.name == "posix":
                secret.write_text("sample-only")
                secret.chmod(0o660)
                with self.assertRaises(ValueError):
                    card.read_card(root, key)

            secret.chmod(0o600)
            secret.write_bytes(b"x" * 4096)
            with self.assertRaises(ValueError):
                card.read_card(root, key)
            secret.unlink()
            secret.symlink_to(key)
            with self.assertRaises(OSError):
                card.read_card(root, key)

    @patch.object(card.subprocess, "run")
    def test_tail_requires_online_assigned_address(self, run):
        status = dict(BackendState="Running", Self=dict(Online=True,
            TailscaleIPs=["fd7a::1", "100.64.0.9"], DNSName="board.example."))
        run.return_value.stdout = json.dumps(status)
        self.assertEqual(card.tail_identity(), {"ip": "100.64.0.9", "name": "board.example"})
        status["Self"]["Online"] = False
        run.return_value.stdout = json.dumps(status)
        self.assertIsNone(card.tail_identity())


if __name__ == "__main__":
    unittest.main()
