import json
import runpy
import tempfile
import tkinter as tk
import unittest
from pathlib import Path
from unittest.mock import patch

import models
import nodes
import processes


class WindowTests(unittest.TestCase):
    def test_navigation_selection_and_worker(self):
        with tempfile.TemporaryDirectory(dir=processes.ROOT) as tmp:
            folder = Path(tmp)
            cfg = processes.read(processes.ROOT / "config.example.json")
            cfg["model"] = "missing.gguf"
            (folder / "config.example.json").write_text(json.dumps(cfg))
            sample = folder / "sample.gguf"
            sample.write_bytes(b"GGUFsample")
            script = processes.ROOT / "app.pyw"
            with patch.object(nodes, "SETTINGS", folder / "node.json"), patch.object(processes, "ROOT", folder), patch.object(
                    models, "STORE", folder / "downloads"), patch.object(
                    models, "SETTING", folder / "storage.json"):
                ui = runpy.run_path(str(script))
                for role in ("host", "worker"):
                    cfg["role"] = role
                    (folder / "config.json").write_text(json.dumps(cfg))
                    root = tk.Tk()
                    root.withdraw()
                    try:
                        app = ui["Launcher"](root)
                        self.assertEqual(len(app.body.winfo_children()), 5 if role == "host" else 2)
                        if role == "host":
                            with patch("tkinter.filedialog.askopenfilename", return_value=str(sample)):
                                app.pick()
                        self.assertEqual(app.selected, sample)
                        self.assertFalse(app.managed)
                        for page in ui["PAGES"]:
                            self.assertTrue(app.links[page][2].bind("<Button-1>"))
                            app.show(page)
                            root.update()
                            self.assertEqual(app.page, page)
                        if role == "worker":
                            app.show("节点设置")
                            app.node_role.set("主机")
                            app.peers.set("192.168.1.2:8081")
                            app.save_node()
                            self.assertTrue(app.host)
                            commands, api = processes.prepare(sample)
                            self.assertEqual(api[0], "http://127.0.0.1:8080")
                            self.assertEqual(len(commands), 2)
                            self.assertIn("--reasoning", commands[0][2])
                            self.assertEqual(len(nodes.read(commands[1][2][-1])["backends"]), 2)
                        self.assertTrue(sample.exists())
                    finally:
                        for timer in root.tk.call("after", "info"):
                            root.after_cancel(timer)
                        root.destroy()
