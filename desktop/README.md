# Way Desktop

Linux TUN uses `tun2socks` and requires root/CAP_NET_ADMIN. Windows TUN uses the Wintun adapter created by the bundled `tun2socks.exe`; the Windows build requests Administrator elevation through its application manifest. Build the Windows package with `scripts/windows/build.ps1`. The package contains `Way.exe` and a `runtime` folder with `tun2socks.exe` and `wintun.dll`.

Windows routing and DNS are experimental and require real Windows 10/11 integration testing. Do not treat this development build as a production VPN client.
