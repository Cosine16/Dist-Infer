import json
import socket
import subprocess
from ipaddress import IPv4Address
import nodes
from nodes import ROOT, read
from diagnostics import log, monitor

def prepare(selected=None, alias=None):
    path = ROOT / "config.json"
    cfg = read(nodes.BUNDLE / "config.example.json")
    if path.exists():
        cfg.update(read(path))
    generated = nodes.SETTINGS.exists() or nodes.PORTABLE
    if generated:
        cfg.update(nodes.settings(cfg))
    engine = nodes.BUNDLE / "engine"
    llama = engine / "llama-server.exe" if nodes.PORTABLE else ROOT / cfg["llama"]
    scheduler_exe = engine / "scheduler.exe" if nodes.PORTABLE else ROOT / cfg["scheduler"]
    role = cfg["role"]
    ip = IPv4Address(cfg["bind"])
    if role not in ("host", "worker") or ip.is_unspecified or ip.is_multicast:
        raise ValueError
    if role == "host" and not ip.is_loopback:
        raise ValueError
    model = (selected or ROOT / cfg["model"]).resolve(strict=True)
    port = int(cfg["port"])
    commands = [(str(ip), port, [
        llama, "-m", model, "--alias", alias or cfg["alias"],
        "--host", str(ip), "--port", str(port), "--ctx-size", "2048",
        "--parallel", "1", "--n-gpu-layers", "0", "--reasoning", "off"
    ])]
    if role == "worker":
        return commands, None
    if generated:
        scheduler = nodes.static_config(cfg, alias or cfg["alias"])
        path = ROOT / "scheduler.generated.json"
        tmp = path.with_suffix(".tmp")
        with tmp.open("x", encoding="utf-8") as out:
            json.dump(scheduler, out, indent=2)
        tmp.replace(path)
    else:
        path = ROOT / cfg["scheduler_config"]
        scheduler = read(path)
    host, port = scheduler["listen_address"].split(":")
    if not IPv4Address(host).is_loopback:
        raise ValueError
    commands.append((host, int(port), [scheduler_exe, "-config", path]))
    return commands, ("http://" + scheduler["listen_address"], scheduler["models"][0]["id"])


class Services:
    def __init__(self):
        self.children = []

    def start(self, commands):
        if self.children:
            raise RuntimeError
        try:
            for host, port, args in commands:
                name = "推理服务" if not self.children else "调度器"
                log(f"正在启动{name}")
                with socket.socket() as probe:
                    probe.bind((host, port))
                self.children.append(subprocess.Popen(
                    args, cwd=args[0].parent, creationflags=subprocess.CREATE_NO_WINDOW,
                    stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT
                ))
                monitor(self.children[-1], name)
        except Exception:
            self.stop()
            raise

    def stop(self):
        for child in reversed(self.children):
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=5)
        self.children.clear()
