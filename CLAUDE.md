# Periscope: project context

Screen streaming from a Windows host to a Linux viewer. The viewer adds layout modes,
overlay opacity control for local windows, and full-resolution frame capture to the clipboard.
Status: GNOME Wayland viewer window control e2e-tested on GNOME 50 headless and used on hardware;
v0.3 Go binary (`periscope`) hardware-tested Windows 11 → Ubuntu/GNOME (X11, two monitors); the
Windows viewer (v0.4, tests/windows-viewer.ps1 on the CI runner) awaits a hardware test;
the v0.2 scripts below are legacy (docs/v0.2-scripts.md). README.md is for end users; contributor
docs live in docs/ (hardware-test.md, adr/). Releases: add a CHANGELOG.md section, tag vX.Y.Z on main,
then `just release vX.Y.Z` (notes = that section). Roadmap and progress: docs/roadmap.md (tick items in
the commit that completes them).

## Architecture

```
windows/ (sender, PowerShell + ffmpeg)            linux/ (viewer, bash + mpv)
ddagrab (DXGI Desktop Duplication)                mpv  srt://0.0.0.0:PORT?mode=listener
 → hwdownload → bgra → [scale] → yuv444p          ├ JSON IPC socket ($XDG_RUNTIME_DIR/periscope/mpv.sock)
 → libx264 ultrafast/zerolatency CRF 18           ├ wmctrl/xprop for layout + _NET_WM_WINDOW_OPACITY
 → MPEG-TS → SRT caller (AES-128, passphrase) ──▶ └ screenshot-to-file … video → PNG → xclip/wl-copy
```

- **Transport:** SRT over UDP (default port 9000). Windows is the *caller* and Linux the *listener*,
  so start order doesn't matter: the sender retries with exponential backoff (2→15 s) and mpv
  re-listens via `--loop-playlist=inf`. A wrapper loop restarts mpv if it dies.
- **Codec:** H.264 4:4:4 by default, for legible colored text in captured frames. Hardware encoders
  (nvenc/qsv/amf) are selectable. qsv/amf force nv12 (4:2:0).
- **Latency:** ~100–200 ms on LAN. The knobs are `LatencyMs`/`LATENCY_MS` (SRT buffer, must match
  on both sides), mpv `--profile=low-latency --untimed --no-cache`, and `fflags=+nobuffer`.
- **Frame capture:** `screenshot-to-file <path> video` captures the decoded frame at source
  resolution, independent of window size. `latest.png` is a symlink to the newest capture.

## Layout

```
windows/
  periscope.config.ps1     hashtable $Config (TargetHost, Port, Passphrase, Monitor, Fps, Encoder,
                           Quality, Chroma444, MaxWidth, LatencyMs, Capture, FfmpegPath)
  sender.ps1               single-instance (named mutex), builds ffmpeg args, run/retry loop,
                           logs + rotation in %LOCALAPPDATA%\periscope\
  start.cmd                launches sender via `conhost --headless` (Win10 21H2+/Win11)
  stop.ps1 / status.ps1    stop via stop-file + kill ffmpeg matched by `service_name=periscope`
  install.ps1              one-command install (irm | scriptblock): downloads the repo zip, copies to
                           %LOCALAPPDATA%\periscope\app, sets TargetHost/Port/Passphrase, winget ffmpeg,
                           autostart + start. Keeps an existing config.
  install-autostart.ps1    per-user scheduled task at logon (Limited run level)
linux/
  d1                       single bash CLI: view|mode|peek|opacity|shot|status|stop|test|pair|menu|bind-gnome
                           menu: full-screen terminal menu (MENU_ITEMS), runs "$0 <args>" per pick
                           internal subcommands: _viewer-loop, _watch (xprop -spy on _NET_CLIENT_LIST)
  install.sh               deps (apt/dnf/pacman), installs to ~/.local/bin, generates config, firewall,
                           prints `d1 pair`, starts the viewer. Piped from curl it downloads the repo
                           tarball first (PERISCOPE_REF). Questions read /dev/tty, not stdin.
  config.example           sourced bash config → ~/.config/periscope/config (chmod 600)
  kitty-periscope.conf     background-only transparency for terminals
tests/
  e2e-xvfb.sh              full viewer test on Xvfb + openbox with an ffmpeg-simulated sender
README.md                  user-facing install/test guide for both machines
justfile                   lint | e2e | check
```

Go binary (v0.3, ADR docs/adr/0001; replaces the scripts once released and tested on Windows):
```
cmd/periscope/          CLI: every command returns (string, error) so `menu` reuses them
internal/config         JSON config (os.UserConfigDir()/periscope/config.json or $PERISCOPE_CONFIG), Validate*, Get/Set
internal/ffargs         sender ffmpeg args; golden test pins parity with windows/sender.ps1 Build-Args.
                        x11grab captures one monitor (Region from x11.MonitorAt(send.monitor), computed once
                        at sender start); refuses XDG_SESSION_TYPE=wayland
internal/sender|viewer  role daemons: supervise ffmpeg/mpv, serve the control socket (send.sock / view.sock)
                        viewer/layout.go: modes, feed monitor (`screen`), opacity only for windows centered
                        on the feed's monitor, reconciled every 1 s and on _NET_CLIENT_LIST changes.
                        Desktop/panels are skipped by _NET_WM_WINDOW_TYPE, never by desktop -1: GNOME puts
                        every window on a non-primary monitor on all desktops. `periscope windows` explains.
                        Idle cost matters (it runs all day): one wmctrl per second, the feed found by title
                        in that list, monitors cached 10 s. Measure before/after when touching it.
internal/control        one JSON request/response per connection over AF_UNIX (also on Windows 10+)
internal/supervise      restart with backoff; proc ties children to us (Pdeathsig / kill-on-close job object)
internal/mpv | x11      mpv args + JSON IPC client (request_id) | wmctrl/xprop/xrandr/xdotool wrappers
internal/desk           the window-system seam the viewer uses: desk_unix → x11, or gnome on GNOME Wayland (picked
                        once per process, desk.Backend()); desk_windows → user32 (EnumWindows,
                        EnumDisplayMonitors sorted by DISPLAYn, opacity = WS_EX_LAYERED + a "periscope.faded" window
                        prop holding what to restore, so `stop` works after a crash; "below" = WS_EX_NOACTIVATE + z-order
                        just above Progman/WorkerW, re-asserted by reconcile via KeepBelow; Locked = elevated/Store apps).
                        select_* = region picker (slop / native dimmed overlay). Process is per-monitor DPI aware v2.
                        mpv IPC on Windows: random named pipe (mpv.IPCPath/Dial, overlapped handle so deadlines work)
viewer/geometry.go      pure geometry: pipRect (corner, size, video aspect), sourceRegion (screen rect → source
                        pixels via mpv osd-dimensions bars); region.go crops the PNG (stdlib image/png)
                        mpv runs with WAYLAND_DISPLAY=<nonexistent> in X11 mode (WSLg has both displays);
                        in gnome mode it stays a Wayland client, with --keepaspect-window=no (else it shrinks split/pip)
internal/gnome          GNOME Wayland backend (ADR 0002): periscope's Shell extension (extension/, embedded, GNOME
                        45-50) exports com.github.crl_sdn_vpz.Periscope on gnome-shell's connection with the desk
                        primitives (Windows/Monitors JSON, SetOpacity, SetState, MoveResize, WindowsChanged); Go
                        calls it with `busctl --user --json`, watches it with `gdbus monitor`. Ids = mutter id mod 2^32.
                        "below" = set_type(DESKTOP) on GNOME 48+, else lower() + re-lower on 'raised' (GNOME 46 has
                        no set_type; CI runs 46); it also clears "above". MoveResize
                        fits the work area and re-places on size-changed (unfullscreen is async). desk_unix caches
                        the last window list for WindowInfo/HasOpacity/KeepBelow (no extra call per second).
                        `periscope extension install|remove|status`; new extension code loads only at next login.
                        Bump API in extension.js and gnome.go together on interface changes.
internal/menu           raw-terminal menu (x/term), pure key decoder; actions run in a goroutine so quit keys work
internal/clipboard      xclip/wl-copy with no pipes attached: they fork a server that would block Wait
install/install.sh|ps1  release-based installers (SHA256SUMS checked; PERISCOPE_DOWNLOAD_BASE for tests);
                        Windows: no logon autostart (owner: runs only when asked), Start menu shortcuts via
                        conhost --headless, no hotkey (Ctrl+Alt+Shift+P = Kaspersky keyboard). Linux view: app-grid
                        launchers. Restoring opacity sets 0xffffffff then removes it (mutter ignores bare deletes)
tests/e2e-go-xvfb.sh    Go e2e: real `periscope send` (capture=test) → `periscope view`
tests/e2e-gnome-wayland.sh  same on headless GNOME Shell (private dbus-run-session, keyfile gsettings, two
                        --virtual-monitor): extension install → login → every mode checked via the extension.
                        Unmount run/doc and run/gvfs (FUSE) if you start such shells by hand.
scripts/test-pair.sh    `just test-pair`: hardware test of a checkout (serves dist/ on the LAN, prints the Windows line)
cmd/periscope/uninstall*.go  `periscope uninstall [--yes] [--keep-config]`: shows the plan, asks, removes. Windows
                        deletes %LOCALAPPDATA%\periscope after exit (running exe) via a hidden cmd.exe; keeps
                        mpv/ffmpeg and the firewall rule. tests/installers.sh: install.sh → uninstall round trip
internal/ui             terminal styling (colors, logo, boxes, status dots); only on a TTY without NO_COLOR, so
                        pipes/tests get the plain text; cmd/periscope/style.go applies it per command
assets/                 icon.svg (source of truth) → `just icons` → icon-256.png, periscope.ico (shipped in dist/)
docs/img/               README visuals; `just screenshots` regenerates them from a real run on Xvfb
                        (src/remote-desktop.svg is the made-up sender screen; scripts/term2svg.py renders terminal output)
```
Dependencies: golang.org/x/sys and golang.org/x/term only (approved in ADR 0001). Ask before adding more.
Toolchain: go.mod pins a supported Go (`toolchain` line; 1.24 is EOL and had reachable stdlib CVEs);
`just vuln` (govulncheck) runs in CI. Security model and known limits: SECURITY.md — keep it true:
passphrase never in mpv argv (mpv-secret.conf, 0600) nor in logs/status (internal/redact), SRT with
enforced_encryption=1, state dir checked private, uninstall deletes only absolute `periscope` paths.
Keep `CGO_ENABLED=0` cross-compiles working (`just dist`).

## Runtime state (Linux)
`$XDG_RUNTIME_DIR/periscope/`: `mpv.sock`, `viewer.pid`, `watcher.pid`, `mode`, `opacity`,
`peek` (stores the pre-peek opacity), `stop` (flag), `input.conf`, `mpv.log`.

## Conventions
- Go: `GOTOOLCHAIN=local` breaks the build (go.mod needs 1.26); leave GOTOOLCHAIN at its default (auto).
- Bash: `set -euo pipefail`, must pass `shellcheck -S warning`. **Watch for SIGPIPE under pipefail.**
  `cmd | head` / `cmd | grep -q` can return 141 and kill the script. Use `|| true` or a here-string.
  This already caused one bug in install.sh.
- PowerShell: must stay compatible with **Windows PowerShell 5.1** (no `??`, ternary or `&&`).
  ffmpeg is launched with `Start-Process -ArgumentList <single string>`, so quote filter/URL args manually.
- mpv default key bindings are disabled (`--no-input-default-bindings`). Control is through IPC only.
- Window identity: mpv runs with a fixed title (`PERISCOPE-VIEW` in the binary, `PERISCOPE-D1` in d1).
- Tests that pgrep/pkill must anchor on the binary (`'^[^ ]*mpv .*srt://'`, `'^[^ ]*ffmpeg .*service_name=periscope'`):
  a bare `pkill -f PERISCOPE` also matches any shell whose command line quotes the pattern, including the
  one running the test.
- Keep the sender free of UI: no windows, tray icons or console output. Logs go to `%LOCALAPPDATA%\periscope`.

## Testing
```bash
just check                 # = lint (gofmt, go vet x3 OS, shellcheck) + go test + e2e (X11 + GNOME Wayland suites)
                           # e2e deps: xvfb openbox mpv ffmpeg socat wmctrl xdotool x11-utils x11-apps xfonts-base
                           #           gnome-shell jq zenity (the GNOME suite skips without gnome-shell)
```
CI covers Windows: PS 5.1 parse check of every .ps1, install/install.ps1 end to end, and the Go sender
streaming into an ffmpeg SRT listener. The v0.2 PowerShell sender itself still has no automated run. Verify them by hand with the foreground run
(`powershell -File sender.ps1`) and `status.ps1`. To sanity-check the generated ffmpeg args on
Linux, replace `ddagrab` with `testsrc2` and run the same filter/encoder chain.

## Platform notes
- X11: full feature set.
- X11 is gone from GNOME 49+ / Ubuntu 25.10+ (the developer machine is Ubuntu 26.04, GNOME 50, Wayland).
- GNOME Wayland: full viewer feature set through internal/gnome (monitor indices are mutter's,
  coordinates logical pixels) except interactive region selection (slop is X11). Sending: refused.
- Other Wayland desktops: streaming and capture only. Next path: a KWin script (KDE) behind desk.

## Backlog
- `d1 shot --region`: select a rectangle on screen, map it to video coordinates (account for
  letterboxing), and crop from the full-res frame.
- Lossless snapshot channel: on-demand PNG from the sender, instead of a decoded video frame.
- Capture-card input source (`/dev/video0` via v4l2) as an alternative to SRT.
- Multiple sources on separate ports, `d1 view --source <name>`.
- Wayland window control beyond GNOME; region selection on Wayland (see Platform notes).
