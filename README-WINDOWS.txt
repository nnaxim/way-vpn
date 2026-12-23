NOX for Windows x64

1. Extract the complete archive to a folder. Do not move NOX.exe away from the runtime folder.
2. Double-click NOX.exe.
3. Approve the Windows Administrator (UAC) prompt. It is required to create the Wintun adapter and install routes.
4. Import your nox:// profile, enable System VPN (TUN), and connect.
5. Disconnect from NOX before shutting down Windows or changing network adapters.

The runtime folder contains tun2socks.exe and wintun.dll. Keep it beside NOX.exe.

This is an experimental development build. DNS, IPv6, sleep/resume, network changes, and crash recovery still need testing on real Windows 10/11 systems. Do not use it as a production VPN until those tests are complete.
