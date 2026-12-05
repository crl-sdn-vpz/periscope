#!/usr/bin/env bash
# End-to-end test of window control on GNOME Wayland: a headless GNOME Shell (two virtual monitors)
# loads the extension that `periscope extension install` wrote, and `periscope view` places its feed
# and fades windows through it while `periscope send` (capture=test) streams over encrypted SRT.
#
# Requires: go, gnome-shell (45+, with --headless), mutter, dbus-run-session, busctl, gdbus, jq,
#           mpv (with srt), ffmpeg (with libsrt), zenity (GTK test windows)
# Usage:    tests/e2e-gnome-wayland.sh      (wraps itself in a private D-Bus session)
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)

if ! command -v gnome-shell >/dev/null || ! gnome-shell --help 2>&1 | grep -q -- --headless; then
    echo "SKIP: needs gnome-shell with --headless"; exit 0
fi

if [[ -z "${PERISCOPE_IN_DBUS:-}" ]]; then
    TMP=$(mktemp -d /tmp/periscope-gnome-e2e.XXXX)
    export TMP
    # Isolated from the real session: own home, settings (keyfile backend), runtime dir and bus.
    export HOME="$TMP/home" XDG_CONFIG_HOME="$TMP/home/.config" XDG_DATA_HOME="$TMP/home/.local/share" \
        XDG_RUNTIME_DIR="$TMP/run" GSETTINGS_BACKEND=keyfile XDG_CURRENT_DESKTOP=GNOME XDG_SESSION_TYPE=wayland
    unset DISPLAY WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS
    mkdir -p "$HOME" "$XDG_RUNTIME_DIR"; chmod 700 "$XDG_RUNTIME_DIR"
    PERISCOPE_IN_DBUS=1 dbus-run-session -- "$0" "$@"
    rc=$?
    # Portal/gvfs daemons the shell started may leave FUSE mounts behind.
    for m in "$TMP/run/doc" "$TMP/run/gvfs"; do fusermount3 -u "$m" 2>/dev/null || fusermount -u "$m" 2>/dev/null; done
    exit $rc
fi

P="$TMP/periscope"
(cd "$ROOT" && go build -o "$P" ./cmd/periscope) || { echo "build failed"; exit 1; }
STATE="$XDG_RUNTIME_DIR/periscope"
VIEW_CFG="$TMP/view.json" SEND_CFG="$TMP/send.json"
PASS=e2etestpassphrase42
OBJ=/com/github/crl_sdn_vpz/Periscope IFACE=com.github.crl_sdn_vpz.Periscope

view() { PERISCOPE_CONFIG="$VIEW_CFG" "$P" "$@"; }
send() { PERISCOPE_CONFIG="$SEND_CFG" "$P" "$@"; }

fails=0
ok()   { echo "  ok   $*"; }
fail() { echo "  FAIL $*"; fails=$((fails+1)); }
check() { local d=$1; shift; if "$@" >/dev/null 2>&1; then ok "$d"; else fail "$d"; fi; }
wait_for() {  # wait_for <seconds> <command...>: retry until the command succeeds
    local n=$(( $1 * 4 )); shift
    for (( i = 0; i < n; i++ )); do "$@" >/dev/null 2>&1 && return 0; sleep 0.25; done
    return 1
}
ext() { busctl --user --json=short call org.gnome.Shell "$OBJ" "$IFACE" "$@"; }
windows() { ext Windows | jq -r '.data[0]'; }
# win <title> <jq field>: a field of the window with that title, as the compositor reports it.
win() { windows | jq -r --arg t "$1" "[.[] | select(.title == \$t)][0] | $2"; }
opacity_of() { win "$1" '.opacity * 100 | round'; }
geo_of() { win "$1" '"\(.x),\(.y),\(.w),\(.h)"'; }
# feed_lowest: the feed is below every app window (GNOME 48+ puts it in the desktop layer; older
# GNOME keeps it at the bottom of the normal layer).
feed_lowest() {
    windows | jq -e '([.[] | select(.title == "PERISCOPE-VIEW")][0]) as $f |
        [.[] | select(.title != "PERISCOPE-VIEW" and (.types[0] == "NORMAL" or .types[0] == "DIALOG"))] |
        all(.layer > $f.layer or (.layer == $f.layer and .stack > $f.stack))' >/dev/null
}
receiving() { view status | grep -q "receiving"; }
export OBJ IFACE
export -f ext windows win opacity_of geo_of feed_lowest  # for the `bash -c` checks below
MPV_RE='^[^ ]*mpv .*srt://0[.]0[.]0[.]0:9139[?]'   # resolved path; this test's port, not a real viewer here
FF_RE='^[^ ]*ffmpeg .*service_name=periscope'
export MPV_RE FF_RE

echo "== extension install (before login, like the installer)"
out=$("$P" extension install)
grep -q "Log out and back in" <<<"$out" && ok "install asks for a new login" || fail "install: $out"
check "files written"                   test -s "$XDG_DATA_HOME/gnome-shell/extensions/periscope@crl-sdn-vpz.github.com/extension.js"
check "enabled in settings"             bash -c "'$P' extension status | grep -q 'enabled   : yes'"
check "viewer explains it isn't loaded" bash -c "'$P' screens 2>&1 | grep -q 'log out and back in'"

echo "== GNOME Shell (headless, 1920x1080 primary + 1280x720 on its right)"
gnome-shell --headless --wayland --no-x11 --wayland-display=periscope-e2e \
    --virtual-monitor 1920x1080 --virtual-monitor 1280x720 >"$TMP/gnome-shell.log" 2>&1 &
SHELL_PID=$!
export WAYLAND_DISPLAY=periscope-e2e
wait_for 30 ext Version && ok "extension loaded at login" || { fail "extension not loaded (see $TMP/gnome-shell.log)"; exit 1; }
check "status says running"             bash -c "'$P' extension status | grep -q 'running   : yes'"
mons=$("$P" screens)
grep -q "0: .* 1920x1080+0+0 (primary)" <<<"$mons" && grep -q "1: .* 1280x720+1920+0" <<<"$mons" \
    && ok "screens lists mutter's monitors" || fail "screens: $mons"

echo "== config"
view config init --passphrase "$PASS" --port 9139 >/dev/null
view config set view.shot_dir "$TMP/shots" >/dev/null
view config set view.overlay_exclude "" >/dev/null
cp "$VIEW_CFG" "$SEND_CFG"
send config init --target-host 127.0.0.1 >/dev/null
send config set send.capture test >/dev/null

echo "== viewer"
check "view starts"                     view view
wait_for 10 bash -c "[[ \$(PERISCOPE_CONFIG='$VIEW_CFG' '$P' status) != *'window control off'* ]]"
st=$(view status)
grep -q "window control off" <<<"$st" && fail "window control off: $st" || ok "window control on"
check "log names the backend"           grep -q "window control: gnome" "$STATE/viewer.log"
check "sender detaches"                 send send --detach
wait_for 15 receiving && ok "receiving the stream" || fail "not receiving: $(view status | sed -n 3p)"
shot=$(view shot --no-clip 2>/dev/null)
check "screenshot written"              test -s "$shot"
check "found the test's mpv"            pgrep -f "$MPV_RE"
check "mpv is a native Wayland client"  bash -c "! grep -q WAYLAND_DISPLAY=periscope-x11-only /proc/\$(pgrep -f \"\$MPV_RE\" | head -n1)/environ"

echo "== overlay (feed on monitor 0)"
GDK_BACKEND=wayland zenity --info --title=app1 --text=app1 >/dev/null 2>&1 &
GDK_BACKEND=wayland zenity --info --title=right1 --text=right1 >/dev/null 2>&1 &
wait_for 10 bash -c "[[ \$(win right1 .id) != null && \$(win app1 .id) != null ]]" || fail "test windows did not map"
# Put right1 on monitor 1 through the extension. A window that has just mapped may still get its
# initial placement afterwards, so retry until it is there.
wait_for 5 bash -c 'ext MoveResize uiiii "$(win right1 .id)" 2000 100 300 200; sleep 0.3; [[ $(win right1 .monitor) == 1 ]]' \
    || fail "right1 did not move to monitor 1: $(geo_of right1)"
view mode overlay >/dev/null; sleep 1
wait_for 5 bash -c "[[ \$(opacity_of app1) == 80 ]]" && ok "window on the feed at 0.80" || fail "app1 opacity $(opacity_of app1)"
[[ "$(opacity_of right1)" == 100 ]] && ok "window on the other monitor not faded" || fail "right1 opacity $(opacity_of right1)"
feed_lowest && ok "feed kept below every window" || fail "feed layer $(win PERISCOPE-VIEW .layer), stack $(win PERISCOPE-VIEW .stack)"
[[ "$(geo_of PERISCOPE-VIEW)" == "0,0,1920,1080" ]] && ok "feed fullscreen on monitor 0" || fail "feed geometry $(geo_of PERISCOPE-VIEW)"
out=$(view peek)
[[ "$out" == "peek on: opacity 0.12, 1 window(s) at 0.12" ]] && ok "peek fades and counts" || fail "peek: $out"$'\n'"$(view windows)"
[[ "$(opacity_of app1)" == 12 ]] && ok "peek opacity applied" || fail "peek opacity $(opacity_of app1)"
out=$(view peek)
[[ "$out" == "peek off: opacity 0.80, 1 window(s) at 0.80" ]] && ok "peek restores" || fail "peek restore: $out"
GDK_BACKEND=wayland zenity --info --title=app2 --text=app2 >/dev/null 2>&1 &
wait_for 5 bash -c "[[ \$(opacity_of app2) == 80 ]]" && ok "new window auto-faded" || fail "app2 opacity $(opacity_of app2)"
ext SetOpacity ud "$(win app2 .id)" 1 >/dev/null  # what GNOME's own animations do to a window
wait_for 3 bash -c "[[ \$(opacity_of app2) == 80 ]]" && ok "opacity reset by the shell is re-applied" || fail "app2 stays $(opacity_of app2)"
report=$(view windows)
grep -q 'faded to 0.80' <<<"$report" && grep -q 'solid: centered on another monitor' <<<"$report" \
    && ok "windows explains each window" || fail "windows report:"$'\n'"$report"
ext MoveResize uiiii "$(win app2 .id)" 2100 300 300 200 >/dev/null
wait_for 3 bash -c "[[ \$(opacity_of app2) == 100 ]]" && ok "window moved off the feed un-fades" || fail "moved app2 $(opacity_of app2)"

echo "== monitors"
check "screen 1 moves the feed"         bash -c "PERISCOPE_CONFIG='$VIEW_CFG' '$P' screen 1 | grep -q 'on monitor 1'"
[[ "$(geo_of PERISCOPE-VIEW)" == "1920,0,1280,720" ]] && ok "feed fullscreen on monitor 1" || fail "feed geometry $(geo_of PERISCOPE-VIEW)"
[[ "$(opacity_of right1)" == 80 && "$(opacity_of app1)" == 100 ]] && ok "fading follows the feed" \
    || fail "after screen 1: right1=$(opacity_of right1) app1=$(opacity_of app1)"$'\n'"$(view windows)"
check "screen next wraps to 0"          bash -c "PERISCOPE_CONFIG='$VIEW_CFG' '$P' screen next | grep -q 'on monitor 0'"

echo "== split and full"
view mode split-left >/dev/null
# 60% of 1920 wide, below GNOME's top bar (the work area).
wait_for 3 bash -c "[[ \$(win PERISCOPE-VIEW .x) == 0 && \$(win PERISCOPE-VIEW .w) == 1152 && \$(win PERISCOPE-VIEW .y) -gt 0 ]]" \
    && ok "split-left: 60% of monitor 0 ($(geo_of PERISCOPE-VIEW))" || fail "split-left geometry $(geo_of PERISCOPE-VIEW)"
[[ "$(opacity_of app1)" == 100 ]] && ok "split restores opacity" || fail "split opacity $(opacity_of app1)"
[[ "$(win PERISCOPE-VIEW .layer)" == 2 ]] && ok "feed back in the normal layer" || fail "layer $(win PERISCOPE-VIEW .layer)"
check "opacity refused outside overlay" bash -c "! PERISCOPE_CONFIG='$VIEW_CFG' '$P' peek"
view mode split-right >/dev/null
wait_for 3 bash -c "[[ \$(win PERISCOPE-VIEW .x) == 768 ]]" && ok "split-right ($(geo_of PERISCOPE-VIEW))" || fail "split-right geometry $(geo_of PERISCOPE-VIEW)"
view mode full >/dev/null
wait_for 3 bash -c "[[ \$(geo_of PERISCOPE-VIEW) == 0,0,1920,1080 && \$(win PERISCOPE-VIEW .layer) -gt 2 ]]" \
    && ok "full: fullscreen and above" || fail "full: $(geo_of PERISCOPE-VIEW) layer $(win PERISCOPE-VIEW .layer)"
view mode pip >/dev/null
# 25% of 1920 wide, bottom-right, 32 px off the edges, above other windows.
wait_for 4 bash -c "[[ \$(win PERISCOPE-VIEW .w) == 480 && \$(win PERISCOPE-VIEW '.x + .w') == 1888 && \$(win PERISCOPE-VIEW .layer) -gt 2 ]]" \
    && ok "pip: small, bottom-right, above ($(geo_of PERISCOPE-VIEW))" || fail "pip: $(geo_of PERISCOPE-VIEW) layer $(win PERISCOPE-VIEW .layer)"
view mode overlay >/dev/null
wait_for 4 bash -c "[[ \$(geo_of PERISCOPE-VIEW) == 0,0,1920,1080 ]] && feed_lowest" \
    && ok "back to overlay: fullscreen, below" || fail "overlay again: $(geo_of PERISCOPE-VIEW) layer $(win PERISCOPE-VIEW .layer)"
GDK_BACKEND=wayland zenity --info --title=raised --text=raised >/dev/null 2>&1 &
wait_for 5 bash -c "[[ \$(win raised .id) != null ]]"
check "a new window keeps the feed below" feed_lowest

echo "== stop"
wait_for 3 bash -c "[[ \$(opacity_of app1) == 80 ]]"
check "stop restores before replying"   bash -c "PERISCOPE_CONFIG='$VIEW_CFG' '$P' stop | grep -q 'back to solid'"
[[ "$(opacity_of app1)" == 100 ]] && ok "opacity restored" || fail "opacity not restored: $(opacity_of app1)"
wait_for 5 bash -c '! pgrep -f "$MPV_RE"' && ok "mpv ended with the viewer" || fail "mpv still running"

echo "== crashed viewer: stop still cleans up"
view view overlay >/dev/null
wait_for 10 bash -c "[[ \$(opacity_of app1) == 80 ]]" || fail "crash setup: app1 not faded"
pkill -9 -f '^[^ ]*periscope view --foreground'
wait_for 5 bash -c '! pgrep -f "$MPV_RE"'
[[ "$(opacity_of app1)" == 80 ]] && ok "window left faded by the crash" || fail "crash setup: $(opacity_of app1)"
check "stop cleans up without a viewer" bash -c "PERISCOPE_CONFIG='$VIEW_CFG' '$P' stop | grep -q 'was not running; .* back to solid'"
[[ "$(opacity_of app1)" == 100 ]] && ok "opacity restored after a crash" || fail "still $(opacity_of app1)"

echo "== extension disable restores what it touched"
ext SetOpacity ud "$(win app1 .id)" 0.5 >/dev/null
gnome-extensions disable periscope@crl-sdn-vpz.github.com
wait_for 3 bash -c "! ext Version" && ok "interface gone" || fail "interface still exported"
[[ "$(opacity_of app1 2>/dev/null)" != 50 ]] || fail "disable left a window faded"
gnome-extensions enable periscope@crl-sdn-vpz.github.com
wait_for 5 ext Version && [[ "$(opacity_of app1)" == 100 ]] && ok "re-enabled; window solid" || fail "after re-enable: $(opacity_of app1)"

echo "== remove"
send send stop >/dev/null 2>&1
check "extension remove"                bash -c "'$P' extension remove | grep -q removed"
check "files gone"                      test ! -e "$XDG_DATA_HOME/gnome-shell/extensions/periscope@crl-sdn-vpz.github.com"

pkill -f '^zenity' 2>/dev/null
kill "$SHELL_PID" 2>/dev/null; wait "$SHELL_PID" 2>/dev/null
echo
if (( fails == 0 )); then echo "ALL PASSED"; else
    echo "$fails FAILED (logs: $STATE, $TMP/gnome-shell.log)"
    echo "-- gnome-shell $(gnome-shell --version 2>/dev/null): errors and warnings"
    grep -E "JS ERROR|JS WARNING|Exception|TypeError|periscope" "$TMP/gnome-shell.log" | grep -v dbus-daemon | tail -40
    echo "-- viewer.log"; tail -20 "$STATE/viewer.log" 2>/dev/null
fi
exit $(( fails > 0 ))
