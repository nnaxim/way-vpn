#!/usr/bin/env bash
set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

APP_NAME="NOX"
ARCH="amd64"
OUT_DIR="$ROOT/dist/NOX-Windows-x64"
RUNTIME_DIR="$OUT_DIR/runtime"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"; rm -f "$ROOT/desktop/rsrc_windows_amd64.syso"' EXIT

fail() { echo "ERROR: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "Не найдена команда '$1'. Установи зависимости из README-WINDOWS-LINUX.md"; }

need go
need curl
need unzip
need sha256sum
need x86_64-w64-mingw32-gcc

GO_VERSION="$(go env GOVERSION | sed 's/^go//')"
if [[ "$(printf '%s\n' 1.26.0 "$GO_VERSION" | sort -V | head -n1)" != "1.26.0" ]]; then
  fail "Нужен Go 1.26+, установлен $GO_VERSION"
fi

export GOOS=windows GOARCH="$ARCH" CGO_ENABLED=1
export CC=x86_64-w64-mingw32-gcc

mkdir -p "$ROOT/bin" "$OUT_DIR" "$RUNTIME_DIR"
rm -rf "$OUT_DIR"
mkdir -p "$RUNTIME_DIR"

echo '[1/4] Устанавливаю генератор Windows manifest/icon resource...'
env GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" CGO_ENABLED=0 CC="" GOBIN="$WORK_DIR/bin" go install github.com/akavel/rsrc@v0.10.2
"$WORK_DIR/bin/rsrc" \
  -manifest desktop/windows/manifest.xml \
  -ico desktop/assets/nox-icon.ico \
  -o desktop/rsrc_windows_amd64.syso

echo '[2/4] Собираю NOX.exe для Windows x64...'
go build -trimpath -ldflags='-H windowsgui' -o "$OUT_DIR/NOX.exe" ./desktop

# Runtime dependencies are pinned and verified before extraction.
TUN_URL='https://github.com/xjasonlyu/tun2socks/releases/download/v2.6.0/tun2socks-windows-amd64.zip'
TUN_SHA='1429e2e3b1ea09052da2c65e5005538b5730d63da37e304f4ad6fd2698a66695'
WINTUN_URL='https://www.wintun.net/builds/wintun-0.14.1.zip'
WINTUN_SHA='07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51'

echo '[3/4] Загружаю и проверяю Windows TUN runtime...'
curl -fL --retry 3 "$TUN_URL" -o "$WORK_DIR/tun2socks.zip"
curl -fL --retry 3 "$WINTUN_URL" -o "$WORK_DIR/wintun.zip"
echo "$TUN_SHA  $WORK_DIR/tun2socks.zip" | sha256sum -c -
echo "$WINTUN_SHA  $WORK_DIR/wintun.zip" | sha256sum -c -
mkdir -p "$WORK_DIR/tun" "$WORK_DIR/wintun"
unzip -q "$WORK_DIR/tun2socks.zip" -d "$WORK_DIR/tun"
unzip -q "$WORK_DIR/wintun.zip" -d "$WORK_DIR/wintun"
TUN_EXE="$(find "$WORK_DIR/tun" -type f -name 'tun2socks-windows-amd64.exe' -print -quit)"
WINTUN_DLL="$(find "$WORK_DIR/wintun" -type f -path '*/amd64/wintun.dll' -print -quit)"
LICENSE="$(find "$WORK_DIR/wintun" -type f \( -iname 'license' -o -iname 'license.txt' \) -print -quit)"
[[ -n "$TUN_EXE" ]] || fail 'В проверенном архиве не найден tun2socks-windows-amd64.exe'
[[ -n "$WINTUN_DLL" ]] || fail 'В проверенном архиве не найден amd64/wintun.dll'
install -m 0644 "$TUN_EXE" "$RUNTIME_DIR/tun2socks.exe"
install -m 0644 "$WINTUN_DLL" "$RUNTIME_DIR/wintun.dll"
[[ -z "$LICENSE" ]] || install -m 0644 "$LICENSE" "$RUNTIME_DIR/WINTUN-LICENSE.txt"

cp README-WINDOWS.txt "$OUT_DIR/README.txt"
cat > "$OUT_DIR/BUILD-INFO.txt" <<INFO
NOX Windows x64 build
Built on: $(date -u '+%Y-%m-%d %H:%M:%S UTC')
Go: $(go version)
Target: windows/amd64

This is an experimental development build. Test on a disposable Windows machine first.
Run NOX.exe as Administrator for system TUN mode. Keep runtime/ next to NOX.exe.
INFO

echo '[4/4] Создаю ZIP для передачи...'
mkdir -p "$ROOT/dist"
rm -f "$ROOT/dist/NOX-Windows-x64.zip"
(cd "$ROOT/dist" && zip -qr NOX-Windows-x64.zip NOX-Windows-x64)
echo
echo "ГОТОВО: $ROOT/dist/NOX-Windows-x64.zip"
echo "EXE:    $OUT_DIR/NOX.exe"
