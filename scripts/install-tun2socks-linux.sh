#!/usr/bin/env bash
set -euo pipefail

VERSION="v2.7.0"
ASSET="tun2socks-linux-amd64.zip"
SHA256="a612baa287a3b6de6221f74fd02b442a50888508227ecf51e1288a5ccbb77381"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

if [[ "$(uname -s)" != "Linux" || "$(uname -m)" != "x86_64" ]]; then
  echo "This helper installer supports Linux x86_64 only." >&2
  exit 1
fi
if [[ "${EUID}" -ne 0 ]]; then
  echo "Run with sudo: sudo $0" >&2
  exit 1
fi

URL="https://github.com/xjasonlyu/tun2socks/releases/download/${VERSION}/${ASSET}"
curl -fL --retry 3 "$URL" -o "$TMP/helper.zip"
echo "${SHA256}  $TMP/helper.zip" | sha256sum -c -
unzip -q "$TMP/helper.zip" -d "$TMP/unpacked"
BIN="$(find "$TMP/unpacked" -type f \( -name tun2socks -o -name tun2socks-linux-amd64 \) -print -quit)"
if [[ -z "$BIN" ]]; then
  echo "tun2socks binary was not found in release archive" >&2
  exit 1
fi
install -m 0755 "$BIN" /usr/local/bin/tun2socks
/usr/local/bin/tun2socks --version
