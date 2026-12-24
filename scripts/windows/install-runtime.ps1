param(
  [string]$Destination = (Join-Path $PSScriptRoot '..\..\bin\runtime')
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# Pinned upstream releases. Verify both archives before extracting.
$tunUrl = 'https://github.com/xjasonlyu/tun2socks/releases/download/v2.6.0/tun2socks-windows-amd64.zip'
$tunSha = '1429e2e3b1ea09052da2c65e5005538b5730d63da37e304f4ad6fd2698a66695'
$wintunUrl = 'https://www.wintun.net/builds/wintun-0.14.1.zip'
$wintunSha = '07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51'

$root = Join-Path $env:TEMP ('way-runtime-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $root, $Destination | Out-Null
try {
  $tunZip = Join-Path $root 'tun2socks.zip'
  $wintunZip = Join-Path $root 'wintun.zip'
  Invoke-WebRequest -Uri $tunUrl -OutFile $tunZip
  Invoke-WebRequest -Uri $wintunUrl -OutFile $wintunZip

  $actual = (Get-FileHash -Algorithm SHA256 $tunZip).Hash.ToLowerInvariant()
  if ($actual -ne $tunSha) { throw "tun2socks SHA256 mismatch: $actual" }
  $actual = (Get-FileHash -Algorithm SHA256 $wintunZip).Hash.ToLowerInvariant()
  if ($actual -ne $wintunSha) { throw "Wintun SHA256 mismatch: $actual" }

  $tunDir = Join-Path $root 'tun'
  $wintunDir = Join-Path $root 'wintun'
  Expand-Archive -LiteralPath $tunZip -DestinationPath $tunDir
  Expand-Archive -LiteralPath $wintunZip -DestinationPath $wintunDir

  $tunExe = Get-ChildItem -LiteralPath $tunDir -Recurse -File | Where-Object { $_.Name -eq 'tun2socks-windows-amd64.exe' } | Select-Object -First 1
  if (-not $tunExe) { throw 'tun2socks executable not found in the verified archive' }
  $dll = Get-ChildItem -LiteralPath $wintunDir -Recurse -File | Where-Object { $_.Name -eq 'wintun.dll' -and $_.FullName -match '[\\/]amd64[\\/]' } | Select-Object -First 1
  if (-not $dll) { throw 'AMD64 wintun.dll not found in the verified archive' }

  Copy-Item $tunExe.FullName (Join-Path $Destination 'tun2socks.exe') -Force
  Copy-Item $dll.FullName (Join-Path $Destination 'wintun.dll') -Force
  $license = Get-ChildItem -LiteralPath $wintunDir -Recurse -File | Where-Object { $_.Name -match '^license(\.txt)?$' } | Select-Object -First 1
  if ($license) { Copy-Item $license.FullName (Join-Path $Destination 'WINTUN-LICENSE.txt') -Force }
  Write-Host "Way Windows runtime installed to: $Destination" -ForegroundColor Green
  Get-ChildItem $Destination | Select-Object Name, Length
}
finally {
  Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
