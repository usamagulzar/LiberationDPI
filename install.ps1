<#
.SYNOPSIS
    Installs (or updates) LiberationDPI for the current user.
.DESCRIPTION
    Downloads the latest LiberationDPI.exe from GitHub Releases, checks its
    SHA-256 against the digest GitHub publishes for the file, puts it in
    %LOCALAPPDATA%\Programs\LiberationDPI, adds a Start Menu shortcut and
    starts it. Needs no administrator rights; the app itself asks for them
    (once, through UAC) when it starts.

    Recommended: download LiberationDPI-windows-amd64.exe from the Releases
    page and run it directly. This script is the one-line alternative:

        irm https://raw.githubusercontent.com/usamagulzar/LiberationDPI/main/install.ps1 | iex
#>
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch { Write-Verbose 'Keeping the default TLS setting' }

$repo = 'usamagulzar/LiberationDPI'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$assetName = "LiberationDPI-windows-$arch.exe"
$dir = Join-Path $env:LOCALAPPDATA 'Programs\LiberationDPI'
$exe = Join-Path $dir 'LiberationDPI.exe'

Write-Host 'LiberationDPI installer' -ForegroundColor Cyan
$release = Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases/latest" -Headers @{ 'User-Agent' = 'LiberationDPI-Installer' }
$asset = $release.assets | Where-Object { $_.name -eq $assetName } | Select-Object -First 1
if (-not $asset) { throw "Release $($release.tag_name) has no $assetName." }
if (-not $asset.digest -or $asset.digest -notmatch '^sha256:[0-9a-fA-F]{64}$') {
    throw 'GitHub published no SHA-256 digest for this file; refusing to install it.'
}
$expected = $asset.digest.Substring(7).ToLowerInvariant()

New-Item -ItemType Directory -Force -Path $dir | Out-Null
$tmp = Join-Path $dir 'LiberationDPI.download'
Write-Host "Downloading $($release.tag_name)..."
Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $tmp -UseBasicParsing
$actual = (Get-FileHash -Algorithm SHA256 -Path $tmp).Hash.ToLowerInvariant()
if ($actual -ne $expected) {
    Remove-Item $tmp -Force
    throw "Checksum mismatch (expected $expected, got $actual). Nothing was installed."
}
Write-Host "Checksum verified: $actual" -ForegroundColor Green

# Stop a running copy so the file can be replaced.
Get-Process -Name 'LiberationDPI' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe } | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 800
Move-Item -Force -Path $tmp -Destination $exe

$lnk = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\LiberationDPI.lnk'
$shell = New-Object -ComObject WScript.Shell
$sc = $shell.CreateShortcut($lnk)
$sc.TargetPath = $exe
$sc.WorkingDirectory = $dir
$sc.Description = 'LiberationDPI'
$sc.Save()

Write-Host "Installed to $exe" -ForegroundColor Green
Write-Host 'Starting LiberationDPI (Windows will ask for administrator permission once)...'
Start-Process -FilePath $exe
