<#
.SYNOPSIS
    Self-Healing DPI Bypass Proxy Deployment Engine - LiberationDPI.
.DESCRIPTION
    Installs Mihomo (Clash.Meta), enforces strict security and privacy consent,
    displays maintainer integrity history for public proxy nodes, and executes a
    silent Windows System Tray UI with a built-in Web Control Panel to manually
    override geo-locations and bypass Cloudflare worker loops.
.PARAMETER Uninstall
    Removes all installed components, stops the core engine, clears tray handlers,
    deletes C:\mihomo, and drops the Windows startup hooks cleanly.
.NOTES
    Author:  Usama Gulzar
    Version: 1.2.4
    License: MIT
    GitHub:  https://github.com/ugseecs/LiberationDPI
#>

param(
    [switch]$Uninstall
)

$ScriptVersion      = "1.2.4"
$MinPSVersion       = [Version]"5.1"
$ProgressPreference = 'SilentlyContinue'

# ---------------------------------------------------------------------------
# Guard: PowerShell Version & Admin Escalation
# ---------------------------------------------------------------------------
if ($PSVersionTable.PSVersion -lt $MinPSVersion) {
    Write-Error "PowerShell $MinPSVersion or later is required. You have $($PSVersionTable.PSVersion)."
    Exit 1
}

$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $isAdmin) {
    Write-Host "[*] Requesting Administrator Privileges..." -ForegroundColor Yellow
    $argList = "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`""
    if ($Uninstall) { $argList += " -Uninstall" }
    Start-Process powershell.exe -ArgumentList $argList -Verb RunAs
    Exit
}

# ---------------------------------------------------------------------------
# Core Layout Paths Matrix
# ---------------------------------------------------------------------------
$TargetDir     = "C:\mihomo"
$ProvidersDir  = "$TargetDir\providers"
$ConfigFile    = "$TargetDir\config.yaml"
$BinaryFile    = "$TargetDir\mihomo.exe"
$ProvidersFile = "$TargetDir\providers.json"
$CommonFile    = "$TargetDir\Common.ps1"
$TrayFile      = "$TargetDir\TrayApp.ps1"
$WarpFile      = "$TargetDir\warp.json"
$StartupFolder = [System.Environment]::GetFolderPath('Startup')
$VbsScript     = "$StartupFolder\LaunchMihomoTray.vbs"
$MixedPort     = 40000

# ---------------------------------------------------------------------------
# UNINSTALLER PIPELINE
# ---------------------------------------------------------------------------
if ($Uninstall) {
    Clear-Host
    Write-Host "=========================================================" -ForegroundColor Yellow
    Write-Host "           LiberationDPI - UNINSTALLER RUNTIME           " -ForegroundColor Yellow
    Write-Host "=========================================================" -ForegroundColor Yellow

    Write-Host "`n[1/4] Stripping active binary proxy threads..." -ForegroundColor Cyan
    Stop-Process -Name "mihomo" -Force -ErrorAction SilentlyContinue

    Write-Host "[2/4] Dismantling background scripts and tray engines..." -ForegroundColor Cyan
    Get-CimInstance Win32_Process -Filter "Name='powershell.exe' OR Name='pwsh.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -and $_.CommandLine -like "*TrayApp.ps1*" } |
        ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

    Get-CimInstance Win32_Process -Filter "Name='wscript.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -and $_.CommandLine -like "*LaunchMihomoTray.vbs*" } |
        ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

    Write-Host "[3/4] Tearing down boot startup hooks..." -ForegroundColor Cyan
    Remove-Item -Path $VbsScript -Force -ErrorAction SilentlyContinue

    Write-Host "[4/4] Purging installation directory C:\mihomo..." -ForegroundColor Cyan
    Remove-Item -Path $TargetDir -Recurse -Force -ErrorAction SilentlyContinue

    Write-Host "`n=========================================================" -ForegroundColor Green
    Write-Host " SUCCESS: Uninstall complete. All components scrubbed.    " -ForegroundColor Green
    Write-Host "=========================================================" -ForegroundColor Green
    Write-Host "`nPress Enter to close this window..." -ForegroundColor DarkGray
    Read-Host
    Exit 0
}


# Guard: Public Node Security Warning & Strict Consent Gatekeeper
# ---------------------------------------------------------------------------
Clear-Host
Write-Host "=========================================================" -ForegroundColor Red
Write-Host "      SECURITY AND PRIVACY CONSENT: READ CAREFULLY       " -ForegroundColor Red
Write-Host "=========================================================" -ForegroundColor Red
Write-Host " This deployment engine utilizes free, community-driven"
Write-Host " proxy subscription providers to mitigate DPI blocks."
Write-Host "`n [!] CRITICAL SECURITY RULES:" -ForegroundColor Yellow
Write-Host "  1. METADATA EXPOSURE: Public server volunteers can log"
Write-Host "     your DNS routing lookups and target destination IPs." -ForegroundColor DarkGray
Write-Host "  2. SECURE LOGINS: Do NOT input plain-text credentials or"
Write-Host "     access highly sensitive profiles (banking, primary mail)"
Write-Host "     globally through public exit nodes." -ForegroundColor DarkGray
Write-Host "  3. ENCRYPTION SAFEGUARD: Standard browser HTTPS/TLS layer"
Write-Host "     remains fully secure; node operators cannot see passwords." -ForegroundColor DarkGray
Write-Host "`n RECOMMENDATION: Keep browser extensions (ZeroOmega/SwitchyOmega)" -ForegroundColor Cyan
Write-Host " on 'Auto Switch' mode. Route ONLY censored domains through" -ForegroundColor Cyan
Write-Host " the proxy port, keeping 99% of normal traffic on your raw ISP." -ForegroundColor Cyan
Write-Host "---------------------------------------------------------"

$Consent = Read-Host " Type 'Y' to accept these privacy terms and continue, or 'N' to abort"
if ($Consent -notmatch '^[Yy]$') {
    Write-Host "`n [*] Deployment terminated by user consent guard. No system modifications made." -ForegroundColor Red
    Start-Sleep -Seconds 3
    Exit 0
}


# INSTALLATION FLOW
# ---------------------------------------------------------------------------
Clear-Host
Write-Host "=========================================================" -ForegroundColor Green
Write-Host "   AUTOMATED SELF-HEALING DPI BYPASS DEPLOYMENT ENGINE   " -ForegroundColor Green
Write-Host "   Version $ScriptVersion                                 " -ForegroundColor Green
Write-Host "=========================================================" -ForegroundColor Green

if (-not (Test-Path $TargetDir)) {
    New-Item -Path $TargetDir -ItemType Directory -Force | Out-Null
}

# ---------------------------------------------------------------------------
# Step 1: Clean up existing conflicting processes
# ---------------------------------------------------------------------------
Write-Host "`n[1/6] Terminating active processes and old tray instances..." -ForegroundColor Cyan
Stop-Process -Name "mihomo" -Force -ErrorAction SilentlyContinue

Get-CimInstance Win32_Process -Filter "Name='powershell.exe' OR Name='pwsh.exe'" -ErrorAction SilentlyContinue |
    Where-Object { $_.CommandLine -and $_.CommandLine -like "*TrayApp.ps1*" } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

Get-CimInstance Win32_Process -Filter "Name='wscript.exe'" -ErrorAction SilentlyContinue |
    Where-Object { $_.CommandLine -and $_.CommandLine -like "*LaunchMihomoTray.vbs*" } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Start-Sleep -Seconds 1

# ---------------------------------------------------------------------------
# Step 2: Fetch Latest Binary Directly (No Version Comparisons)
# ---------------------------------------------------------------------------
Write-Host "[2/6] Fetching latest Mihomo core binary from GitHub..." -ForegroundColor Cyan

# FIX: force TLS 1.2/1.3 - PowerShell 5.1 can default to TLS 1.0, which
# GitHub's endpoints reject outright ("Could not create SSL/TLS secure channel").
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls13
} catch {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
}

function Invoke-GitHubApiWithRetry {
    param([string]$Uri, [int]$MaxAttempts = 3)
    for ($i = 1; $i -le $MaxAttempts; $i++) {
        try {
            $headers = @{ "User-Agent" = "LiberationDPI-Installer" }
            return Invoke-RestMethod -Uri $Uri -Headers $headers -UseBasicParsing -ErrorAction Stop
        } catch {
            $resp = $_.Exception.Response
            $status = if ($resp) { [int]$resp.StatusCode } else { 0 }
            if ($status -eq 403 -or $status -eq 429) {
                Write-Host "      [!] GitHub API rate-limited (HTTP $status). Waiting 15s and retrying ($i/$MaxAttempts)..." -ForegroundColor Yellow
                Start-Sleep -Seconds 15
                continue
            }
            if ($i -eq $MaxAttempts) { throw }
            Write-Host "      [!] Request failed ($($_.Exception.Message)). Retrying ($i/$MaxAttempts)..." -ForegroundColor Yellow
            Start-Sleep -Seconds 5
        }
    }
}

try {
    # 1. Fetch release info (with retry/backoff)
    $Release = Invoke-GitHubApiWithRetry -Uri "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"
    if (-not $Release) { throw "Empty response from GitHub API after retries." }

    # 2. Get the specific Windows asset URL (with fallback patterns)
    $Asset = $Release.assets | Where-Object { $_.name -like "*windows-amd64-compatible*.zip" } | Select-Object -First 1
    if (-not $Asset) {
        $Asset = $Release.assets | Where-Object { $_.name -like "*windows-amd64*.zip" -and $_.name -notlike "*go*" } | Select-Object -First 1
    }
    if (-not $Asset) {
        $Asset = $Release.assets | Where-Object { $_.name -like "*windows*amd64*" } | Select-Object -First 1
    }
    if (-not $Asset -or -not $Asset.browser_download_url) {
        Write-Host "      [!] Available assets in this release:" -ForegroundColor Yellow
        $Release.assets | ForEach-Object { Write-Host "         - $($_.name)" -ForegroundColor DarkGray }
        throw "No matching Windows amd64 asset found in the latest release."
    }

    # 3. Clean environment
    if (Test-Path "$TargetDir\mihomo.zip") { Remove-Item "$TargetDir\mihomo.zip" -Force }

    # 4. Download
    Write-Host "      Downloading: $($Asset.name)..." -ForegroundColor Yellow
    Invoke-WebRequest -Uri $Asset.browser_download_url -OutFile "$TargetDir\mihomo.zip" -UseBasicParsing -ErrorAction Stop

    # 5. Extract and Deploy
    $ExtractedPath = "$TargetDir\extracted"
    if (Test-Path $ExtractedPath) { Remove-Item $ExtractedPath -Recurse -Force }
    Expand-Archive -Path "$TargetDir\mihomo.zip" -DestinationPath $ExtractedPath -Force

    $ExeFile = Get-ChildItem -Path $ExtractedPath -Filter "*.exe" -Recurse | Select-Object -First 1
    if (-not $ExeFile) { throw "No .exe found inside the downloaded archive." }
    Move-Item -Path $ExeFile.FullName -Destination $BinaryFile -Force

    # 6. Cleanup
    Remove-Item -Path $ExtractedPath, "$TargetDir\mihomo.zip" -Recurse -Force
    Write-Host "[OK] Latest core deployed successfully." -ForegroundColor Green
}
catch {
    Write-Host "[!] Fatal Error during binary fetch: $($_.Exception.Message)" -ForegroundColor Red
    Exit 1
}

# ---------------------------------------------------------------------------
# Step 3: Write the shared logic & UI Config (Common.ps1)
# ---------------------------------------------------------------------------
Write-Host "[3/6] Packaging functional logic layers and provider intel (Common.ps1)..." -ForegroundColor Cyan

$CommonScriptContent = @'
function Get-ProviderKey {
    param([string]$Name)
    $key = $Name.ToLower() -replace '[^a-z0-9]+', '-'
    return $key.Trim('-')
}

function Get-DefaultProviders {
    # NOTE (v1.2.2): every URL below returned HTTP 200 with a valid Clash
    # config and had a repo commit within the last ~24h when checked.
    # Dropped: Vxiaov (stale for a year) and AutoMergePublicNodes (serves
    # the same file as NoMoreWalls).
    # Speed note: the enabled set is deliberately small. Thousands of nodes
    # in one pool make every health-check round slow, which is what makes
    # the tunnel feel sluggish. Big pools are kept disabled as failover.
    return @(
        [PSCustomObject]@{ Name = "NoMoreWalls";       Url = "https://raw.githubusercontent.com/peasoft/NoMoreWalls/master/list.yml";                                   Enabled = $true;  Desc = "Pre-filtered, ~90 nodes, updated hourly. Best speed/size ratio." },
        [PSCustomObject]@{ Name = "Ermaozi GitHub";    Url = "https://raw.githubusercontent.com/ermaozi/get_subscribe/main/subscribe/clash.yml";                        Enabled = $true;  Desc = "~165 nodes incl. hysteria2/vless/trojan. Updated daily." },
        [PSCustomObject]@{ Name = "TS-SF Fly";         Url = "https://raw.githubusercontent.com/ts-sf/fly/main/clash";                                                  Enabled = $true;  Desc = "~200 vmess nodes, speed-tested at build time. Updated daily." },
        [PSCustomObject]@{ Name = "Ruk1ng001 Track";   Url = "https://raw.githubusercontent.com/Ruk1ng001/freeSub/main/clash.yaml";                                     Enabled = $false; Desc = "Small (~15 usable nodes, ss/vless). Failover only." },
        [PSCustomObject]@{ Name = "Anaer Automations"; Url = "https://raw.githubusercontent.com/anaer/Sub/main/clash.yaml";                                             Enabled = $false; Desc = "~1,800 nodes. Large pool, slower health checks. Enable if the others fail." },
        [PSCustomObject]@{ Name = "V2RayAggregator";   Url = "https://raw.githubusercontent.com/mahdibland/V2RayAggregator/master/sub/sub_merge_yaml.yml";             Enabled = $false; Desc = "~4,000 usable nodes (1 MB file). Heavy; last resort." }
    )
}

function Save-Providers {
    param([string]$Path, [array]$Providers)
    $Providers | ConvertTo-Json -Depth 4 | Set-Content -Path $Path -Encoding UTF8
}

function Get-Providers {
    param([string]$Path)
    if (Test-Path $Path) {
        try { return @(Get-Content -Path $Path -Raw | ConvertFrom-Json) } catch { }
    }
    $defaults = Get-DefaultProviders
    Save-Providers -Path $Path -Providers $defaults
    return $defaults
}

function Get-WarpProfile {
    param([string]$Path = "C:\mihomo\warp.json")
    if (Test-Path $Path) {
        try { return (Get-Content -Path $Path -Raw | ConvertFrom-Json) } catch { }
    }
    return $null
}

function Save-WarpProfile {
    param([string]$Path = "C:\mihomo\warp.json", $WarpData)
    $WarpData | ConvertTo-Json -Depth 4 | Set-Content -Path $Path -Encoding UTF8
}

function Build-Config {
    param([array]$Providers, [string]$ConfigPath, [int]$Port = 40000, [string]$WarpPath = "C:\mihomo\warp.json")

    $enabled = @($Providers | Where-Object { $_.Enabled })
    if ($enabled.Count -eq 0 -and $Providers.Count -gt 0) {
        $Providers[0].Enabled = $true
        $enabled = @($Providers[0])
    }

    $providerBlock = New-Object System.Text.StringBuilder
    $useBlock      = New-Object System.Text.StringBuilder

    foreach ($p in $enabled) {
        $key = Get-ProviderKey -Name $p.Name
        [void]$providerBlock.AppendLine("  ${key}:")
        [void]$providerBlock.AppendLine("    type: http")
        [void]$providerBlock.AppendLine("    url: `"$($p.Url)`"")
        [void]$providerBlock.AppendLine("    interval: 1800")
        [void]$providerBlock.AppendLine("    path: ./providers/$key.yaml")
        [void]$providerBlock.AppendLine("    exclude-type: `"http|socks5|ssr`"")
        [void]$providerBlock.AppendLine("    exclude-filter: `"(?i)(expired|traffic|流量|过期|剩余|订阅|官网|group|频道|telegram)`"")
        [void]$providerBlock.AppendLine("    health-check:")
        [void]$providerBlock.AppendLine("      enable: true")
        [void]$providerBlock.AppendLine("      interval: 300")
        [void]$providerBlock.AppendLine("      timeout: 6000")
        [void]$providerBlock.AppendLine("      lazy: true")
        [void]$providerBlock.AppendLine("      url: https://www.gstatic.com/generate_204")
        [void]$useBlock.AppendLine("      - $key")
    }

    # ---- Cloudflare WARP (optional WireGuard outbound) -----------------
    # Several endpoints/ports are generated because ISPs often block one
    # UDP port but not another. The "obf" variants send junk packets before
    # the handshake (AmneziaWG-style), which defeats simple WireGuard DPI.
    $warp   = Get-WarpProfile -Path $WarpPath
    $warpOn = ($warp -and $warp.Enabled -and $warp.PrivateKey)
    $warpProxyBlock = ""
    $warpGroupBlock = ""
    $globalExtra    = ""
    if ($warpOn) {
        $endpoints = @(
            @{ N = "WARP-2408";     S = "162.159.192.1"; P = 2408; Obf = $false },
            @{ N = "WARP-500";      S = "162.159.192.1"; P = 500;  Obf = $false },
            @{ N = "WARP-4500";     S = "162.159.192.1"; P = 4500; Obf = $false },
            @{ N = "WARP-1701";     S = "162.159.192.1"; P = 1701; Obf = $false },
            @{ N = "WARP-alt-2408"; S = "162.159.195.1"; P = 2408; Obf = $false },
            @{ N = "WARP-obf-2408"; S = "162.159.192.1"; P = 2408; Obf = $true  },
            @{ N = "WARP-obf-4500"; S = "162.159.192.1"; P = 4500; Obf = $true  }
        )
        $resv = ""
        if ($warp.Reserved -and @($warp.Reserved).Count -eq 3) {
            $resv = "    reserved: [" + (@($warp.Reserved) -join ", ") + "]"
        }
        $wp = New-Object System.Text.StringBuilder
        [void]$wp.AppendLine("proxies:")
        foreach ($e in $endpoints) {
            [void]$wp.AppendLine("  - name: `"$($e.N)`"")
            [void]$wp.AppendLine("    type: wireguard")
            [void]$wp.AppendLine("    server: $($e.S)")
            [void]$wp.AppendLine("    port: $($e.P)")
            [void]$wp.AppendLine("    ip: $($warp.Ip)")
            [void]$wp.AppendLine("    private-key: `"$($warp.PrivateKey)`"")
            [void]$wp.AppendLine("    public-key: `"$($warp.PublicKey)`"")
            [void]$wp.AppendLine("    allowed-ips: ['0.0.0.0/0']")
            if ($resv) { [void]$wp.AppendLine($resv) }
            [void]$wp.AppendLine("    udp: true")
            [void]$wp.AppendLine("    mtu: 1280")
            [void]$wp.AppendLine("    remote-dns-resolve: true")
            [void]$wp.AppendLine("    dns: [1.1.1.1, 1.0.0.1]")
            if ($e.Obf) {
                [void]$wp.AppendLine("    amnezia-wg-option:")
                [void]$wp.AppendLine("      jc: 120")
                [void]$wp.AppendLine("      s1: 0")
                [void]$wp.AppendLine("      s2: 0")
            }
        }
        $warpProxyBlock = $wp.ToString().TrimEnd()
        $names = ($endpoints | ForEach-Object { "      - `"$($_.N)`"" }) -join "`n"
        $warpGroupBlock = @"

  - name: "WARP-Auto"
    type: url-test
    proxies:
$names
    url: "https://www.gstatic.com/generate_204"
    interval: 300
    tolerance: 50
    lazy: false

  - name: "Smart-Exit"
    type: fallback
    proxies:
      - "WARP-Auto"
      - "Auto-Fastest"
    url: "https://www.gstatic.com/generate_204"
    interval: 120
    lazy: false
"@
        $globalExtra = "      - `"Smart-Exit`"`n      - `"WARP-Auto`"`n"
    }

    $yaml = @"
mixed-port: $Port
allow-lan: false
mode: rule
log-level: info
ipv6: false

external-controller: 127.0.0.1:9090
external-ui: ui
external-ui-url: "https://github.com/MetaCubeX/metacubexd/archive/refs/heads/gh-pages.zip"

dns:
  enable: true
  ipv6: false
  enhanced-mode: fake-ip
  listen: 127.0.0.1:1053
  default-nameserver: [1.1.1.1, 8.8.8.8]
  nameserver: [https://1.1.1.1/dns-query, https://8.8.8.8/dns-query]

$warpProxyBlock

proxy-providers:
$($providerBlock.ToString().TrimEnd())

proxy-groups:
  - name: "Global-Exit"
    type: select
    proxies:
$globalExtra      - "Auto-Fastest"
      - "Fallback-Chain"
    use:
$($useBlock.ToString().TrimEnd())

  - name: "Auto-Fastest"
    type: url-test
    use:
$($useBlock.ToString().TrimEnd())
    url: "https://www.gstatic.com/generate_204"
    interval: 300
    tolerance: 30
    lazy: false

  - name: "Fallback-Chain"
    type: fallback
    use:
$($useBlock.ToString().TrimEnd())
    url: "https://www.gstatic.com/generate_204"
    interval: 300
    lazy: false
$warpGroupBlock

rules:
  - MATCH,Global-Exit
"@
    Set-Content -Path $ConfigPath -Value $yaml -Encoding UTF8
}

function Test-ProxyConnection {
    param([int]$Port = 40000)
    # v1.2.3: PowerShell web request via the HTTP side of the mixed port
    # (the old curl.exe call fails on some Windows curl builds).
    try {
        $r = Invoke-WebRequest -Uri "https://www.gstatic.com/generate_204" -Proxy "http://127.0.0.1:$Port" -UseBasicParsing -TimeoutSec 10 -ErrorAction Stop
        return ($r.StatusCode -eq 204 -or $r.StatusCode -eq 200)
    } catch { return $false }
}

function Test-ProviderSources {
    param([array]$Providers)
    # Diagnostic: GETs each raw subscription URL directly (bypassing the
    # local proxy), checks it is non-empty and contains a proxies list,
    # so dead/empty sources are identified before Mihomo tries them.
    # (GET, not HEAD: raw.githubusercontent.com is not reliable with HEAD.)
    $results = @()
    foreach ($p in $Providers) {
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        try {
            $resp = Invoke-WebRequest -Uri $p.Url -UseBasicParsing -TimeoutSec 15 -ErrorAction Stop
            $sw.Stop()
            $hasProxies = ($resp.Content -match 'proxies:')
            $status = if ($hasProxies) { "OK ($($resp.StatusCode))" } else { "BAD FORMAT ($($resp.StatusCode))" }
            $results += [PSCustomObject]@{
                Name    = $p.Name
                Status  = $status
                Latency = "$($sw.ElapsedMilliseconds) ms"
            }
        } catch {
            $sw.Stop()
            $results += [PSCustomObject]@{
                Name    = $p.Name
                Status  = "DEAD/UNREACHABLE"
                Latency = "timeout"
            }
        }
    }
    return $results
}
'@

Set-Content -Path $CommonFile -Value $CommonScriptContent -Encoding UTF8

# ---------------------------------------------------------------------------
# Step 4: Write the tray application (TrayApp.ps1) with Dashboard Link
# ---------------------------------------------------------------------------
Write-Host "[4/6] Exporting native System Tray UI layer (TrayApp.ps1)..." -ForegroundColor Cyan

$TrayAppContent = @'
$script:TargetDir     = "C:\mihomo"
$script:ConfigFile    = "$script:TargetDir\config.yaml"
$script:BinaryFile    = "$script:TargetDir\mihomo.exe"
$script:ProvidersFile = "$script:TargetDir\providers.json"
$script:WarpFile      = "$script:TargetDir\warp.json"
$script:CommonScript  = "$script:TargetDir\Common.ps1"
$script:Port          = 40000

. $script:CommonScript

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

[System.Windows.Forms.Application]::EnableVisualStyles()

function Stop-Mihomo {
    Get-Process -Name "mihomo" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
}

function Start-Mihomo {
    Stop-Mihomo
    try {
        $psi = New-Object System.Diagnostics.ProcessStartInfo
        $psi.FileName         = $script:BinaryFile
        $psi.Arguments        = "-d ."
        $psi.WorkingDirectory = $script:TargetDir
        $psi.WindowStyle      = [System.Diagnostics.ProcessWindowStyle]::Hidden
        $psi.CreateNoWindow   = $true
        $psi.UseShellExecute  = $false
        [void][System.Diagnostics.Process]::Start($psi)
    } catch { }
}

# ---------------------------------------------------------------------------
# Watchdog Engine: Auto-healing for the Mihomo core
# ---------------------------------------------------------------------------
$Watchdog = New-Object System.Windows.Forms.Timer
$Watchdog.Interval = 10000 # 10-second heartbeat check
$Watchdog.Add_Tick({
    $process = Get-Process -Name "mihomo" -ErrorAction SilentlyContinue
    if (-not $process) {
        # Silent restart: only alert if the user is actively looking at the tray
        Start-Mihomo
        $script:notifyIcon.ShowBalloonTip(2000, "LiberationDPI", "Engine heartbeat lost. Recovering tunnel...", [System.Windows.Forms.ToolTipIcon]::Warning)
    }
})
$Watchdog.Start()

function Rebuild-And-Restart {
    $providers = Get-Providers -Path $script:ProvidersFile
    Build-Config -Providers $providers -ConfigPath $script:ConfigFile -Port $script:Port
    Start-Mihomo
}

$script:icon = $null
try {
    $cplPath     = Join-Path $env:SystemRoot "System32\inetcpl.cpl"
    $script:icon = [System.Drawing.Icon]::ExtractAssociatedIcon($cplPath)
} catch {
    $script:icon = [System.Drawing.SystemIcons]::Application
}

$script:notifyIcon              = New-Object System.Windows.Forms.NotifyIcon
$script:notifyIcon.Icon         = $script:icon
$script:notifyIcon.Text         = "Mihomo Core Router (127.0.0.1:$script:Port)"
$script:notifyIcon.Visible      = $true

$script:contextMenu             = New-Object System.Windows.Forms.ContextMenuStrip
$script:notifyIcon.ContextMenuStrip = $script:contextMenu

function Rebuild-Menu {
    $script:contextMenu.Items.Clear()

    $statusItem         = New-Object System.Windows.Forms.ToolStripMenuItem
    $statusItem.Text    = "Mihomo Core Active: 127.0.0.1:$($script:Port)"
    $statusItem.Enabled = $false
    [void]$script:contextMenu.Items.Add($statusItem)
    [void]$script:contextMenu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))

    $uiItem      = New-Object System.Windows.Forms.ToolStripMenuItem
    $uiItem.Text = "Open Web Control Panel"
    $uiItem.Add_Click({ Start-Process "http://127.0.0.1:9090/ui" })
    [void]$script:contextMenu.Items.Add($uiItem)

    [void]$script:contextMenu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))

    $serversHeader         = New-Object System.Windows.Forms.ToolStripMenuItem
    $serversHeader.Text    = "Censorship Circumvention Tracks"
    $serversHeader.Enabled = $false
    [void]$script:contextMenu.Items.Add($serversHeader)

    $providers = Get-Providers -Path $script:ProvidersFile
    foreach ($p in $providers) {
        $item              = New-Object System.Windows.Forms.ToolStripMenuItem
        $item.Text         = $p.Name
        $item.CheckOnClick = $true
        $item.Checked      = $p.Enabled
        $item.Add_Click({
            $clickedName = $this.Text
            $all = Get-Providers -Path $script:ProvidersFile
            foreach ($pp in $all) {
                if ($pp.Name -eq $clickedName) { $pp.Enabled = -not $pp.Enabled }
            }
            Save-Providers -Path $script:ProvidersFile -Providers $all
            $script:notifyIcon.ShowBalloonTip(1500, "Mihomo Core", "Hot-reloading network maps...", [System.Windows.Forms.ToolTipIcon]::Info)
            Rebuild-And-Restart
            Rebuild-Menu
        })
        [void]$script:contextMenu.Items.Add($item)
    }

    $warpData = Get-WarpProfile -Path $script:WarpFile
    if ($warpData) {
        $warpItem              = New-Object System.Windows.Forms.ToolStripMenuItem
        $warpItem.Text         = "Cloudflare WARP (preferred exit)"
        $warpItem.CheckOnClick = $true
        $warpItem.Checked      = [bool]$warpData.Enabled
        $warpItem.Add_Click({
            $wd = Get-WarpProfile -Path $script:WarpFile
            $wd.Enabled = -not [bool]$wd.Enabled
            Save-WarpProfile -Path $script:WarpFile -WarpData $wd
            $script:notifyIcon.ShowBalloonTip(1500, "Mihomo Core", "Hot-reloading network maps...", [System.Windows.Forms.ToolTipIcon]::Info)
            Rebuild-And-Restart
            Rebuild-Menu
        })
        [void]$script:contextMenu.Items.Add($warpItem)
    }

    [void]$script:contextMenu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))

    $testItem      = New-Object System.Windows.Forms.ToolStripMenuItem
    $testItem.Text = "Verify Network Tunnel Integrity"
    $testItem.Add_Click({
        $script:notifyIcon.ShowBalloonTip(1500, "Diagnostic Engine", "Tracing live handshake loop...", [System.Windows.Forms.ToolTipIcon]::Info)
        if (Test-ProxyConnection -Port $script:Port) {
            $script:notifyIcon.ShowBalloonTip(4000, "Diagnostic Status", "Tunnel verification clear. Pipeline operational.", [System.Windows.Forms.ToolTipIcon]::Info)
        } else {
            $script:notifyIcon.ShowBalloonTip(4000, "Diagnostic Status", "Handshake timeout. Try switching provider tracks.", [System.Windows.Forms.ToolTipIcon]::Warning)
        }
    })
    [void]$script:contextMenu.Items.Add($testItem)

    $sourceTestItem      = New-Object System.Windows.Forms.ToolStripMenuItem
    $sourceTestItem.Text = "Diagnose Provider Sources"
    $sourceTestItem.Add_Click({
        $script:notifyIcon.ShowBalloonTip(1500, "Diagnostic Engine", "Pinging raw subscription endpoints...", [System.Windows.Forms.ToolTipIcon]::Info)
        $all = Get-Providers -Path $script:ProvidersFile
        $results = Test-ProviderSources -Providers $all
        $summary = ($results | ForEach-Object { "$($_.Name): $($_.Status) [$($_.Latency)]" }) -join "`n"
        [System.Windows.Forms.MessageBox]::Show($summary, "Provider Source Diagnostic", [System.Windows.Forms.MessageBoxButtons]::OK, [System.Windows.Forms.MessageBoxIcon]::Information) | Out-Null
    })
    [void]$script:contextMenu.Items.Add($sourceTestItem)

    $folderItem      = New-Object System.Windows.Forms.ToolStripMenuItem
    $folderItem.Text = "Open Core Directory"
    $folderItem.Add_Click({ Start-Process explorer.exe $script:TargetDir })
    [void]$script:contextMenu.Items.Add($folderItem)

    [void]$script:contextMenu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))

    $quitItem      = New-Object System.Windows.Forms.ToolStripMenuItem
    $quitItem.Text = "Exit Service Completely"
    $quitItem.Add_Click({
        Stop-Mihomo
        $script:notifyIcon.Visible = $false
        $script:notifyIcon.Dispose()
        [System.Windows.Forms.Application]::Exit()
    })
    [void]$script:contextMenu.Items.Add($quitItem)
}

Rebuild-Menu
Start-Mihomo
$script:notifyIcon.ShowBalloonTip(
    4000, "Anti-DPI Matrix Operational",
    "Listening on local loop socket port $script:Port. Right-click to manage.",
    [System.Windows.Forms.ToolTipIcon]::Info
)

[System.Windows.Forms.Application]::Run()
'@

Set-Content -Path $TrayFile -Value $TrayAppContent -Encoding UTF8

# ---------------------------------------------------------------------------
# Step 5: Interactive Terminal Provider Menu
# ---------------------------------------------------------------------------
. $CommonFile

# v1.2.2: drop the cached provider list from any previous install so the
# refreshed defaults actually take effect (Get-Providers reuses the file
# if it exists). Custom URLs added earlier via 'A' must be re-added.
Remove-Item -Path $ProvidersFile -Force -ErrorAction SilentlyContinue
Remove-Item -Path "$ProvidersDir\*" -Force -ErrorAction SilentlyContinue

# ---------------------------------------------------------------------------
# Cloudflare WARP registration (via wgcf). Optional: any failure here just
# leaves you on the free-node pools. An existing warp.json is reused so a
# reinstall does not burn a new registration.
# ---------------------------------------------------------------------------
function Install-Warp {
    param([switch]$ViaProxy)
    if (Test-Path $WarpFile) { return $true }

    $WarpDir = "$TargetDir\warp"
    $wgcf    = "$WarpDir\wgcf.exe"
    if (-not (Test-Path $WarpDir)) { New-Item -Path $WarpDir -ItemType Directory -Force | Out-Null }
    $savedHttps = $env:HTTPS_PROXY; $savedHttp = $env:HTTP_PROXY
    try {
        if (-not (Test-Path $wgcf)) {
            $rel = Invoke-GitHubApiWithRetry -Uri "https://api.github.com/repos/ViRb3/wgcf/releases/latest"
            $asset = $rel.assets | Where-Object { $_.name -like "*windows_amd64*.exe" } | Select-Object -First 1
            if (-not $asset) { throw "No wgcf Windows asset found." }
            Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $wgcf -UseBasicParsing -ErrorAction Stop
        }

        # wgcf honours HTTPS_PROXY, so the retry can go through the tunnel.
        if ($ViaProxy) {
            $env:HTTPS_PROXY = "http://127.0.0.1:$MixedPort"
            $env:HTTP_PROXY  = $env:HTTPS_PROXY
        }

        Push-Location $WarpDir
        try {
            if (-not (Test-Path "wgcf-account.toml")) { & $wgcf register --accept-tos 2>&1 | Out-Null }
            if (-not (Test-Path "wgcf-account.toml")) { throw "WARP account registration failed." }
            & $wgcf generate 2>&1 | Out-Null
            if (-not (Test-Path "wgcf-profile.conf")) { throw "WARP profile generation failed." }
        } finally { Pop-Location }

        $conf = Get-Content "$WarpDir\wgcf-profile.conf" -Raw
        $priv = [regex]::Match($conf, 'PrivateKey\s*=\s*(\S+)').Groups[1].Value
        $pub  = [regex]::Match($conf, 'PublicKey\s*=\s*(\S+)').Groups[1].Value
        $v4   = [regex]::Match($conf, 'Address\s*=\s*([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)').Groups[1].Value
        if (-not $priv -or -not $pub -or -not $v4) { throw "Could not parse wgcf-profile.conf." }

        # Best effort: 'reserved' bytes come from the account's client_id.
        $reserved = @()
        try {
            $acct = Get-Content "$WarpDir\wgcf-account.toml" -Raw
            $dev  = [regex]::Match($acct, "device_id\s*=\s*['""]([^'""]+)").Groups[1].Value
            $tok  = [regex]::Match($acct, "access_token\s*=\s*['""]([^'""]+)").Groups[1].Value
            $hdr  = @{ Authorization = "Bearer $tok"; "User-Agent" = "okhttp/3.12.1"; "CF-Client-Version" = "a-6.3-1922" }
            $args2 = @{ Uri = "https://api.cloudflareclient.com/v0a2158/reg/$dev"; Headers = $hdr; ErrorAction = "Stop" }
            if ($ViaProxy) { $args2["Proxy"] = "http://127.0.0.1:$MixedPort" }
            $info = Invoke-RestMethod @args2
            $b = [Convert]::FromBase64String($info.config.client_id)
            if ($b.Length -ge 3) { $reserved = @([int]$b[0], [int]$b[1], [int]$b[2]) }
        } catch { }

        Save-WarpProfile -Path $WarpFile -WarpData ([PSCustomObject]@{
            Enabled    = $true
            PrivateKey = $priv
            PublicKey  = $pub
            Ip         = $v4
            Reserved   = $reserved
        })
        return $true
    } catch {
        Write-Host "      [!] WARP setup skipped: $($_.Exception.Message)" -ForegroundColor Yellow
        return $false
    } finally {
        $env:HTTPS_PROXY = $savedHttps; $env:HTTP_PROXY = $savedHttp
    }
}

function Show-ProviderMenu {
    param([array]$Providers)

    $continue = $true
    while ($continue) {
        Clear-Host
        Write-Host "=========================================================" -ForegroundColor Green
        Write-Host "                SELECT YOUR PROXY SOURCE(S)               " -ForegroundColor Green
        Write-Host "=========================================================" -ForegroundColor Green
        Write-Host " NOTICE: Enabling multiple provider tracks gives you active" -ForegroundColor Gray
        Write-Host " failover redundancy if a specific network path falls down." -ForegroundColor Gray
        Write-Host " Keep the enabled set small: huge pools slow everything.`n" -ForegroundColor Gray

        for ($i = 0; $i -lt $Providers.Count; $i++) {
            $mark = if ($Providers[$i].Enabled) { "[X]" } else { "[ ]" }
            Write-Host (" {0}. {1}  ->  {2}" -f ($i + 1), $mark, $Providers[$i].Name) -ForegroundColor Cyan
            Write-Host ("      URL:  $($Providers[$i].Url)") -ForegroundColor DarkGray
            if ($Providers[$i].Desc) { Write-Host ("      INFO: $($Providers[$i].Desc)`n") -ForegroundColor Gray }
        }

        Write-Host "  A. Add a custom subscription URL"
        Write-Host "  T. Test all sources now (diagnostic)"
        Write-Host "  D. Done - save configuration and deploy to background`n"

        $choice = Read-Host "Select index key to toggle, A to add, T to test, or D to deploy"

        switch -Regex ($choice) {
            '^\d+$' {
                $idx = [int]$choice - 1
                if ($idx -ge 0 -and $idx -lt $Providers.Count) {
                    $Providers[$idx].Enabled = -not $Providers[$idx].Enabled
                }
            }
            '^[Aa]$' {
                $name = Read-Host "Name descriptor for this source"
                $url  = Read-Host "Subscription URL destination endpoint"
                if ($name -and $url -match '^https?://') {
                    $Providers += [PSCustomObject]@{ Name = $name; Url = $url; Enabled = $true; Desc = "Custom user-provided node track." }
                }
            }
            '^[Tt]$' {
                Write-Host "`n[*] Testing raw subscription endpoints (bypassing proxy)..." -ForegroundColor Yellow
                $results = Test-ProviderSources -Providers $Providers
                foreach ($r in $results) {
                    $color = if ($r.Status -like "OK*") { "Green" } else { "Red" }
                    Write-Host ("  {0,-22} {1,-22} {2}" -f $r.Name, $r.Status, $r.Latency) -ForegroundColor $color
                }
                Write-Host "`nPress Enter to continue..." -ForegroundColor DarkGray
                Read-Host
            }
            '^[Dd]$' { $continue = $false }
        }
    }
    return $Providers
}

Write-Host "[5/6] Initializing configuration engine..." -ForegroundColor Cyan
Start-Sleep -Milliseconds 600
$providers = Get-Providers -Path $ProvidersFile
$providers = Show-ProviderMenu -Providers $providers
Save-Providers -Path $ProvidersFile -Providers $providers

Write-Host "`n[5b/6] Registering Cloudflare WARP outbound (optional)..." -ForegroundColor Cyan
if (Install-Warp) { Write-Host "[OK] WARP profile ready." -ForegroundColor Green }
else { Write-Host "      Will retry through the tunnel after launch." -ForegroundColor DarkGray }
Start-Sleep -Seconds 2

Build-Config -Providers $providers -ConfigPath $ConfigFile -Port $MixedPort -WarpPath $WarpFile

# ---------------------------------------------------------------------------
# Step 6: Startup automation linking + launch execution
# ---------------------------------------------------------------------------
Clear-Host
Write-Host "[6/6] Linking background tray to system boot processes..." -ForegroundColor Cyan

$VbsPayload = @"
Set WshShell = CreateObject("WScript.Shell")
WshShell.CurrentDirectory = "$TargetDir"
WshShell.Run "powershell.exe -NoProfile -ExecutionPolicy Bypass -File ""$TrayFile""", 0, False
"@

try {
    Set-Content -Path $VbsScript -Value $VbsPayload -Encoding Ascii -ErrorAction Stop
    Start-Process wscript.exe -ArgumentList "`"$VbsScript`""
} catch { }

Start-Sleep -Seconds 3

if (-not (Test-Path $WarpFile)) {
    Write-Host "[*] WARP direct registration failed; retrying through the tunnel (can take ~30s)..." -ForegroundColor Yellow
    Start-Sleep -Seconds 20
    if (Install-Warp -ViaProxy) {
        Build-Config -Providers $providers -ConfigPath $ConfigFile -Port $MixedPort -WarpPath $WarpFile
        # The tray watchdog relaunches the core with the new config within ~10s.
        Stop-Process -Name "mihomo" -Force -ErrorAction SilentlyContinue
        Start-Sleep -Seconds 12
    }
}

# ---------------------------------------------------------------------------
# FINAL OUTPUT: Configuration & Setup Guide
# ---------------------------------------------------------------------------
Clear-Host
Write-Host "=========================================================" -ForegroundColor Green
Write-Host "  SUCCESS: SECURE ANTI-DPI TUNNEL FULLY DEPLOYED!        " -ForegroundColor Green
Write-Host "=========================================================" -ForegroundColor Green
Write-Host " Your background proxy core is now running silently."
Write-Host " Check your System Tray (bottom right) for the Internet Globe icon."
Write-Host " Right-click it at any time to open the Web Dashboard and manage servers."
if (Test-Path $WarpFile) {
    Write-Host " Cloudflare WARP: ENABLED (Smart-Exit prefers it, falls back to free nodes)." -ForegroundColor Green
} else {
    Write-Host " Cloudflare WARP: not set up (free-node pools only)." -ForegroundColor Yellow
}

Write-Host "`n=========================================================" -ForegroundColor Cyan
Write-Host "   BROWSER PROXY SETUP GUIDE (ZeroOmega / SwitchyOmega)  " -ForegroundColor Cyan
Write-Host "=========================================================" -ForegroundColor Cyan
Write-Host " 1. Install 'ZeroOmega' from your browser extension store."
Write-Host " 2. Open extension Options -> Click 'New Profile'."
Write-Host " 3. Name it 'Mihomo Core' and select type 'Proxy Profile'."
Write-Host " 4. Set Protocol to 'SOCKS5'."
Write-Host "    Set Server to '127.0.0.1'."
Write-Host "    Set Port to '$MixedPort'."
Write-Host " 5. Go to the 'Auto Switch' profile tab on the left menu."
Write-Host " 6. Add a condition -> Set Condition Type to 'Wildcard'."
Write-Host "    Set Condition Details to '*.blocked-site.com'."
Write-Host "    Set Profile to 'Mihomo Core'."
Write-Host " 7. Click 'Apply Options' to save your rules."
Write-Host " 8. Click the extension icon in your browser and select 'Auto Switch'."
Write-Host "---------------------------------------------------------"

Write-Host "`nPress Enter to close this window..." -ForegroundColor DarkGray
Read-Host
