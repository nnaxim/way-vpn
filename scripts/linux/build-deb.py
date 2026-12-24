"""Build the same amd64 Ubuntu package from Linux or Windows using Python 3."""
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[2]
BIN = ROOT / "bin"
APP = ROOT / "electron"
PACKAGE = json.loads((APP / "package.json").read_text(encoding="utf-8"))
VERSION = PACKAGE["devDependencies"]["electron"]
OUT = ROOT / "dist" / "Way-Ubuntu-amd64.deb"
PREFIX = "opt/Way"
RES = PREFIX + "/resources"


def download(url, sha, cached):
    if not cached.exists():
        with urllib.request.urlopen(url, timeout=120) as response:
            data = response.read()
        if hashlib.sha256(data).hexdigest() != sha:
            raise ValueError(f"SHA256 mismatch for {url}")
        cached.write_bytes(data)
    if hashlib.sha256(cached.read_bytes()).hexdigest() != sha:
        raise ValueError(f"SHA256 mismatch for {cached}")
    return zipfile.ZipFile(cached)


def add(archive, path, data, mode=0o644):
    if isinstance(data, str):
        data = data.encode("utf-8")
    for folder in reversed(Path(path).parents):
        if folder == Path("."):
            continue
        name = "./" + folder.as_posix()
        if name not in archive.getnames():
            directory = tarfile.TarInfo(name)
            directory.type = tarfile.DIRTYPE
            directory.mode = 0o755
            directory.uname = directory.gname = "root"
            archive.addfile(directory)
    info = tarfile.TarInfo("./" + path)
    info.mode, info.size = mode, len(data)
    info.uname = info.gname = "root"
    archive.addfile(info, io.BytesIO(data))


def write_data(archive):
    filename = f"electron-v{VERSION}-linux-x64.zip"
    url = f"https://github.com/electron/electron/releases/download/v{VERSION}/{filename}"
    cached = Path(os.environ.get("WAY_ELECTRON_ZIP", BIN / filename))
    with download(url, "9f1f347dc81e94b1207fc6ae4c1f1d189d26d3356da6f99e7e46087c84d28f10", cached) as electron:
        for name in electron.namelist():
            if name.endswith("/") or name == "resources/default_app.asar":
                continue
            mode = 0o755 if name in ("electron", "chrome_crashpad_handler", "chrome-sandbox") else 0o644
            dest = "way-vpn" if name == "electron" else name
            add(archive, PREFIX + "/" + dest, electron.read(name), mode)

    url = "https://github.com/xjasonlyu/tun2socks/releases/download/v2.7.0/tun2socks-linux-amd64.zip"
    with download(url, "a612baa287a3b6de6221f74fd02b442a50888508227ecf51e1288a5ccbb77381", BIN / "tun-linux.zip") as tun:
        add(archive, RES + "/bin/runtime/tun2socks", tun.read("tun2socks-linux-amd64"), 0o755)
    add(archive, RES + "/bin/nox-linux", (BIN / "nox-linux").read_bytes(), 0o755)
    add(archive, RES + "/licenses/tun2socks.txt", (ROOT / "licenses/tun2socks.txt").read_bytes())
    for name in PACKAGE["build"]["files"] + ["package.json"]:
        add(archive, RES + "/app/" + name, (APP / name).read_bytes())
    add(archive, "usr/share/icons/hicolor/128x128/apps/way-vpn.png", (APP / "way.png").read_bytes())
    add(archive, "usr/share/applications/way-vpn.desktop", """[Desktop Entry]
Type=Application
Name=Way VPN
Exec=/opt/Way/way-vpn
Icon=way-vpn
Categories=Network;
Terminal=false
StartupWMClass=Way
""")
    # Ubuntu 24.04 restricts unprivileged user namespaces. Allow just this
    # root-owned Electron executable to start its renderer sandbox.
    add(archive, RES + "/apparmor-profile", """abi <abi/4.0>,
include <tunables/global>
profile way-vpn /opt/Way/way-vpn flags=(unconfined) {
  userns,
}
""")


def write_control(archive):
    add(archive, "control", f"""Package: way-vpn
Version: {PACKAGE['version']}
Section: net
Priority: optional
Architecture: amd64
Maintainer: Way <nnaxim@users.noreply.github.com>
Depends: iproute2, pkexec | policykit-1, libgtk-3-0, libnss3, libxss1, libxtst6, libatspi2.0-0, libgbm1, libasound2t64 | libasound2, libxkbcommon0, libxdamage1, libxfixes3, libxrandr2, libxcomposite1, libdrm2, libcups2, xdg-utils
Description: Way VPN desktop client with system TUN and VPS setup
""")
    add(archive, "postinst", """#!/bin/sh
set -e
profile=/opt/Way/resources/apparmor-profile
if command -v apparmor_parser >/dev/null && apparmor_parser -Q "$profile" >/dev/null 2>&1; then
    install -m 0644 "$profile" /etc/apparmor.d/way-vpn
    if [ -d /sys/kernel/security/apparmor ]; then
        apparmor_parser -r /etc/apparmor.d/way-vpn
    fi
fi
""", 0o755)
    add(archive, "postrm", """#!/bin/sh
set -e
if [ "$1" = remove ] || [ "$1" = purge ]; then
    if [ -f /etc/apparmor.d/way-vpn ]; then
        apparmor_parser -R /etc/apparmor.d/way-vpn 2>/dev/null || true
        rm -f /etc/apparmor.d/way-vpn
    fi
fi
""", 0o755)


def member(out, name, data):
    # Debian binary packages are ar archives with three ordered members.
    header = f"{name + '/':<16}{0:<12}{0:<6}{0:<6}{'100644':<8}{len(data):<10}" + chr(96) + "\n"
    out.write(header.encode("ascii"))
    out.write(data)
    if len(data) % 2:
        out.write(b"\n")


if __name__ == "__main__":
    BIN.mkdir(exist_ok=True)
    OUT.parent.mkdir(exist_ok=True)
    subprocess.run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", "bin/nox-linux", "./cmd/nox"],
                   cwd=ROOT, check=True, env=dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0"))
    with tempfile.TemporaryDirectory(dir=OUT.parent) as tmp:
        target = Path(tmp) / OUT.name
        with target.open("wb") as out:
            out.write(b"!<arch>\n")
            member(out, "debian-binary", b"2.0\n")
            for name, write in [("control.tar.gz", write_control), ("data.tar.gz", write_data)]:
                with tarfile.open(Path(tmp) / name, "w:gz", format=tarfile.GNU_FORMAT, compresslevel=6) as archive:
                    write(archive)
                member(out, name, (Path(tmp) / name).read_bytes())
        target.replace(OUT)
    print(OUT)
