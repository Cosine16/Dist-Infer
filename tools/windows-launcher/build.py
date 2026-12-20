"""Build one Windows x64 executable. Only explicitly selected files are bundled."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from urllib.request import urlopen
import zipfile

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent
CACHE = REPO / ".cache"
NAME = "Dist-Infer-Windows-x64"
ZIP_HASH = "cc705feb715dd11e2710007710d878e19e16a5a6f6a8d003bf9dda6ded4fe6c8"
LICENSE_HASH = "94f29bbed6a22c35b992c5c6ebf0e7c92f13b836b90f36f461c9cf2f0f1d010d"


def verified(path, url, expected):
    if not path.exists():
        with urlopen(url, timeout=90) as source, path.open("xb") as dest:
            shutil.copyfileobj(source, dest)
    if hashlib.sha256(path.read_bytes()).hexdigest() != expected:
        raise ValueError(f"SHA-256 mismatch: {path.name}")
    return path


def build(args, stage):
    engine = stage / "engine"
    engine.mkdir()
    archive = verified(args.llama, "https://github.com/ggml-org/llama.cpp/releases/download/"
                       "b12758/llama-b12758-bin-win-cpu-x64.zip", ZIP_HASH)
    with zipfile.ZipFile(archive) as package:
        for name in package.namelist():
            if name.startswith("ggml") and name.endswith(".dll") or name in (
                "llama-server.exe", "llama-server-impl.dll", "llama-common.dll",
                "llama.dll", "mtmd.dll", "libomp.dll", "LICENSE-LLVM-OpenMP"
            ):
                package.extract(name, engine)
    shutil.copy(verified(CACHE / "llama-LICENSE",
                         "https://raw.githubusercontent.com/ggml-org/llama.cpp/b12758/LICENSE",
                         LICENSE_HASH), engine)
    for dll in ("msvcp140.dll", "vcruntime140.dll", "vcruntime140_1.dll"):
        shutil.copy(args.crt / dll, engine)
    shutil.copy(Path(sys.base_prefix) / "LICENSE.txt", engine / "Python-LICENSE.txt")
    shutil.copy(Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()) /
                "LICENSE", engine / "Go-LICENSE.txt")
    subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w",
                    "-o", engine / "scheduler.exe", "./cluster-ctl/scheduler/cmd/scheduler"],
                   check=True, cwd=REPO, env=dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0"))
    shutil.copy(REPO / "cluster-ctl/scheduler/config.example.json", stage / "scheduler.example.json")
    cfg = json.loads((HERE / "config.example.json").read_text(encoding="utf-8"))
    cfg.update(model="model.gguf", scheduler_config="scheduler.generated.json",
               llama="engine/llama-server.exe", scheduler="engine/scheduler.exe")
    (stage / "config.example.json").write_text(json.dumps(cfg, indent=2), encoding="utf-8")
    dist = CACHE / "portable"
    subprocess.run([sys.executable, "-m", "PyInstaller", "--noconfirm", "--onefile",
                    "--windowed", "--noupx", "--name", NAME, "--distpath", dist,
                    "--workpath", stage / "build", "--specpath", stage,
                    "--add-data", "engine:engine", "--add-data", "config.example.json:.",
                    "--add-data", "scheduler.example.json:.", HERE / "app.pyw"],
                   cwd=stage, check=True)
    exe = dist / (NAME + ".exe")
    digest = hashlib.sha256(exe.read_bytes()).hexdigest()
    exe.with_suffix(".exe.sha256").write_text(f"{digest}  {exe.name}\n", encoding="ascii")
    print(digest, exe)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--llama", type=Path, default=CACHE / "llama-b12758-win-cpu-x64.zip")
    parser.add_argument("--crt", type=Path, required=True)
    CACHE.mkdir(exist_ok=True)
    if sys.platform != "win32" or sys.maxsize <= 2**32:
        raise SystemExit("Use Windows x64 Python")
    with tempfile.TemporaryDirectory(dir=CACHE) as temp:
        build(parser.parse_args(), Path(temp))
