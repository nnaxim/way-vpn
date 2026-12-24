#!/bin/sh
set -eu
cd "$(dirname "$0")"
command -v pkexec >/dev/null || { echo 'Установи pkexec и агент Polkit.' >&2; exit 1; }
for helper in /usr/local/bin/tun2socks /usr/bin/tun2socks; do
    if [ -x "$helper" ]; then
        sudo install -D -o root -g root -m 0755 bin/way-linux /usr/local/libexec/way-linux
        exit 0
    fi
done
echo 'Сначала установи tun2socks в /usr/local/bin или /usr/bin.' >&2
exit 1
