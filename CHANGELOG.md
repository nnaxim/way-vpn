# Changelog

## NOX 2.0 development build

- Reworked the desktop shell around the native Fyne app and embedded application icon.
- Added SOCKS5 UDP ASSOCIATE support to the local inbound.
- Added a UDP exchange command to the NOX stream protocol; server and client carry UDP datagrams through QUIC/WSS sessions.
- Added Linux TUN routing through the pinned `tun2socks` helper, including server-IP bypass routes and normal disconnect route restoration.
- Kept Windows desktop proxy mode, but explicitly disabled Windows TUN until Wintun route management is implemented.
- Removed the stale embedded v1 server binary. The build now compiles `bin/nox-linux` from the same source tree so the VPS installer does not silently deploy an incompatible server.

## Windows TUN development work

- Added a Windows TUN manager using the Wintun adapter created by `tun2socks`.
- Added endpoint bypass routes, split IPv4/IPv6 default routes, adapter DNS configuration and route cleanup.
- Enabled the TUN control in the Windows desktop UI.
- Added a Windows runtime bootstrapper with SHA-256 checks for upstream `tun2socks` and Wintun archives, plus a UAC manifest build script.
- Windows integration remains experimental and has not been run on a real Windows host in this environment.
