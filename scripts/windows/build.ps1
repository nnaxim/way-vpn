param([switch]$SkipRestore)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
Push-Location $root
try {
  New-Item -ItemType Directory -Force -Path bin | Out-Null
  $env:CGO_ENABLED = '0'
  $env:GOARCH = 'amd64'
  $env:GOOS = 'linux'
  go build -trimpath -ldflags="-s -w" -o bin/nox-linux ./cmd/nox
  if ($LASTEXITCODE) { throw 'Linux server build failed' }
  $env:GOOS = 'windows'
  go build -trimpath -ldflags="-s -w" -o bin/nox.exe ./cmd/nox
  if ($LASTEXITCODE) { throw 'Windows client build failed' }
  if (!$SkipRestore) {
    & "$PSScriptRoot\install-runtime.ps1"
    npm.cmd --prefix electron ci --no-fund --no-audit
    if ($LASTEXITCODE) { throw 'npm ci failed' }
  }
  foreach ($file in 'tun2socks.exe','wintun.dll','WINTUN-LICENSE.txt') {
    if (!(Test-Path "bin/runtime/$file")) { throw "Missing runtime file: $file" }
  }
  # electron-builder requires a 256px source for the Windows icon.
  Add-Type -AssemblyName System.Drawing
  $source = [Drawing.Image]::FromFile("$root\electron\way.png")
  $icon = [Drawing.Bitmap]::new($source, 256, 256)
  try { $icon.Save("$root\bin\way.png", [Drawing.Imaging.ImageFormat]::Png) }
  finally { $icon.Dispose(); $source.Dispose() }
  npm.cmd --prefix electron run dist
  if ($LASTEXITCODE) { throw 'NSIS packaging failed' }
  Write-Host "Built $root\dist\Way-Windows-x64.exe"
} finally {
  Pop-Location
}
