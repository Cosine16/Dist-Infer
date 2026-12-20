import unittest
from unittest.mock import patch
from pathlib import Path
import tempfile

import nodes


class NodeTests(unittest.TestCase):
    def test_static_mapping(self):
        settings = nodes.validate("host", "127.0.0.1", "8081", "8080", "192.168.1.2:8081,10.0.0.2:9876")
        with tempfile.TemporaryDirectory(dir=nodes.ROOT) as folder, patch.object(
                nodes, "SETTINGS", Path(folder) / "node.json"):
            nodes.save(settings)
            cfg = nodes.static_config(nodes.settings({}), "demo")
        self.assertEqual(cfg["listen_address"], "127.0.0.1:8080")
        self.assertEqual(cfg["backends"][1]["url"], "http://192.168.1.2:8081/v1/chat/completions")
        self.assertEqual(len(cfg["models"][0]["backends"]), 3)

    def test_invalid_endpoints(self):
        for ip in ["0.0.0.0", "255.255.255.255", "8.8.8.8", "bad"]:
            with self.assertRaises(ValueError):
                nodes.validate("worker", ip, 8081, 8080, "")
        for peers in ["127.0.0.1:8081", "192.168.0.1:0", "10.0.0.2:3,10.0.0.2:3", "10.0.0.1:65536"]:
            with self.assertRaises(ValueError):
                nodes.validate("host", "127.0.0.1", 8081, 8080, peers)
