import logging
import json
from datetime import datetime
from logging.handlers import RotatingFileHandler
from nodes import ROOT
from queue import Queue, Full
from threading import Thread

LOGS = ROOT / "logs"
lines = Queue(maxsize=300)
logger = logging.getLogger("launcher")
logger.setLevel(logging.INFO)
logger.propagate = False


def setup():
    LOGS.mkdir(exist_ok=True)
    handler = RotatingFileHandler(LOGS / "launcher.log", maxBytes=512 * 1024,
                                  backupCount=3, encoding="utf-8")
    handler.setFormatter(logging.Formatter("%(asctime)s %(message)s", "%Y-%m-%d %H:%M:%S"))
    logger.addHandler(handler)


def log(message, source="启动器", level="信息"):
    message = f"[{source}] [{level}] {message}"
    logger.info(message)
    try:
        lines.put_nowait((source, datetime.now().strftime("%H:%M:%S ") + message))
    except Full:
        pass


def error(action, exc):
    code = getattr(exc, "winerror", None) or getattr(exc, "errno", None) or getattr(exc, "code", None)
    log(f"{action} · {type(exc).__name__}" + (f" ({code})" if isinstance(code, int) else ""), level="错误")


SIGNALS = {
    b"out of memory": ("错误", "内存不足"),
    b"failed to allocate": ("错误", "内存分配失败"),
    b"failed to load": ("错误", "加载失败"),
    b"address already in use": ("错误", "端口被占用"),
    b"panic:": ("错误", "发生崩溃"),
    b"error": ("错误", "报告错误"),
    b"warning": ("警告", "报告警告"),
    b"loading model": ("信息", "正在加载模型"),
    b"load_tensors:": ("信息", "正在加载张量"),
    b"model loaded": ("信息", "模型已加载"),
    b"listening": ("信息", "开始监听"),
}
EVENTS = {
    "scheduler starting": "正在启动",
    "configuration loading failed": "配置加载失败",
    "scheduler stopped": "调度器已停止",
    "shutdown signal received": "收到停止信号",
    "scheduler shutdown exceeded its bound; in-flight requests were canceled": "关闭超时，已取消请求",
}


def scheduler_event(line, instances):
    try:
        event = json.loads(line)
    except (ValueError, UnicodeError):
        return
    if not isinstance(event, dict):
        return
    msg = event.get("msg")
    if msg == "request completed":
        status = event.get("status")
        if type(status) is not int or (not event.get("model") and not event.get("dispatched") and status < 400):
            return
        detail = "未分配"
        backend = event.get("backend_instance")
        if event.get("dispatched") and isinstance(backend, str):
            index = instances.setdefault(backend, len(instances) + 1)
            detail = f"分配至实例 {index}"
        parts = [f"HTTP {status}", detail]
        for key, label in (("queue_ms", "排队"), ("execution_ms", "执行"), ("duration_ms", "总计")):
            if type(event.get(key)) is int:
                parts.append(f"{label} {event[key]} ms")
        log(" · ".join(parts), "调度器", "错误" if status >= 400 else "信息")
    elif isinstance(msg, str) and msg in EVENTS:
        log(EVENTS[msg], "调度器", "错误" if event.get("level") == "ERROR" else "信息")


def monitor(child, name):
    def drain():
        seen = set()
        instances = {}
        with child.stdout as stream:
            for line in iter(lambda: stream.readline(8192), b""):
                if name == "调度器":
                    scheduler_event(line, instances)
                    continue
                lower = line.lower()
                for token, (level, description) in SIGNALS.items():
                    if token in lower:
                        if description not in seen or level != "信息":
                            log(description, name, level)
                            seen.add(description)
                        break
        code = child.wait()
        log(f"退出码 {code}", name, "警告" if code else "信息")

    thread = Thread(target=drain, daemon=True)
    thread.start()
    return thread
