# Installs the periscope binary from GitHub Releases plus its engine (ffmpeg to send, mpv to view),
# writes the config, creates the Start menu shortcuts and starts the role once. Nothing starts by
# itself (no logon autostart): start and stop it from Start menu > Periscope.
#
# Send (`periscope pair` on the viewer prints this with your values filled in):
#   powershell -NoProfile -ExecutionPolicy Bypass -Command "& ([scriptblock]::Create((irm https://raw.githubusercontent.com/crl-sdn-vpz/periscope/main/install/install.ps1))) -Role send -TargetHost <ip> -Port 9000 -Passphrase '<passphrase>'"
# View:
#   powershell -NoProfile -ExecutionPolicy Bypass -Command "& ([scriptblock]::Create((irm https://raw.githubusercontent.com/crl-sdn-vpz/periscope/main/install/install.ps1))) -Role view"
#   The viewer asks once for administrator rights (UAC), to let the stream in through Windows
#   Firewall from your local network only. -NoFirewall skips that.
#
# Re-run it any time to update. The config is kept; only values you pass change.
# $env:PERISCOPE_DOWNLOAD_BASE replaces the release URL (used by tests).
# Compatible with Windows PowerShell 5.1 and PowerShell 7.
param(
    [string]$Role = "send",
    [string]$TargetHost,
    [int]$Port = 0,
    [string]$Passphrase,
    [string]$Version = "latest",
    [switch]$NoFirewall
)

$ErrorActionPreference = "Stop"
$repo  = "crl-sdn-vpz/periscope"
$asset = "periscope_windows_amd64.exe"
$bin   = Join-Path $env:LOCALAPPDATA "periscope\bin"
$exe   = Join-Path $bin "periscope.exe"
$task  = "PeriscopeSender"

function Write-Step([string]$msg) { Write-Host "==> " -ForegroundColor Cyan -NoNewline; Write-Host $msg }

Write-Host ""
Write-Host "   periscope installer" -ForegroundColor Cyan
Write-Host "   see another screen through your windows" -ForegroundColor DarkGray
Write-Host ""

if ($Role -ne "send" -and $Role -ne "view") { throw "-Role must be send or view" }

# --- 1. download and verify ----------------------------------------------------
$base = $env:PERISCOPE_DOWNLOAD_BASE
if (-not $base) {
    if ($Version -eq "latest") { $base = "https://github.com/$repo/releases/latest/download" }
    else { $base = "https://github.com/$repo/releases/download/$Version" }
}
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("periscope-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
Write-Step "Downloading $asset ($Version)"
Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset" -OutFile (Join-Path $tmp $asset)
Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile (Join-Path $tmp "SHA256SUMS")
$line = Get-Content (Join-Path $tmp "SHA256SUMS") | Where-Object { $_ -match "\s\*?$([regex]::Escape($asset))$" } | Select-Object -First 1
if (-not $line) { throw "SHA256SUMS has no entry for $asset" }
$want = ($line -split "\s+")[0].ToLower()
$got  = (Get-FileHash -Algorithm SHA256 -Path (Join-Path $tmp $asset)).Hash.ToLower()
if ($got -ne $want) { throw "Checksum mismatch for $asset (got $got, want $want)" }

# --- 2. install ----------------------------------------------------------------
# Earlier versions (v0.2 scripts, first v0.3 previews) started the sender at every logon through
# this task. The sender now runs only when asked, so the task goes away.
if (Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue) {
    Write-Step "Removing the logon autostart (scheduled task $task)"
    Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskName $task -Confirm:$false
}
# The v0.2 script sender (same task name) leaves its ffmpeg running unless stop.ps1 runs.
$oldStop = Join-Path $env:LOCALAPPDATA "periscope\app\stop.ps1"
if (Test-Path $oldStop) {
    Write-Step "Stopping the v0.2 script sender"
    & (Join-Path $env:SystemRoot "System32\WindowsPowerShell\v1.0\powershell.exe") -NoProfile -ExecutionPolicy Bypass -File $oldStop | Out-Null
}
if (Test-Path $exe) {
    # Windows PowerShell 5.1 turns a native command's redirected stderr into a terminating error under
    # "Stop", and "send stop" writes to stderr when no sender runs.
    $ErrorActionPreference = "Continue"
    & $exe send stop 2>&1 | Out-Null
    & $exe stop 2>&1 | Out-Null
    $ErrorActionPreference = "Stop"
}
New-Item -ItemType Directory -Force -Path $bin | Out-Null
Copy-Item -Force (Join-Path $tmp $asset) $exe
Unblock-File -Path $exe
# The icon for the Start menu shortcuts (the exe itself carries none), checked against SHA256SUMS like
# the program. Optional: without a matching entry the shortcuts use the exe's default icon.
$ico = Join-Path $bin "periscope.ico"
try {
    Invoke-WebRequest -UseBasicParsing -Uri "$base/periscope.ico" -OutFile $ico
    $icoLine = Get-Content (Join-Path $tmp "SHA256SUMS") | Where-Object { $_ -match "\s\*?periscope\.ico$" } | Select-Object -First 1
    if (-not $icoLine -or ((Get-FileHash -Algorithm SHA256 -Path $ico).Hash.ToLower() -ne ($icoLine -split "\s+")[0].ToLower())) {
        Remove-Item -Force $ico
        $ico = $exe
    }
} catch {
    $ico = $exe
}
Remove-Item -Recurse -Force $tmp
Write-Step ("Installed {0} to {1}" -f (& $exe version), $exe)

# --- 3. ffmpeg (send) or mpv (view) -------------------------------------------------
function Find-Mpv {
    $c = Get-Command mpv -ErrorAction SilentlyContinue
    if ($c) { return $c.Source }
    $links = Join-Path $env:LOCALAPPDATA "Microsoft\WinGet\Links\mpv.exe"
    if (Test-Path $links) { return $links }
    $pkg = Get-ChildItem -Path (Join-Path $env:LOCALAPPDATA "Microsoft\WinGet\Packages") -Filter mpv.exe -Recurse -ErrorAction SilentlyContinue |
           Where-Object { $_.FullName -like "*shinchiro.mpv*" } | Select-Object -First 1
    if ($pkg) { return $pkg.FullName }
    # Installed by an installer (what winget's shinchiro.mpv is now): it records where, in App Paths
    # or in its uninstall entry. PATH is only updated for new sessions.
    foreach ($root in "HKCU:", "HKLM:") {
        $app = Get-ItemProperty -Path "$root\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\mpv.exe" -ErrorAction SilentlyContinue
        if ($app -and $app."(default)" -and (Test-Path $app."(default)")) { return $app."(default)" }
    }
    $keys = "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*",
            "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*",
            "HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*"
    foreach ($e in (Get-ItemProperty -Path $keys -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -like "mpv*" })) {
        foreach ($dir in $e.InstallLocation, (Split-Path -Parent (($e.DisplayIcon -split ",")[0].Trim('"')))) {
            if ($dir -and (Test-Path (Join-Path $dir "mpv.exe"))) { return (Join-Path $dir "mpv.exe") }
        }
    }
    foreach ($p in (Join-Path $env:ProgramFiles "mpv\mpv.exe"), (Join-Path $env:LOCALAPPDATA "Programs\mpv\mpv.exe")) {
        if (Test-Path $p) { return $p }
    }
    return $null
}
$haveFfmpeg = ($Role -eq "view") -or (Get-Command ffmpeg -ErrorAction SilentlyContinue) -or
              (Test-Path (Join-Path $env:LOCALAPPDATA "Microsoft\WinGet\Links\ffmpeg.exe"))
$mpv = $null
if ($Role -eq "view") {
    $mpv = Find-Mpv
    if (-not $mpv) {
        if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
            throw "mpv not found and winget isn't available. Install mpv, then: periscope config set view.mpv <path-to-mpv.exe>"
        }
        Write-Step "Installing mpv (winget: shinchiro.mpv)"
        winget install --id shinchiro.mpv --exact --source winget --silent --accept-package-agreements --accept-source-agreements
        if ($LASTEXITCODE -ne 0) { throw "winget install shinchiro.mpv failed (exit $LASTEXITCODE)" }
        $mpv = Find-Mpv
        if (-not $mpv) {
            Get-ItemProperty -Path "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*", "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*" -ErrorAction SilentlyContinue |
                Where-Object { $_.DisplayName -like "*mpv*" } | Format-List DisplayName, InstallLocation, DisplayIcon, UninstallString | Out-Host
            throw "mpv was installed but can't be found; set it with: periscope config set view.mpv <path-to-mpv.exe>"
        }
    }
    if (-not ((& $mpv --list-protocols 2>&1 | Out-String) -match "srt://")) {
        Write-Warning "This mpv ($mpv) has no SRT support: install shinchiro.mpv (winget) or set view.mpv to one that has it."
    }
}
if (-not $haveFfmpeg) {
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
        throw "ffmpeg not found and winget isn't available. Install ffmpeg, then: periscope config set send.ffmpeg <path-to-ffmpeg.exe>"
    }
    Write-Step "Installing ffmpeg (winget: Gyan.FFmpeg)"
    winget install --id Gyan.FFmpeg --exact --source winget --silent --accept-package-agreements --accept-source-agreements
    if ($LASTEXITCODE -ne 0) { throw "winget install Gyan.FFmpeg failed (exit $LASTEXITCODE)" }
}

# --- 4. config -----------------------------------------------------------------
Write-Step "Config"
$initArgs = @("config", "init")
if ($TargetHost) { $initArgs += @("--target-host", $TargetHost) }
if ($Port -gt 0) { $initArgs += @("--port", "$Port") }
if ($Passphrase) { $initArgs += @("--passphrase", $Passphrase) }
& $exe @initArgs
if ($LASTEXITCODE -ne 0) { throw "periscope config init failed (exit $LASTEXITCODE)" }
if ($Role -eq "send" -and -not (& $exe config get send.target_host)) {
    throw "No target host yet. Run 'periscope pair' on the viewing device and paste the command it prints."
}
if ($Role -eq "view") {
    & $exe config set view.mpv $mpv | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "periscope config set view.mpv failed (exit $LASTEXITCODE)" }
    $port = & $exe config get port
    if ($NoFirewall) {
        Write-Step "Skipping the firewall rule (-NoFirewall): allow UDP $port for mpv yourself"
    } else {
        # One rule, for mpv only, for UDP on the periscope port, from the local subnet only (not from
        # everyone on, say, a cafe's Wi-Fi). Every network profile: home Wi-Fi is often "Public".
        Write-Step "Letting the stream in: Windows Firewall rule for mpv, UDP $port, local subnet (asks for administrator rights once)"
        $rule = "Remove-NetFirewallRule -DisplayName 'Periscope viewer' -ErrorAction SilentlyContinue; " +
                "New-NetFirewallRule -DisplayName 'Periscope viewer' -Direction Inbound -Action Allow -Protocol UDP " +
                "-LocalPort $port -RemoteAddress LocalSubnet -Profile Any -Program '$($mpv -replace "'", "''")' | Out-Null"
        $ps = Join-Path $env:SystemRoot "System32\WindowsPowerShell\v1.0\powershell.exe"
        try {
            $p = Start-Process -FilePath $ps -Verb RunAs -Wait -PassThru -WindowStyle Hidden `
                 -ArgumentList @("-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", $rule)
            if ($p.ExitCode -ne 0) { throw "exit $($p.ExitCode)" }
        } catch {
            Write-Warning "No firewall rule ($_). Windows may block the stream: allow mpv when it asks, or re-run the installer."
        }
    }
}

# --- 5. Start Menu shortcuts + PATH ---------------------------------------------
# The shortcuts run periscope through conhost --headless: no window, no taskbar entry, no PowerShell.
# No hotkey: common ones collide with other software (Ctrl+Alt+Shift+P opens Kaspersky's keyboard).
# Each shortcut is deleted before it is written: CreateShortcut on an existing file keeps its old
# settings, such as the hotkey older installs set. The other role's shortcuts stay (both roles can be
# installed on one computer).
Write-Step "Creating Start menu shortcuts (folder Periscope)"
$menuDir = Join-Path ([Environment]::GetFolderPath("Programs")) "Periscope"
New-Item -ItemType Directory -Force -Path $menuDir | Out-Null
$conhost = Join-Path $env:SystemRoot "System32\conhost.exe"
$wsh = New-Object -ComObject WScript.Shell
if ($Role -eq "send") {
    $shortcuts = @(
        @{ Name = "Periscope - Start or stop sender"; Target = $conhost; Args = "--headless `"$exe`" send toggle" },
        @{ Name = "Periscope - Start sender"; Target = $conhost; Args = "--headless `"$exe`" send start" },
        @{ Name = "Periscope - Stop sender"; Target = $conhost; Args = "--headless `"$exe`" send stop" },
        @{ Name = "Periscope - Status"; Target = $exe; Args = "status --pause" }
    )
} else {
    $shortcuts = @(
        @{ Name = "Periscope - Start or stop viewer"; Target = $conhost; Args = "--headless `"$exe`" toggle" },
        @{ Name = "Periscope - Menu"; Target = $exe; Args = "menu" },
        @{ Name = "Periscope - Status"; Target = $exe; Args = "status --pause" }
    )
}
$shortcuts += @{ Name = "Periscope - Uninstall"; Target = $exe; Args = "uninstall --pause" }
foreach ($sc in $shortcuts) {
    $path = Join-Path $menuDir ($sc.Name + ".lnk")
    if (Test-Path $path) { Remove-Item -Force $path }
    $lnk = $wsh.CreateShortcut($path)
    $lnk.TargetPath = $sc.Target
    $lnk.Arguments = $sc.Args
    $lnk.WorkingDirectory = $bin
    $lnk.IconLocation = "$ico,0"
    $lnk.Save()
}

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not $userPath) { $userPath = "" }
if (($userPath -split ";") -notcontains $bin) {
    [Environment]::SetEnvironmentVariable("Path", (($userPath.TrimEnd(";") + ";" + $bin).TrimStart(";")), "User")
    Write-Step "Added $bin to your PATH (takes effect in new terminals)"
}

# --- 6. start once ---------------------------------------------------------------
if ($Role -eq "view") {
    Write-Step "Starting the viewer (this time only; afterwards use Start menu > Periscope)"
    & $exe view
    if ($LASTEXITCODE -ne 0) { throw "the viewer did not start (see: periscope logs)" }
    Write-Host ""
    & $exe pair
    Write-Host ""
    Write-Host "Done." -ForegroundColor Green -NoNewline
    Write-Host " The viewer runs until you stop it, and does NOT start by itself after a restart."
    Write-Host "Start menu > Periscope: Start or stop viewer, Menu (layouts, opacity, screenshots), Status."
    Write-Host "Logs: $env:LOCALAPPDATA\periscope"
} else {
    # Same command as the "Start sender" shortcut, so the install proves the shortcut path works.
    Write-Step "Starting the sender (this time only; afterwards use Start menu > Periscope)"
    Start-Process -FilePath $conhost -ArgumentList "--headless `"$exe`" send start"
    Start-Sleep -Seconds 5
    & $exe send status
    Write-Host ""
    Write-Host "Done." -ForegroundColor Green -NoNewline
    Write-Host " You can close this window. The sender runs hidden until you stop it, and does NOT"
    Write-Host "start by itself after a restart. Start menu > Periscope: Start or stop, Start, Stop, Status."
    Write-Host "Logs: $env:LOCALAPPDATA\periscope"
}
