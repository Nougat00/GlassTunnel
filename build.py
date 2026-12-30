#!/usr/bin/env python3
"""Build the webOS IPK on macOS or Linux.

    python3 build.py                              dist/*.ipk, and its manifest
    python3 build.py --test                       the Go tests that need no Linux
    python3 build.py --for-linux-test DIR ARCH    for tests/linux.sh

Compiles the controller with Go, which fetches the version named below by
itself, puts the translations where the app reads them, and packs both. The
manifest is what Homebrew Channel and Glasshouse install a release by. The same
source gives the same files in the package.
"""
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent
GO = "go1.26.12"
SOURCE = "https://github.com/Nougat00/GlassTunnel-VPN"
ENGINE = "github.com/amnezia-vpn/amneziawg-go/v3"
# The engine's one change: it keeps packets without a limit, for which a TV has
# too little memory. Each version of it has to have the line as it is here.
LIMIT = ("device/queueconstants_default.go",
         "PreallocatedBuffersPerPool = 0 ", "PreallocatedBuffersPerPool = 1024 ")


def run(args, cwd, **env):
    env = {**os.environ, "GOTOOLCHAIN": GO, "CGO_ENABLED": "0", "GOFLAGS": "-modcacherw", "GOWORK": "off", **env}
    return subprocess.run(["go"] + args, cwd=cwd, env=env, check=True, stdout=subprocess.PIPE, text=True).stdout


def changed_engine(work):
    run(["mod", "download"], work)
    engine = work / "engine"
    shutil.copytree(run(["list", "-m", "-f", "{{.Dir}}", ENGINE], work).strip(), engine)
    name, before, after = LIMIT
    path = engine / name
    text = path.read_text()
    if text.count(before) != 1:
        sys.exit(f"{name} has changed: look at LIMIT in build.py")
    path.chmod(0o644)
    path.write_text(text.replace(before, after))
    run(["mod", "edit", "-replace", ENGINE + "=./engine"], work)


def go(*commands):
    """Runs each (arguments, environment) in a copy of backend/ with the changed engine."""
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp) / "backend"
        shutil.copytree(ROOT / "backend", work)
        changed_engine(work)
        for args, env in commands:
            sys.stdout.write(run(args, work, **env))


def archive(entries):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w", format=tarfile.USTAR_FORMAT) as tar:
        directories = {d for name in entries for d in Path(name).parents if str(d) != "."}
        for directory in sorted(directories):
            info = tarfile.TarInfo(str(directory))
            info.type = tarfile.DIRTYPE
            info.mode = 0o755
            tar.addfile(info)
        for name, (data, mode) in entries.items():
            info = tarfile.TarInfo(name)
            info.mode, info.size = mode, len(data)
            tar.addfile(info, io.BytesIO(data))
    return gzip.compress(buf.getvalue(), mtime=0)


def payload(app_id, version):
    files = {}
    for item in ("app", "LICENSE", "licenses", "runtime", "service"):
        src = ROOT / item
        for file in sorted(src.rglob("*")) if src.is_dir() else [src]:
            if not file.is_file() or file.name.startswith("."):
                continue
            rel = file.relative_to(ROOT)
            dest = f"usr/palm/applications/{app_id}/{rel}"
            if item == "app": dest = f"usr/palm/applications/{app_id}/{rel.relative_to('app')}"
            if item == "runtime": dest = f"usr/palm/services/{app_id}.service/{rel}"
            if item == "service": dest = f"usr/palm/services/{app_id}.service/{rel.name}"
            files[dest] = (file.read_bytes(), 0o755 if item == "runtime" else 0o644)
    pkg = {"id": app_id, "app": app_id, "services": [app_id + ".service"], "version": version}
    files[f"usr/palm/packages/{app_id}/packageinfo.json"] = (json.dumps(pkg).encode(), 0o644)
    return files


def build():
    app = json.loads((ROOT / "app/appinfo.json").read_text())
    app_id, version = app["id"], app["version"]
    flags = ["build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o"]
    (ROOT / "runtime/arm64").mkdir(parents=True, exist_ok=True)
    go((flags + [str(ROOT / "runtime/glasstunnel"), "."], {"GOOS": "linux", "GOARCH": "arm", "GOARM": "7"}),
       (flags + [str(ROOT / "runtime/arm64/glasstunnel"), "."], {"GOOS": "linux", "GOARCH": "arm64"}))
    words = {f.stem: json.loads(f.read_text("utf-8")) for f in sorted((ROOT / "backend/i18n").glob("*.json"))}
    (ROOT / "app/i18n.js").write_text("window.GLASSTUNNEL_I18N = " + json.dumps(words, ensure_ascii=False) + ";\n", "utf-8")
    files = payload(app_id, version)
    control = f"""Package: {app_id}
Version: {version}
Section: misc
Priority: optional
Architecture: all
Installed-Size: {sum(len(data) for data, mode in files.values()) // 1024 + 1}
Maintainer: {app["vendor"]}
Description: {app["appDescription"]}
webOS-Package-Format-Version: 2
"""
    parts = {"debian-binary": b"2.0\n", "control.tar.gz": archive({"control": (control.encode(), 0o644)}), "data.tar.gz": archive(files)}
    (ROOT / "dist").mkdir(exist_ok=True)
    out = ROOT / "dist" / f"{app_id}_{version}_all.ipk"
    with out.open("wb") as package:
        package.write(b"!<arch>\n")
        for name, data in parts.items():
            package.write(f"{name:16}{0:<12}{0:<6}{0:<6}{'100644':8}{len(data):<10}".encode() + b"`\n")
            package.write(data)
            if len(data) % 2:
                package.write(b"\n")
    manifest = {
        "id": app_id, "version": version, "type": app["type"], "title": app["title"], "appDescription": app["appDescription"],
        "iconUri": SOURCE.replace("github.com", "raw.githubusercontent.com") + "/main/app/assets/largeIcon.png",
        "sourceUrl": SOURCE, "rootRequired": True,
        "ipkUrl": out.name, "ipkHash": {"sha256": hashlib.sha256(out.read_bytes()).hexdigest()},
    }
    (ROOT / "dist" / f"{app_id}.manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(out)


if __name__ == "__main__":
    if sys.argv[1:] == ["--test"]:
        go((["vet", ".", "./profile"], {"GOOS": "linux"}), (["test", "./profile"], {}))
    elif sys.argv[1:2] == ["--for-linux-test"]:
        out, arch = sys.argv[2:]
        env = {"GOOS": "linux", "GOARCH": arch}
        go((["build", "-o", out + "/glasstunnel", "."], env), (["test", "-tags", "integration", "-c", "-o", out + "/test", "."], env))
    else:
        build()
