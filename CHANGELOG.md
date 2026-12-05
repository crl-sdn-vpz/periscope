# Changelog

All notable changes to periscope. Versions follow [semantic versioning](https://semver.org/);
the release notes on GitHub are this file's section for the version.

## [Unreleased]

### Added
- **Windows viewer** (Windows → Windows, Linux → Windows): `install.ps1 -Role view` installs mpv
  (winget `shinchiro.mpv`), asks once for administrator rights to let the stream in through Windows
  Firewall (mpv only, the periscope UDP port, local subnet only; `-NoFirewall` skips it), and adds
  *Periscope - Start or stop viewer*, *Menu* and *Status* to the Start menu. Every layout works
  (overlay, split, full, picture-in-picture, on the monitor you pick), overlay fades other apps'
  windows (apps running as administrator and Store apps are reported in `periscope windows`, not
  faded), screenshots go to the clipboard as PNG and bitmap, `--region` has its own selection
  overlay, and `--text` uses Tesseract OCR when installed. Notifications use Windows toasts.
- **Linux → Linux:** a Linux sender now sends one monitor (`send.monitor`, numbered as in
  `periscope screens`) instead of the whole X screen, and starts and stops without a terminal: app
  launchers *Periscope: start or stop sending* and *Periscope: sender status*, GNOME hotkey
  Super+Shift+B (`periscope bind-gnome --send`), a notification on each toggle, and a menu entry on
  computers that are both viewer and sender.

- **Picture-in-picture layout** (`periscope mode pip`, menu `i`): a small always-on-top feed in a
  corner of the chosen monitor, sized by `view.pip_size`; `mode pip` again moves it to the next corner.
- **Region screenshots** (`periscope shot --region`, menu `g`, Super+Shift+R): drag a rectangle over
  the feed and get that part of the other screen at full resolution (`--region=WxH+X+Y` for scripts).
- **GNOME on Wayland viewer** (Ubuntu 25.10+ / GNOME 49+, which no longer have an X11 session):
  overlay, peek, split, full screen, picture-in-picture and monitor moves work again, through a small
  GNOME Shell extension built into periscope. `periscope extension install | remove | status`; the
  installer sets it up on GNOME Wayland and `uninstall` removes it. Log out and back in once after
  the first install.
- **Text from the screen** (`periscope shot --text`, with `--region`: menu `t`, Super+Shift+T): OCR
  with tesseract, text to the clipboard. Language: `view.ocr_lang`.

### Fixed
- Where both an X11 and a Wayland display exist (WSLg, nested sessions), mpv opened its window on
  Wayland, out of periscope's X11 window control. It is now always an X11 window in X11 mode.
- The viewer allows 30 s (was 10–15 s) for its first start, when mpv may rebuild its font cache.
- `periscope screens` explains why window control is off instead of failing on the missing tool.
- `full` mode stays above other windows where mpv's own "ontop" has no effect (Wayland), and `split`
  no longer keeps the "above" state a previous `pip` or `full` left.

### Changed
- Sending from a Wayland session is refused with a clear message (x11grab would send a mostly
  black picture there).
- `install/install.sh --role send` also installs xrandr and notify-send; the viewer also installs
  slop and tesseract.

## [v0.3.0] - 2026-11-28

The first release of `periscope`, a single binary that replaces the v0.2 scripts.

### Added
- **One binary, two roles:** `periscope send` (Windows, Linux X11) and `periscope view` (Linux), driving
  ffmpeg and mpv. Encrypted SRT streaming with H.264 4:4:4 and about 100–250 ms of latency on a LAN.
- **Viewer layouts:** overlay (your windows translucent over the feed), split left/right and full screen.
  Also peek, opacity steps, and a feed monitor you can choose and save (`periscope screens`, `screen`).
- **Screenshots** at the sender's full resolution, to the clipboard (`periscope shot`).
- **Control:** a terminal menu (`periscope menu`), GNOME hotkeys (`periscope bind-gnome`), app launchers
  on Linux, Start menu entries on Windows, `periscope toggle`, `status`, `windows`, `logs`.
- **Setup:** one-command installers for both sides, `periscope pair` to print the second command, and
  `periscope uninstall` (also one click from the app grid or Start menu).
- **Security:** enforced encryption, the passphrase kept out of process lists and logs on the viewer, a
  private state directory, a firewall rule for the local subnet only, verified downloads. See
  [SECURITY.md](SECURITY.md).

### Changed
- The sender runs only when you start it: no logon autostart, no hotkey, no tray icon.

## [v0.2.0] - 2026-11-27

The bash viewer (`linux/d1`) and PowerShell sender (`windows/`), now legacy:
see [docs/v0.2-scripts.md](docs/v0.2-scripts.md).
