# Windows viewer end to end, on a CI runner or by hand: install.ps1 -Role view (mpv from winget, the
# firewall rule), a real sender (test pattern) streaming into it over SRT on this machine, then the
# layouts, overlay opacity on another app's window, screenshots to the clipboard and uninstall.
#
#   $env:PERISCOPE_DOWNLOAD_BASE = "http://127.0.0.1:8765"   # dist/ served over HTTP
#   powershell -NoProfile -ExecutionPolicy Bypass -File tests\windows-viewer.ps1
# Needs ffmpeg with SRT on PATH (for the sender). Compatible with Windows PowerShell 5.1.
$ErrorActionPreference = "Stop"
$fails = 0
function Ok([string]$m) { Write-Host "ok   $m" -ForegroundColor Green }
function Bad([string]$m) { Write-Host "FAIL $m" -ForegroundColor Red; $script:fails++ }
function Check([bool]$cond, [string]$m) { if ($cond) { Ok $m } else { Bad $m } }

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class W {
    [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern IntPtr FindWindow(string c, string t);
    // By title only. (From PowerShell, $null passed as a string arrives as "", which matches no class.)
    public static IntPtr Find(string title) { return FindWindow(null, title); }
    [DllImport("user32.dll")] public static extern IntPtr GetWindowLongPtr(IntPtr h, int i);
    [DllImport("user32.dll")] public static extern bool GetLayeredWindowAttributes(IntPtr h, out uint key, out byte a, out uint f);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h, uint cmd);
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
    [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint f);
    public static string Rect(IntPtr h) { RECT r; GetWindowRect(h, out r); return (r.Right - r.Left) + "x" + (r.Bottom - r.Top) + "+" + r.Left + "+" + r.Top; }
    public static bool Layered(IntPtr h) { return ((long)GetWindowLongPtr(h, -20) & 0x80000) != 0; }
    public static int Alpha(IntPtr h) { uint k, f; byte a; return GetLayeredWindowAttributes(h, out k, out a, out f) ? a : -1; }
    // Whether a is above b in the z-order.
    public static bool Above(IntPtr a, IntPtr b) { for (IntPtr x = GetWindow(a, 2); x != IntPtr.Zero; x = GetWindow(x, 2)) if (x == b) return true; return false; }
}
"@
Add-Type -AssemblyName System.Windows.Forms, System.Drawing

function Wait-Until([scriptblock]$cond, [int]$seconds) {
    for ($i = 0; $i -lt $seconds * 4; $i++) { if (& $cond) { return $true }; Start-Sleep -Milliseconds 250 }
    return $false
}
# Native commands write errors to stderr; under "Stop", Windows PowerShell 5.1 would throw on them.
function P { $ErrorActionPreference = "Continue"; $out = & $script:exe @args 2>&1 | Out-String; $out.Trim() }

# --- install -------------------------------------------------------------------------
& "$PSScriptRoot\..\install\install.ps1" -Role view
$exe = "$env:LOCALAPPDATA\periscope\bin\periscope.exe"
$status = P status
Write-Host $status
Check ($status -match "viewer : running") "the installer started the viewer"
$mpv = P config get view.mpv
Check (Test-Path $mpv) "view.mpv points at mpv ($mpv)"
Check ((& $mpv --list-protocols 2>&1 | Out-String) -match "srt://") "mpv has SRT"
$rule = Get-NetFirewallRule -DisplayName "Periscope viewer" -ErrorAction SilentlyContinue
Check ($null -ne $rule) "firewall rule 'Periscope viewer' exists"
if ($rule) {
    $addr = ($rule | Get-NetFirewallAddressFilter).RemoteAddress
    $port = ($rule | Get-NetFirewallPortFilter).LocalPort
    Check (($addr -contains "LocalSubnet") -and ($port -eq (P config get port))) "the rule is for the local subnet and the periscope port ($addr, UDP $port)"
}
$menu = Join-Path ([Environment]::GetFolderPath("Programs")) "Periscope"
foreach ($n in "Periscope - Start or stop viewer", "Periscope - Menu", "Periscope - Status", "Periscope - Uninstall") {
    Check (Test-Path (Join-Path $menu "$n.lnk")) "Start menu: $n"
}

# --- stream --------------------------------------------------------------------------
P config set send.target_host 127.0.0.1 | Out-Null
P config set send.capture test | Out-Null
P send --detach | Out-Host
$receiving = Wait-Until { (P status) -match "receiving 2560x1440" } 40
Write-Host (P status)
Check $receiving "the viewer receives the sender's 2560x1440 test pattern"
if (-not $receiving) { Get-Content "$env:LOCALAPPDATA\periscope\mpv.log" -Tail 20 -ErrorAction SilentlyContinue; Get-Content "$env:LOCALAPPDATA\periscope\viewer.log" -Tail 20 }

$screens = P screens
Write-Host $screens
$m = [regex]::Match($screens, "0: \S+ (\d+)x(\d+)\+(-?\d+)\+(-?\d+)")
$monW, $monH, $monX, $monY = [int]$m.Groups[1].Value, [int]$m.Groups[2].Value, [int]$m.Groups[3].Value, [int]$m.Groups[4].Value
Check $m.Success "periscope screens lists monitor 0 ($monW x $monH)"

$feed = [W]::Find("PERISCOPE-VIEW")
Check ($feed -ne [IntPtr]::Zero) "the feed window exists"

# --- layouts -------------------------------------------------------------------------
function Feed-Rect { [W]::Rect($script:feed) }
P mode full | Out-Host
Check (Wait-Until { (Feed-Rect) -eq "${monW}x${monH}+${monX}+${monY}" } 5) "full: the feed covers monitor 0 ($(Feed-Rect))"

P mode split-left | Out-Host
$half = [math]::Floor($monW * 0.6)   # view.split_ratio
Check (Wait-Until { (Feed-Rect) -eq "${half}x${monH}+${monX}+${monY}" } 5) "split-left: the left 60% ($(Feed-Rect))"

P mode pip | Out-Host
$pw = [math]::Floor($monW * 0.25); $ph = [math]::Floor($pw / (2560 / 1440))   # view.pip_size, video aspect
$px = $monX + $monW - 32 - $pw; $py = $monY + $monH - 32 - $ph
Check (Wait-Until { (Feed-Rect) -eq "${pw}x${ph}+${px}+${py}" } 5) "pip: ${pw}x${ph} bottom-right ($(Feed-Rect))"
Check ((([long][W]::GetWindowLongPtr($feed, -20)) -band 0x8) -ne 0) "pip: the feed stays on top"

# --- overlay opacity on another app's window ---------------------------------------
$form = Start-Process -FilePath powershell -PassThru -ArgumentList @("-NoProfile", "-Command",
    "Add-Type -AssemblyName System.Windows.Forms; `$f = New-Object Windows.Forms.Form; `$f.Text = 'PERISCOPE-TESTWIN'; " +
    "`$f.StartPosition = 'Manual'; `$f.Left = $($monX + 100); `$f.Top = $($monY + 100); `$f.Width = 400; `$f.Height = 300; [void]`$f.ShowDialog()")
Check (Wait-Until { [W]::Find("PERISCOPE-TESTWIN") -ne [IntPtr]::Zero } 15) "a test window opened"
$win = [W]::Find("PERISCOPE-TESTWIN")

P mode overlay | Out-Host
Check (Wait-Until { (Feed-Rect) -eq "${monW}x${monH}+${monX}+${monY}" } 5) "overlay: the feed covers monitor 0 ($(Feed-Rect))"
$out = P opacity 0.5
Write-Host $out
Check (Wait-Until { [W]::Layered($win) -and [W]::Alpha($win) -eq 128 } 5) "opacity 0.5: the test window is faded (alpha $([W]::Alpha($win)))"
Check ([W]::Above($win, $feed)) "overlay: the feed is behind the test window"
# A click on the feed (here: making it the foreground window) must not bring it in front for long.
[void][W]::SetForegroundWindow($feed)
[void][W]::SetWindowPos($feed, [IntPtr]::Zero, 0, 0, 0, 0, 0x0001 -bor 0x0002 -bor 0x0010)
Check (Wait-Until { [W]::Above($win, $feed) } 4) "overlay: a raised feed goes back behind the windows"
$out = P peek
Write-Host $out
Check (Wait-Until { [W]::Alpha($win) -eq [int][math]::Round(255 * 0.12) } 5) "peek: the test window at the peek opacity (alpha $([W]::Alpha($win)))"
P peek | Out-Null
Check (Wait-Until { [W]::Alpha($win) -eq 128 } 5) "peek again: back to 0.5"
Write-Host (P windows)

# --- screenshots ---------------------------------------------------------------------
$shot = P shot --path
Check (Test-Path $shot) "shot --path saved $shot"
if (Test-Path $shot) {
    $img = [System.Drawing.Image]::FromFile($shot)
    Check (($img.Width -eq 2560) -and ($img.Height -eq 1440)) "the screenshot is at source resolution ($($img.Width)x$($img.Height))"
    $img.Dispose()
}
Check ([Windows.Forms.Clipboard]::GetText() -eq $shot) "shot --path: the path is on the clipboard"
P shot | Out-Host
Check ([Windows.Forms.Clipboard]::ContainsImage()) "shot: an image is on the clipboard"
$fmts = [Windows.Forms.Clipboard]::GetDataObject().GetFormats()
Check ($fmts -contains "PNG") "shot: also as PNG ($($fmts -join ', '))"
$clip = [Windows.Forms.Clipboard]::GetImage()
if ($clip) { Check (($clip.Width -eq 2560) -and ($clip.Height -eq 1440)) "the clipboard image is full resolution ($($clip.Width)x$($clip.Height))" }
# The runner is slow at 2560x1440: if the stream dropped for a moment, wait for it to come back.
if (-not (Wait-Until { (P status) -match "receiving" } 20)) { Write-Host (P status); Get-Content "$env:LOCALAPPDATA\periscope\viewer.log" -Tail 10 }
$region = P shot "--region=640x360+$($monX)+$($monY)" --path
if (Test-Path $region) {
    $img = [System.Drawing.Image]::FromFile($region)
    Write-Host "region shot: $($img.Width)x$($img.Height)"
    Check (($img.Width -gt 0) -and ($img.Width -lt 2560)) "shot --region crops ($($img.Width)x$($img.Height))"
    $img.Dispose()
} else { Bad "shot --region: $region" }

# --- stop: windows back to solid -------------------------------------------------------
P send stop | Out-Host
$out = P stop
Write-Host $out
Check (-not [W]::Layered($win)) "stop: the test window is solid again (not layered)"
Check ((P status) -match "viewer : stopped") "stop: the viewer is stopped"
Get-Process -Id $form.Id -ErrorAction SilentlyContinue | Stop-Process
Check (-not (Get-CimInstance Win32_Process -Filter "Name = 'mpv.exe'")) "no mpv left after stop"

# A viewer that is killed leaves faded windows; `stop` restores them without it.
P view | Out-Host
$form = Start-Process -FilePath powershell -PassThru -ArgumentList @("-NoProfile", "-Command",
    "Add-Type -AssemblyName System.Windows.Forms; `$f = New-Object Windows.Forms.Form; `$f.Text = 'PERISCOPE-TESTWIN'; " +
    "`$f.StartPosition = 'Manual'; `$f.Left = $($monX + 100); `$f.Top = $($monY + 100); [void]`$f.ShowDialog()")
[void](Wait-Until { [W]::Find("PERISCOPE-TESTWIN") -ne [IntPtr]::Zero } 15)
$win = [W]::Find("PERISCOPE-TESTWIN")
P opacity 0.5 | Out-Null
[void](Wait-Until { [W]::Layered($win) } 5)
$pidOut = Get-CimInstance Win32_Process -Filter "Name = 'periscope.exe'" | Where-Object { $_.CommandLine -like "*view --foreground*" }
$pidOut | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
Start-Sleep -Seconds 1
Check ([W]::Layered($win)) "a killed viewer leaves the window faded (setup)"
Write-Host (P stop)
Check (-not [W]::Layered($win)) "stop without a viewer: the window is solid again"
Check (-not (Get-CimInstance Win32_Process -Filter "Name = 'mpv.exe'")) "a killed viewer takes mpv with it"
Get-Process -Id $form.Id -ErrorAction SilentlyContinue | Stop-Process

# --- uninstall ---------------------------------------------------------------------
P uninstall --yes | Out-Host
[void](Wait-Until { -not (Test-Path "$env:LOCALAPPDATA\periscope") } 30)
Check (-not (Test-Path "$env:LOCALAPPDATA\periscope")) "uninstall removed the program"
Check (-not (Test-Path $menu)) "uninstall removed the Start menu folder"
Remove-NetFirewallRule -DisplayName "Periscope viewer" -ErrorAction SilentlyContinue

if ($fails) { Write-Host "$fails FAILED" -ForegroundColor Red; exit 1 }
Write-Host "ALL PASSED" -ForegroundColor Green
exit 0
