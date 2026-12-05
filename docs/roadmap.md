# Roadmap

How periscope grows after v0.3.0, and where each piece stands. Updated in the same commit as the
work. Each phase ends with `just check` green and CI green. Each release also gets a hardware test
(docs/hardware-test.md) and a CHANGELOG section.

Status: ✅ done · 🚧 in progress · ⬜ planned · 🅿️ parked (not scheduled)

Decisions (2026-11-28, owner): D1 this order; D2 add `jezek/xgb` (BSD-3) when phase 5/8 need it;
D3 build our own remote input; D4 the Windows viewer installer asks once (UAC) for a subnet-scoped
firewall rule. Optional features picked: text from the screen, region screenshot, picture-in-picture,
watch for changes, LAN discovery, several senders/viewers, clipboard text sync, signed releases and
packages, audio. Small ones first; each grouped with the phase it belongs with.

## v0.4: every direction streams

### Phase 1: Linux → Linux ✅
- [x] Linux sender captures one monitor (`send.monitor`, xrandr geometry), not the whole X screen
- [x] Clear refusal when sending from a Wayland session (needs PipeWire capture: parked)
- [x] Start/stop a Linux sender without a terminal: app launchers, `periscope bind-gnome --send`
      (Super+Shift+B), a desktop notification on toggle
- [x] Menu: start/stop this computer's sender, when it is configured as one
- [x] Installer `--role send` installs what capture needs (ffmpeg, xrandr) and the launchers
- [x] e2e: a real x11grab sender on a second display, with monitor selection checked by pixel color
- [x] Docs: README (Linux sender), CHANGELOG

### Phase 2: small viewer features ✅
- [x] Picture-in-picture layout: a small always-on-top corner view (`periscope mode pip`, size/corner in config)
- [x] Region screenshot: `periscope shot --region` (drag a rectangle over the feed, mapped to source
      pixels with letterboxing accounted for)
- [x] Text from the screen: `periscope shot --text [--region]` → OCR with tesseract (optional tool) → clipboard

### Phase 3: Windows viewer (Windows → Windows, Linux → Windows) 🚧
- [x] mpv from winget (`shinchiro.mpv`, now an installer: found through App Paths/uninstall entry); SRT checked in CI
- [x] Native window control (user32, `internal/desk`): feed kept just above the desktop on a chosen monitor; split; full; pip
- [x] Overlay opacity on other apps' windows (WS_EX_LAYERED + a window prop, restorable after a crash); elevated/Store windows reported, not faded
- [x] Monitors (EnumDisplayMonitors), `screens`, `screen`
- [x] Screenshots to the clipboard (PNG + DIB); region (native selection overlay) and text (Tesseract via winget, not in CI)
- [x] Start menu entries, menu, `uninstall`, toast notifications. Hotkeys moved to phase 5 (one shortcut system)
- [x] Installer `-Role view`: UAC once for an inbound UDP rule for mpv, local subnet only (D4)
- [x] CI: Windows viewer e2e on the runner (tests/windows-viewer.ps1: sender → viewer on one machine)
- [x] Unplanned, Ubuntu 26.04 dropped X11: GNOME Wayland viewer window control through a GNOME Shell
      extension (`internal/gnome`, behind `internal/desk`; ADR 0002), e2e on a headless GNOME Shell
- [ ] Hardware test on a real Windows viewer (docs/hardware-test.md: Windows viewer)
- [ ] Release v0.4.0

## v0.5: Device 1 controls Device N

### Phase 4: control link + LAN discovery ⬜
- [ ] ADR 0002: TLS 1.3 link sender → viewer, viewer cert pinned via `pair`, passphrase proof bound to
      the TLS session (stdlib only); SECURITY.md update
- [ ] Link with reconnect; viewer → sender commands: switch monitor, quality preset
- [ ] LAN discovery: find viewers by name (mDNS), pair without typing an IP, survive DHCP changes

### Phase 5: remote shortcuts ⬜
- [ ] `send.shortcuts`: action → key combo or mouse button (Middle, Back, Forward, extra buttons)
- [ ] Windows: RegisterHotKey + low-level mouse hook (buttons swallowed)
- [ ] The same shortcut system for local viewer actions on Windows (no hotkeys there yet)
- [ ] Linux: native grabs via xgb (D2); desktop shortcuts calling `periscope remote <action>` as fallback
- [ ] `periscope shortcuts test`: report combos another program owns

### Phase 6: watch for changes + audio ⬜
- [ ] Watch a region of the feed; notify when it changes or stops changing
- [ ] Optional audio from the sender (system sound), mute/unmute

### Phase 7: signed releases and packages ⬜
- [ ] Signed release artifacts (checksums signature; Authenticode for the Windows exe if a certificate is available)
- [ ] Packages: winget manifest, .deb, AUR
- [ ] Release v0.5.0

## v0.6: remote input

### Phase 8: remote input pilot + clipboard text sync ⬜
- [ ] Toggle shortcut on Device 1: capture and block its keyboard and mouse, inject on Device N
      (Windows hooks + SendInput; Linux X11 grabs + XTest via xgb)
- [ ] Safety: off by default (`view.accept_input`), authenticated link only, visible notice, release on
      link loss, unswallowable failsafe combo
- [ ] Clipboard text sync while remote input is on
- [ ] Release v0.6.0

## v0.7: several senders, several viewers

### Phase 9 ⬜
- [ ] One viewer, several senders: switch between them or tile them
- [ ] One sender, several viewers
- [ ] Release v0.7.0

## Parked
- Privacy blackout on the sender · record / instant replay · stats overlay and quality presets ·
  lossless snapshots · Wayland capture (sending) · overlay on Wayland desktops other than GNOME ·
  region selection on Wayland
