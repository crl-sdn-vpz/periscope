<!-- For contributors: how to test a change on real hardware (Windows -> Linux, Linux -> Windows) before it is released. -->
# Hardware test of a checkout (no release needed)

> `just test-pair` serves the build over plain HTTP on your LAN, unauthenticated: someone on the same
> network could swap the download. Use it only on a network you trust.

The Linux viewer builds the release files from a checkout and serves them on your LAN. Both
machines then install through the same installers a release uses. Any v0.2 viewer or sender
is stopped and replaced automatically.

**You need:** both machines on the same network; Linux in an X11 session or GNOME on Wayland; Windows
10 21H2+ or 11 with winget (it installs ffmpeg if missing). On GNOME Wayland the installer adds
periscope's GNOME Shell extension: the first time, log out and back in, then `periscope stop` and
`periscope view` (`periscope extension status` should say `running   : yes`).

**1. Linux viewer:** install the build tools once, then start the test:
```bash
sudo snap install go --classic          # Go 1.26+ (Ubuntu's apt Go is too old)
sudo apt install -y git just curl python3
git clone https://github.com/crl-sdn-vpz/periscope && cd periscope
just test-pair
```
It installs and starts the viewer (the screen goes black: that's the empty feed), then prints one
line like this, with your IP and passphrase filled in:
```powershell
$env:PERISCOPE_DOWNLOAD_BASE='http://192.168.1.50:8000'; & ([scriptblock]::Create((irm http://192.168.1.50:8000/install.ps1))) -Role send -TargetHost 192.168.1.50 -Port 9000 -Passphrase '...'
```
Leave that terminal open.

**2. Windows sender:** open **PowerShell** (normal user, not "Run as administrator") and paste the
line. Expected output: `Downloading`, `Installed`, `Installing ffmpeg` (first time only),
`Config`, `Creating Start menu shortcuts`, `Starting the sender`, then `sender : connecting ...` or
`sender : streaming ...`, and `Done.` Within about 10 s the Linux screen shows the Windows desktop.
You can close PowerShell now: the sender runs hidden and never needs a terminal. It does not start
by itself after a restart; see [the README](../README.md#on-the-computer-being-shown-windows).

**3. Linux:** press **Ctrl+C** in the `just test-pair` terminal. That only stops the download
server; the viewer keeps running.

**4. Checklist** (Linux commands are `periscope ...`; on Windows use
`& "$env:LOCALAPPDATA\periscope\bin\periscope.exe" ...`):
- [ ] Linux `periscope status` → `stream : receiving <Windows resolution> @ ~30 fps`
- [ ] Latency: open a clock with seconds on Windows and compare. 100 to 250 ms is normal on a LAN.
- [ ] `periscope shot`, then `file ~/Pictures/periscope/latest.png` → a PNG at the Windows resolution;
      Ctrl+V pastes the image into an app.
- [ ] `periscope menu`: try `o` `l` `r` `f` (layouts), `n` (next monitor), `p` (peek), `c` / `0`
      (opacity), `s` (shot), `q`. Each action answers below the menu; `q` / Esc / Ctrl+C always quit.
- [ ] Monitors: `periscope screens` lists them and marks the feed's; `periscope screen next` moves the
      feed; `periscope screen 1 --default` keeps it on monitor 1 from now on.
- [ ] With the feed on your **second** monitor (`periscope screen 1`), windows there fade too
      (`periscope windows` shows `faded to 0.80` for them).
- [ ] Overlay: your Linux windows **on the feed's monitor** turn translucent (windows on other monitors
      stay solid), also newly opened ones and ones you drag onto it. `p` (peek) makes them almost
      invisible and back; the reply says how many windows changed.
- [ ] Optional: `periscope bind-gnome`, then Super+Shift+S / P / M / O.
- [ ] Windows `periscope.exe send status` → `sender : streaming to <linux-ip>:9000 for ...`
- [ ] Windows shows no window, console or tray icon; Task Manager lists `periscope.exe` and `ffmpeg.exe`.
- [ ] Windows `periscope.exe send stop` → Linux status says `waiting for the sender`, and `ffmpeg.exe`
      is gone from Task Manager.
- [ ] Windows Start menu > **Periscope - Start or stop sender** stops it; again starts it.
      **Periscope - Status** shows the state. See [Windows](../README.md#on-the-computer-being-shown-windows).
- [ ] Windows `Start-ScheduledTask -TaskName PeriscopeSender` → the stream is back within ~10 s.
- [ ] Linux `periscope stop`, then `periscope view` → the stream comes back on its own.
- [ ] Restart Windows → the sender does **not** start by itself; Start menu > Periscope - Start sender does.
- [ ] Linux `periscope stop` → every faded window is solid again (the reply says how many).
- [ ] Linux `periscope bind-gnome`, then Super+Shift+V stops / starts the viewer (see [the README](../README.md#shortcuts-and-commands)).

## Linux → Windows (the Windows viewer)

On the Linux machine, from the checkout: `just test-pair-windows-view`. It prints a PowerShell line
for the Windows PC that installs the **viewer** from this build (one UAC prompt, for the firewall
rule). The Windows install ends by printing a Linux line: type its `--target-host` and
`--passphrase` values into the Linux prompt, and Linux starts sending its screen (from a throwaway
config: the Linux viewer's own settings stay as they are). Ctrl+C on Linux ends the test.

Checklist on Windows (`periscope ...` in a new PowerShell, or Start menu > Periscope - Menu):
- [ ] `periscope status` → `stream : receiving <Linux resolution>`; Windows Firewall didn't ask anything.
- [ ] Overlay: your Windows apps on the feed's monitor turn translucent over the Linux screen; `p`
      (peek) almost hides them and brings them back. Clicking the empty feed doesn't bring it in front.
- [ ] `periscope windows` lists each window; an app run as administrator says why it isn't faded.
- [ ] Layouts in the menu: `l` `r` `f` `i` (pip in the bottom-right; `i` again moves it), back to `o`.
- [ ] Two monitors: `periscope screens`, `n` moves the feed, windows on the new monitor fade instead.
- [ ] `s` then Ctrl+V into Paint or a chat app → the Linux screen at full resolution. `a` copies the path.
- [ ] `g`: the screens dim, drag a rectangle → Ctrl+V pastes just that part. Esc cancels.
- [ ] Optional: `winget install UB-Mannheim.TesseractOCR`, then `t` and drag over text → the text is on
      the clipboard.
- [ ] Start menu > **Periscope - Start or stop viewer** stops the viewer (a notification says so,
      windows solid again), and starts it again.
- [ ] Display scaling at 125 % or 150 %: layouts still fill the right monitor area exactly.
- [ ] `periscope uninstall` lists the plan and removes it; mpv and the firewall rule are kept
      (it says how to remove them).

**If something fails,** send these:
```bash
periscope version; periscope status
tail -n 40 "$XDG_RUNTIME_DIR/periscope/viewer.log" "$XDG_RUNTIME_DIR/periscope/mpv.log"
```
```powershell
$p = "$env:LOCALAPPDATA\periscope"; & "$p\bin\periscope.exe" send status
Get-Content "$p\sender.log" -Tail 30; Get-Content "$p\ffmpeg.log" -Tail 30
Get-Content "$p\viewer.log" -Tail 30; Get-Content "$p\mpv.log" -Tail 30   # Windows viewer
```

| Problem | Fix |
|---|---|
| Windows: `irm` can't connect | Wrong IP (the script uses the IP of Linux's default route), or a firewall blocks TCP 8000. The script opens it in ufw; remove that later with `sudo ufw delete allow 8000/tcp`. |
| Windows Defender / SmartScreen flags `periscope.exe` | The preview build is unsigned. Allow it, or build it yourself on Windows with `go build ./cmd/periscope`. |
| `sender.log` shows `ddagrab` / `No such filter` | Old ffmpeg: `winget upgrade Gyan.FFmpeg`, or `periscope.exe config set send.capture gdigrab`. |
| Linux stays on `waiting for the sender` | UDP 9000 is blocked on Linux (`sudo ufw allow 9000/udp`), or the sender points at another IP (`periscope.exe config get send.target_host`). |
| Overlay/split do nothing | `periscope status` says why window control is off. On GNOME Wayland: `periscope extension install`, log out and back in, restart the viewer. Other Wayland desktops aren't supported for window control yet. |
| Windows stay translucent after stopping | `periscope stop` (works without a running viewer). If it persists, send the output of `periscope windows` (start the viewer first) |
| Opacity/peek seem to do nothing | Run `periscope windows`: it lists every window and whether it is faded, solid (on another monitor) or skipped (and why). Fading only touches windows centered on the feed's monitor, in overlay mode. Terminals in `view.overlay_exclude` (kitty, Alacritty, wezterm) keep their own transparency. |
