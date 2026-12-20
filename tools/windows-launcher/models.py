import hashlib
import json
import re
import tempfile
import _winapi
from pathlib import Path
from urllib.request import ProxyHandler, build_opener

from processes import ROOT, read

STORE = ROOT / "downloads"
OFFICIAL = "https://huggingface.co"


def identity(path):
    stat = path.stat()
    return [stat.st_dev, stat.st_ino, stat.st_size, stat.st_mtime_ns]


SUFFIX = ".launcher.json"
DEFAULT = STORE
SETTING = ROOT / "storage.json"


def select(folder):
    global STORE
    folder = folder.resolve(strict=True)
    if not folder.is_dir():
        raise NotADirectoryError
    tmp = SETTING.with_suffix(".tmp")
    with tmp.open("x", encoding="utf-8") as out:
        json.dump(str(folder), out)
    tmp.replace(SETTING)
    STORE = folder


def restore():
    global STORE
    if SETTING.exists():
        folder = Path(read(SETTING))
        if not folder.is_absolute():
            raise ValueError
        STORE = folder


def metadata(path):
    if path.parent != STORE or path.suffix.lower() != ".gguf":
        raise ValueError
    return path.with_name(path.name + SUFFIX)


def info(path):
    marker = metadata(path)
    if marker.is_symlink():
        raise ValueError
    if marker.exists():
        data = read(marker)
        if not isinstance(data, dict) or data.get("launcher") != 1 or data.get("name") != path.name:
            raise ValueError
        return data
    if STORE == DEFAULT and path.is_file() and not path.is_symlink():
        old = path.with_suffix(".json")
        if old.is_file() and not old.is_symlink() and read(old) == identity(path):
            return dict(launcher=1, name=path.name, file=identity(path), record="legacy")
    return {}


def save(path, data):
    marker = metadata(path)
    if marker.exists():
        info(path)
    if not any(data.get(k) for k in ("file", "config", "record")):
        marker.unlink(missing_ok=True)
        return
    with tempfile.NamedTemporaryFile("w", dir=STORE, delete=False, encoding="utf-8") as out:
        json.dump(data, out)
    Path(out.name).replace(marker)


def owned(path):
    try:
        return (not path.is_symlink() and path.is_file()
                and path.resolve().parent == STORE.resolve()
                and info(path).get("file") == identity(path))
    except (OSError, ValueError):
        return False


def entries():
    paths = set(STORE.glob("*.gguf"))
    paths.update(p.with_name(p.name[:-len(SUFFIX)]) for p in STORE.glob("*.gguf" + SUFFIX))
    for path in sorted(paths):
        try:
            if info(path):
                yield path
        except (OSError, ValueError):
            continue


def remove(path, file=True, config=True, record=True):
    data = info(path)
    if not data or not (file or config or record):
        raise ValueError
    if path.exists() or path.is_symlink():
        if not owned(path):
            raise ValueError
        # Exclusive open also protects metadata-only operations across windows.
        handle = _winapi.CreateFile(str(path), _winapi.GENERIC_READ, 0, 0,
                                    _winapi.OPEN_EXISTING, 0, 0)
        _winapi.CloseHandle(handle)
        if file:
            path.unlink()
    if data.get("record") == "legacy":
        old = path.with_suffix(".json")
        if (file or record) and not old.is_symlink() and read(old) == data["file"]:
            old.unlink()
            data["record"] = "legacy-imported"
    if not path.exists():
        data.pop("file", None)
    if config:
        data.pop("config", None)
    if record:
        data.pop("record", None)
    save(path, data)


def download(repo_path, digest, source, proxy, progress, cancel, alias=""):
    name = repo_path.split("/")[-1]
    if not re.fullmatch(r"[\w.-]+\.gguf", name) or not source.startswith("https://"):
        raise ValueError
    STORE.mkdir(exist_ok=True)
    target = STORE / name
    data = info(target)
    if target.exists() or target.is_symlink():
        raise FileExistsError
    opener = build_opener(ProxyHandler({"https": proxy} if proxy else None))
    checksum = hashlib.sha256()
    url = source.rstrip("/") + "/" + repo_path.lstrip("/")
    with tempfile.TemporaryDirectory(dir=STORE) as folder:
        temp = Path(folder) / name
        with opener.open(url, timeout=30) as response, temp.open("xb") as out:
            size = 0
            while chunk := response.read(1024 * 1024):
                if cancel.is_set():
                    return None
                if not size and not chunk.startswith(b"GGUF"):
                    raise ValueError
                checksum.update(chunk)
                out.write(chunk)
                size += len(chunk)
                progress(size)
        if checksum.hexdigest() != digest.lower() or cancel.is_set():
            raise ValueError
        # Windows rename fails if the destination already exists.
        temp.rename(target)
        data.update(launcher=1, name=name, file=identity(target),
                    record={"repo": repo_path, "sha256": digest})
        data.setdefault("config", {"alias": alias})
        save(target, data)
        return target
