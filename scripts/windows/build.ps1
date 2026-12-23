$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
Set-Location $root

# Build on Windows with Go 1.26+ and the Fyne Windows prerequisites installed.
go install github.com/akavel/rsrc@latest
$rsrc = Join-Path (go env GOPATH) 'bin\rsrc.exe'
& $rsrc -manifest desktop\windows\manifest.xml -ico desktop\assets\nox-icon.ico -o desktop\rsrc_windows_amd64.syso
if ($LASTEXITCODE -ne 0) { throw 'Failed to compile the Windows UAC manifest resource' }

New-Item -ItemType Directory -Force -Path bin | Out-Null
$env:CGO_ENABLED = '1'
go build -trimpath -ldflags='-H windowsgui' -o bin\NOX.exe .\desktop
if ($LASTEXITCODE -ne 0) { throw 'NOX Windows build failed' }

& (Join-Path $PSScriptRoot 'install-runtime.ps1') -Destination (Join-Path $root 'bin\runtime')
if ($LASTEXITCODE -ne 0) { throw 'Failed to install the verified Windows TUN runtime' }
$dist = Join-Path $root 'dist\NOX-Windows-x64'
New-Item -ItemType Directory -Force -Path $dist | Out-Null
Copy-Item bin\NOX.exe $dist\NOX.exe -Force
Copy-Item bin\runtime $dist\runtime -Recurse -Force
Copy-Item README-WINDOWS.txt $dist\README.txt -Force
if (Test-Path bin\nox-linux) { Copy-Item bin\nox-linux $dist\nox-linux -Force }
$archive = Join-Path $root 'dist\NOX-Windows-x64.zip'
if (Test-Path $archive) { Remove-Item $archive -Force }
Compress-Archive -Path (Join-Path $dist '*') -DestinationPath $archive -CompressionLevel Optimal
Write-Host "Build complete: $archive" -ForegroundColor Green
