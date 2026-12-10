"""Read the deployed field settings over an already authenticated SSH channel."""
import base64
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import stat
import subprocess
import sys


def read_card(directory, public_key):
    config = json.loads((directory / "config.json").read_bytes())
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    with os.fdopen(os.open(directory / "hotspot.psk", flags), "rb") as stream:
        attrs = os.fstat(stream.fileno())
        if not stat.S_ISREG(attrs.st_mode) or attrs.st_uid != 0 or attrs.st_mode & 0o077 or attrs.st_size > 65:
            raise ValueError("secret permissions")
        password = stream.read(66).rstrip(b"\r\n")
    if not 8 <= len(password) <= 63 or not all(32 <= c <= 126 for c in password):
        raise ValueError("secret format")
    ssid = config["hotspotSsid"]
    if not isinstance(ssid, str) or not 1 <= len(ssid.encode()) <= 32:
        raise ValueError("SSID")
    algorithm, blob, *_ = public_key.read_text().split()
    if algorithm != "ssh-ed25519":
        raise ValueError("host key")
    digest = hashlib.sha256(base64.b64decode(blob, validate=True)).digest()
    fingerprint = "SHA256:" + base64.b64encode(digest).decode().rstrip("=")
    return dict(device="RK-" + digest.hex()[:12].upper(),
                credentialVersion=hashlib.sha256(password).hexdigest()[:12].upper(),
                revision=config["revision"], ssid=ssid, password=password.decode(),
                fallback=str(ipaddress.IPv4Interface(config["fallbackCidr"])),
                fingerprint=fingerprint)


def tail_identity():
    command = ["/opt/field-tailscale/current/tailscale",
               "--socket=/run/field-tailscale/tailscaled.sock", "status", "--json"]
    try:
        result = subprocess.run(command, capture_output=True, timeout=5, check=True)
        status = json.loads(result.stdout)
        if status["BackendState"] == "Running" and status["Self"]["Online"]:
            node = status["Self"]
            ip = next(ipaddress.IPv4Address(x) for x in node["TailscaleIPs"] if ":" not in x)
            if ip in ipaddress.ip_network("100.64.0.0/10"):
                return {"ip": str(ip), "name": node["DNSName"].rstrip(".")}
    except (OSError, ValueError, KeyError, StopIteration, subprocess.SubprocessError):
        pass
    return None


if __name__ == "__main__":
    try:
        card = read_card(Path("/proc/1/root/data/vendor/field-network"),
                         Path("/etc/ssh/ssh_host_ed25519_key.pub"))
        card["tail"] = tail_identity()
        print(json.dumps(card, ensure_ascii=True))
    except Exception:
        sys.exit("Unable to read valid deployed settings and SSH identity.")
