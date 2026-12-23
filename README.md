# NOX 2.0

NOX is a Go-based private network client/server. The desktop client is native Fyne; there is no web UI, JavaScript runtime, Wails, or browser shell.

## What's in this revision

- Native desktop shell with connection status, traffic counters, profile import and VPS provisioning.
- QUIC and WSS transports retained from the original NOX core.
- SOCKS5 CONNECT and UDP ASSOCIATE. UDP datagrams are carried over short-lived NOX session streams.
- Linux system TUN mode through `tun2socks` + the local NOX SOCKS5 endpoint. The TUN path supports TCP and UDP because the NOX SOCKS5 server now implements UDP ASSOCIATE.
- App icon in PNG and ICO formats.
- Server provisioning still verifies the SSH host key before sending credentials.

## Important platform status

- **Linux:** SOCKS5/HTTP proxy mode and TUN mode are implemented. TUN requires root/CAP_NET_ADMIN and the `tun2socks` helper.
- **Windows:** native desktop, SOCKS5/HTTP proxy mode and an experimental Wintun TUN manager are included. Windows TUN requires Administrator (the build manifest requests UAC), `tun2socks.exe` and `wintun.dll` in `bin/runtime`. The build script downloads pinned upstream archives and verifies SHA-256 before packaging. Windows route/DNS behavior still needs validation on real Windows 10/11 machines; this is not yet a signed production installer.
- The VPS server is Linux amd64. The desktop installer expects the matching `nox-linux` server binary next to the desktop executable.

This is a functional development release, not a security-audited VPN product. Do not treat the custom obfuscation layer as encryption. QUIC/TLS provides transport encryption; the custom NOX framing and PSK authentication need an independent review before production use.

## Build on Ubuntu 24.04

Use Go 1.26 or newer and install Fyne's native build prerequisites:

```bash
sudo apt update
sudo apt install -y build-essential pkg-config libgl1-mesa-dev xorg-dev
make deps
make test
make desktop
```

Artifacts:

- `bin/nox-desktop` - native desktop app
- `bin/nox-linux` - Linux amd64 server used by the VPS installer
- `bin/nox-icon.png` - app icon

For a Windows desktop build, use Windows 10/11, Go 1.26+, a working Fyne/CGO toolchain and PowerShell. From the repository root run:

```powershell
.\scripts\windows\build.ps1
```

The script creates `dist\NOX-Windows-x64.zip`. Extract the complete ZIP and launch `NOX.exe`; keep the `runtime` folder beside it. The EXE contains the NOX icon and UAC manifest, so Windows asks for Administrator permission at startup. The Linux VPS server binary is still built separately with `make build-server` on Linux and must be included in the release package for VPS provisioning.

Run:

```bash
./bin/nox-desktop
```

## Enable Linux TUN

Install the pinned `tun2socks` helper (v2.7.0, checksum verified by the script):

```bash
make install-tun-helper
```

Then start the desktop app with network-administration privileges. For a local development build:

```bash
sudo ./bin/nox-desktop
```

Select a profile, enable **Системный VPN (TUN)**, then connect. On Linux NOX starts `tun2socks` and configures `nox0`. On Windows it starts the bundled `tun2socks.exe`, which creates the Wintun adapter named `NOX`; NOX pins the server endpoint through the physical gateway and installs split default routes through Wintun. Disconnect removes the routes created by NOX. The Windows path is experimental: validate DNS, IPv6, reconnect and crash recovery on the target machine before relying on it.

Do not run two VPN clients that both rewrite the default route at the same time. If the app is forcibly killed while TUN is active, restore the original default route manually using the gateway/interface shown by `ip route` / `ip -6 route`, then remove `nox0` with `sudo ip link delete nox0`.

## VPS provisioning

1. Open **Установка сервера**.
2. Enter VPS host and root password, or configure an SSH key.
3. Verify the SSH fingerprint shown by the app.
4. Confirm installation.

The app uploads `bin/nox-linux`, installs a systemd service and saves the returned `nox://` profile. The VPS firewall must allow the selected NOX QUIC UDP port(s), and TCP 443 if WSS is configured.

## Wire protocol changes

See [`PROTOCOL_V2.md`](PROTOCOL_V2.md). TCP CONNECT framing remains compatible with the original stream framing. UDP is a new NOX v2 stream command and requires a v2 server.
