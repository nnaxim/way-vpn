#!/bin/sh
set -eu

cache=${XDG_CACHE_HOME:-"$HOME/.cache"}
runtime=/opt/nox-electron/41.0.2
profile=/etc/apparmor.d/nox-electron-41-0-2
staging=$(mktemp -d)
trap 'rm -rf "$staging"' EXIT

for archive in "$cache"/electron/*/electron-v41.0.2-linux-x64.zip; do
    if [ -f "$archive" ]; then
        unzip -q "$archive" -d "$staging/runtime"
        break
    fi
done
if [ ! -x "$staging/runtime/electron" ]; then
    echo 'В кэше Electron отсутствует архив electron-v41.0.2-linux-x64.zip.' >&2
    exit 1
fi

cat > "$staging/profile" <<'PROFILE'
abi <abi/4.0>,
include <tunables/global>

profile nox-electron-41-0-2 /opt/nox-electron/41.0.2/electron flags=(unconfined) {
    userns,
}
PROFILE

sudo -v
sudo install -d -o root -g root -m 0755 "$runtime"
sudo cp -R --no-preserve=ownership,mode "$staging/runtime/." "$runtime/"
for executable in electron chrome_crashpad_handler; do
    sudo install -o root -g root -m 0755 "$staging/runtime/$executable" "$runtime/$executable"
done
sudo install -o root -g root -m 0644 "$staging/profile" "$profile"
sudo apparmor_parser -r "$profile"
