"""Local node settings and the static scheduler mapping."""
import json
import sys
from ipaddress import IPv4Address, IPv4Network
from pathlib import Path

BUNDLE = Path(__file__).resolve().parent
PORTABLE = getattr(sys, "frozen", False)
ROOT = Path(sys.executable).parent if PORTABLE else BUNDLE
TEMPLATE = (BUNDLE / "scheduler.example.json" if PORTABLE else
            BUNDLE.parent.parent / "cluster-ctl/scheduler/config.example.json")
SETTINGS = ROOT / "node.json"
NETWORKS = tuple(map(IPv4Network, ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")))


def read(path):
    return json.loads(path.read_text(encoding="utf-8-sig"))


def address(value):
    ip = IPv4Address(value.strip())
    if not ip.is_loopback and not any(ip in network for network in NETWORKS):
        raise ValueError
    return str(ip)


def check_port(value):
    number = int(value)
    if not 1 <= number <= 65535:
        raise ValueError
    return number


def validate(role, bind, port, api_port, peers):
    if role not in ("host", "worker"):
        raise ValueError
    bind = address(bind)
    local_port, api_port = check_port(port), check_port(api_port)
    endpoints = []
    if role == "host":
        if bind != "127.0.0.1" or local_port == api_port:
            raise ValueError
        for item in peers.split(","):
            if not item.strip():
                continue
            host, remote_port = item.strip().split(":")
            endpoint = f"{address(host)}:{check_port(remote_port)}"
            if endpoint in endpoints or endpoint in (f"{bind}:{local_port}", f"{bind}:{api_port}"):
                raise ValueError
            endpoints.append(endpoint)
    return dict(role=role, bind=bind, port=local_port, api_port=api_port, peers=",".join(endpoints))


def settings(cfg):
    if SETTINGS.exists():
        return validate(**read(SETTINGS))
    return validate(cfg["role"], cfg["bind"], cfg["port"], 8080 if cfg["port"] != 8080 else 18080, "")


def save(node):
    tmp = SETTINGS.with_suffix(".tmp")
    with tmp.open("x", encoding="utf-8") as out:
        json.dump(node, out, indent=2)
    tmp.replace(SETTINGS)


def static_config(node, alias):
    cfg = read(TEMPLATE)
    cfg["listen_address"] = f"127.0.0.1:{node['api_port']}"
    model = cfg["models"][0]
    model.update(id=alias, backends=[])
    cfg["backends"] = []
    endpoints = [f"127.0.0.1:{node['port']}"] + list(filter(None, node["peers"].split(",")))
    for i, endpoint in enumerate(endpoints):
        name = f"worker-{i}" if i else "local-llm"
        cfg["backends"].append(dict(id=name, url=f"http://{endpoint}/v1/chat/completions",
                                    health_path="/health", max_concurrency=1))
        model["backends"].append(dict(instance_id=name, backend_model=alias))
    return cfg
