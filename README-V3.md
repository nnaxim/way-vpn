# NOX v3 development snapshot

This package is a **v3 development foundation**, not a production VPN release.

## Included

- Existing NOX 2.0 codebase retained as the compatibility baseline.
- New isolated `protocol/v3` bounded binary frame codec and unit tests.
- Protocol architecture/security design: `docs/PROTOCOL-V3-DESIGN.md`.
- Desktop UX specification: `docs/UI-SPEC-V3.md`.
- Existing native Fyne desktop, Linux TUN and Windows Wintun work retained for continued development.

## Not yet implemented

- v3 framing is not connected to the existing client/server session code.
- No complete packet-native IP VPN data plane yet. Existing TUN path uses tun2socks; verify TCP/UDP behavior on each OS.
- Windows installer/EXE has not been built or tested on Windows.
- No production kill switch, crash recovery guarantee, DNS/IPv6 leak protection or security audit.
- No stealth/camouflage/DPI-evasion modes. Supported transports remain explicit QUIC/TLS and WebSocket/TLS.

## Tests

With the project's required Go toolchain:

```sh
gofmt -w protocol/v3/*.go
go test ./protocol/v3
```

Full project tests/builds require Go 1.26+ and platform-native GUI toolchains.
