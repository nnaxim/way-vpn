#!/bin/sh
set -eu
cd "$(dirname "$0")"
if [ ! -x bin/nox-linux ]; then
    mkdir -p bin
    "${GO:-go}" build -o bin/nox-linux ./cmd/nox
fi
project=$PWD
cache=${XDG_CACHE_HOME:-"$HOME/.cache"}
apparmor_restrict=/proc/sys/kernel/apparmor_restrict_unprivileged_userns
if [ -r "$apparmor_restrict" ] && [ "$(cat "$apparmor_restrict")" = 1 ]; then
    system_runtime=/opt/nox-electron/41.0.2/electron
    if [ ! -x "$system_runtime" ] || [ ! -f /etc/apparmor.d/nox-electron-41-0-2 ]; then
        ./setup-electron-sandbox.sh
    fi
    exec "$system_runtime" --disable-setuid-sandbox "$project/electron" "$@"
fi
runtime="$cache/nox/electron-41.0.2"
if [ -x "$runtime/electron" ]; then
    exec "$runtime/electron" --disable-setuid-sandbox "$project/electron" "$@"
fi
for archive in "$cache"/electron/*/electron-v41.0.2-linux-x64.zip; do
    if [ -f "$archive" ]; then
        mkdir -p "$runtime"
        unzip -qo "$archive" -d "$runtime"
        exec "$runtime/electron" --disable-setuid-sandbox "$project/electron" "$@"
    fi
done
cd electron
if [ ! -x node_modules/.bin/electron ]; then
    npm install --no-audit --no-fund
fi
exec ./node_modules/.bin/electron --disable-setuid-sandbox . "$@"
