# 0002. Window control on GNOME Wayland through a Shell extension

Date: 2026-12-05 / Status: accepted

Context: GNOME 49 removed the X11 session, and Ubuntu 25.10+ ships only GNOME on Wayland. The Linux
viewer placed its feed and faded windows with EWMH tools (`wmctrl`, `xprop`, `xdotool`, `xrandr`)
behind `internal/desk`. On Wayland those tools see only XWayland windows, and the protocol gives
clients no way to move, stack or fade another client's window. After an upgrade to Ubuntu 26.04 the
viewer reported `window control off`, and overlay, peek, split, pip and monitor moves stopped working.

Options considered:
- Run mpv under XWayland and keep the X11 code: the feed could be placed, but native Wayland apps
  (most GNOME apps) are invisible to X11 tools and can't be faded, so overlay would not work.
- A stock GNOME Shell D-Bus API: `org.gnome.Shell.Eval` is disabled outside unsafe mode, and no
  stock interface sets other windows' opacity or placement.
- **A small GNOME Shell extension (chosen),** as ADR 0001 planned: only code inside the compositor
  can do this. It exposes a narrow D-Bus interface that periscope calls.

Decision:
- `internal/gnome/extension/` (ESM, GNOME 45–50, embedded in the binary) exports
  `com.github.crl_sdn_vpz.Periscope` on gnome-shell's session-bus connection with the same
  primitives `internal/desk` already has: `Windows` and `Monitors` (JSON), `SetOpacity`,
  `SetState` (below, above, fullscreen, maximized), `MoveResize`, `Version`, and a `WindowsChanged`
  signal. No eval, no input, no capture. Disabling it restores every window it touched.
- `desk_unix.go` picks X11 or GNOME once per process (`desk.Backend()`), so the viewer's layout code
  stays one path for X11, GNOME and Windows. Window ids are mutter's 64-bit ids cut to 32 bits.
- Wayland has no "below" state: on GNOME 48+ the extension moves the overlay feed into the desktop
  layer (`set_type(DESKTOP)`), which stays under focused and fullscreen windows, and clears "above".
  GNOME 45–47 have no `set_type`: there the feed is lowered, and lowered again whenever it is raised
  (as Ubuntu's desktop-icons extension keeps its window down).
- Leaving fullscreen is asynchronous on Wayland, so `MoveResize` re-places the window when its size
  changes; it also keeps it inside the work area. mpv gets `--keepaspect-window=no` there, since a
  Wayland client picks its own size, and stays a Wayland client (in X11 mode it is forced to X11).
- Go calls the extension with `busctl --user --json` and watches it with `gdbus monitor`: no new Go
  dependency. The latest window list is cached, so the per-second reconcile costs one call, as on X11.
- `periscope extension install|remove|status`, run by the installer on GNOME Wayland and by
  `uninstall`. GNOME loads new extension code only at login: one log out and back in after the
  first install, and after an update that changes the extension.

Consequences:
- Full viewer feature set on GNOME Wayland, except interactive region selection (slop is X11).
  Other Wayland desktops keep streaming and capture only; KDE would need a KWin script behind `desk`.
- Any unsandboxed process of the user can call the interface (SECURITY.md, known limits).
- `tests/e2e-gnome-wayland.sh` runs every mode against a headless GNOME Shell with two virtual
  monitors, in CI (GNOME 46) and on the developer machine (GNOME 50).
- Changing the interface means bumping `API` in both `extension.js` and `gnome.go`.
