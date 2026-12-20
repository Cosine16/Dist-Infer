import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import diagnostics as diag


class LogTests(unittest.TestCase):
    def test_rotate_and_filter(self):
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as folder, patch.object(
                diag, "LOGS", Path(folder)):
            diag.setup()
            handler = diag.logger.handlers[-1]
            try:
                handler.maxBytes = 200
                for _ in range(40):
                    diag.log("测试日志轮转")
                diag.error("下载失败", ValueError("SECRET"))
                child = subprocess.Popen(
                    [sys.executable, "-c", "print('out of memory SECRET')"],
                    stdout=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW)
                thread = diag.monitor(child, "推理服务")
                child.wait(timeout=5)
                thread.join(timeout=5)
                lines = "".join(p.read_text(encoding="utf-8") for p in Path(folder).glob("*.log*"))
                self.assertIn("退出码 0", lines)
                self.assertIn("内存不足", lines)
                self.assertIn("ValueError", lines)
                self.assertNotIn("SECRET", lines)
                self.assertEqual(len(list(Path(folder).iterdir())), 4)
            finally:
                diag.logger.removeHandler(handler)
                handler.close()

    def test_scheduler_summary(self):
        with patch.object(diag, "log") as log:
            ids = {}
            diag.scheduler_event(b'{"msg":"request completed","status":200}', ids)
            log.assert_not_called()
            diag.scheduler_event(
                b'{"msg":"request completed","status":503,"model":"SECRET","dispatched":true,'
                b'"backend_instance":"SECRET","queue_ms":31,"execution_ms":2}', ids)
            log.assert_called_once_with("HTTP 503 · 分配至实例 1 · 排队 31 ms · 执行 2 ms", "调度器", "错误")
