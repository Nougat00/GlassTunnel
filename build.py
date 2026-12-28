"""Build the webOS IPK on macOS or Linux.

Compiles the controller with Go, puts the translations where the app reads
them, and packs both.
"""
import gzip
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile

ROOT = Path(__file__).resolve().parent
app = json.loads((ROOT / "app/appinfo.json").read_text())
app_id, version = app["id"], app["version"]

for arch, out in (("arm", "runtime"), ("arm64", "runtime/arm64")):
    (ROOT / out).mkdir(exist_ok=True)
    subprocess.run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", str(ROOT / out / "glasstunnel"), "."],
                   cwd=ROOT / "backend", check=True,
                   env={**os.environ, "CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": arch, "GOARM": "7"})

words = {f.stem: json.loads(f.read_text("utf-8")) for f in sorted((ROOT / "backend/i18n").glob("*.json"))}
(ROOT / "app/i18n.js").write_text("window.GLASSTUNNEL_I18N = " + json.dumps(words, ensure_ascii=False) + ";\n", "utf-8")

files = {}
for item in ("app", "LICENSE", "licenses", "runtime", "service"):
    src = ROOT / item
    for file in sorted(src.rglob("*")) if src.is_dir() else [src]:
        if file.is_file() and not file.name.startswith("."):
            rel = file.relative_to(ROOT)
            dest = f"usr/palm/applications/{app_id}/{rel}"
            if rel.parts[0] == "app": dest = f"usr/palm/applications/{app_id}/{rel.relative_to('app')}"
            if rel.parts[0] == "runtime": dest = f"usr/palm/services/{app_id}.service/{rel}"
            if rel.parts[0] == "service": dest = f"usr/palm/services/{app_id}.service/{rel.name}"
            files[dest] = (file.read_bytes(), 0o755 if rel.parts[0] == "runtime" else 0o644)
pkg = {"id": app_id, "app": app_id, "services": [app_id+".service"], "version": version}
files[f"usr/palm/packages/{app_id}/packageinfo.json"] = (json.dumps(pkg).encode(), 0o644)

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
payloads = {"debian-binary": b"2.0\n", "control.tar.gz": archive({"control": (control.encode(), 0o644)}), "data.tar.gz": archive(files)}
(ROOT / "dist").mkdir(exist_ok=True)
out = ROOT / "dist" / f"{app_id}_{version}_all.ipk"
with out.open("wb") as package:
    package.write(b"!<arch>\n")
    for name, data in payloads.items():
        package.write(f"{name:16}{0:<12}{0:<6}{0:<6}{'100644':8}{len(data):<10}".encode() + b"`\n")
        package.write(data)
        if len(data) % 2:
            package.write(b"\n")
print(out)
