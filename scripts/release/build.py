"""Build the monitor, test both modules, and package Linux binaries. Run from any directory."""
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile

root = Path(__file__).resolve().parents[2]
web = root / "cluster-ctl/scheduler/internal/cluster/transport/web"
out = root / "dist"
here = Path(__file__).resolve().parent
version = sys.argv[1].removeprefix("v")
if not re.fullmatch(r"(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}", version):
    sys.exit("expected vMAJOR.MINOR.PATCH")
out.mkdir(exist_ok=True)
npm = "npm.cmd" if os.name == "nt" else "npm"
for args in [["ci", "--registry=https://registry.npmjs.org", "--replace-registry-host=always", "--ignore-scripts", "--no-audit", "--no-fund"], ["run", "typecheck"], ["test"], ["run", "build"]]:
    subprocess.run([npm, *args], cwd=web, check=True)
subprocess.run(["go", "test", "./cluster-ctl/scheduler/...", "./node-serv/manager/..."], cwd=root, check=True)

manifest = {
    "name": "@cosine16/dist-infer", "version": version,
    "publishConfig": {"registry": "https://npm.pkg.github.com", "access": "restricted"},
    "description": "Dist Infer scheduler, embedded monitor and node manager for Linux",
    "repository": {"type": "git", "url": "git+https://github.com/Cosine16/Dist-Infer.git"},
    "bin": {"dist-infer": "dist-infer"}, "os": ["linux"], "cpu": ["x64", "arm64"],
}
common = {
    "package.json": json.dumps(manifest, indent=2).encode(),
    "dist-infer": (here / "dist-infer").read_bytes().replace(b"\r\n", b"\n"),
    "scheduler.json": (root / "node-serv/manager/configs/scheduler.json").read_bytes(),
    "README.md": (here / "README.md").read_bytes().replace(b"/blob/main/", f"/blob/npm-v{version}/".encode()),
}
checks = []


def archive(filename, files):
    with tarfile.open(out / filename, "w:gz", compresslevel=6) as tar:
        for name, data in files.items():
            info = tarfile.TarInfo("package/" + name)
            info.size = len(data)
            info.mode = 0o755 if name == "dist-infer" or name.startswith("linux-") else 0o644
            tar.addfile(info, io.BytesIO(data))
    checks.append(hashlib.sha256((out / filename).read_bytes()).hexdigest() + "  " + filename)


all_files = common.copy()
for arch in ["amd64", "arm64"]:
    platform = "linux-" + arch
    files = common.copy()
    for name, module in [("scheduler", "cluster-ctl/scheduler"), ("manager", "node-serv/manager")]:
        dest = out / platform / name
        dest.parent.mkdir(exist_ok=True)
        subprocess.run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", dest,
                        f"./{module}/cmd/{name}"], cwd=root, check=True,
                       env=dict(os.environ, GOOS="linux", GOARCH=arch, CGO_ENABLED="0"))
        files[platform + "/" + name] = dest.read_bytes()
    archive(f"dist-infer-{platform}.tar.gz", files)
    all_files.update(files)
archive("dist-infer.tgz", all_files)
(out / "install.sh").write_bytes((here / "install.sh").read_bytes().replace(b"\r\n", b"\n"))
(out / "SHA256SUMS").write_bytes(("\n".join(checks) + "\n").encode())
print("\n".join(checks))
