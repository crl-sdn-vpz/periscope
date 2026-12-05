#!/usr/bin/env bash
# Installs the periscope binary from GitHub Releases plus the engine it drives (mpv to view,
# ffmpeg to send), writes the config and starts the role.
#
#   View (default):  curl -fsSL https://raw.githubusercontent.com/crl-sdn-vpz/periscope/main/install/install.sh | bash
#   Send:            ... | bash -s -- --role send --target-host <viewer-ip> --port 9000 --passphrase '<passphrase>'
#                    (`periscope pair` on the viewer prints this line with the values filled in)
#
# Options: --role view|send   --version vX.Y.Z (default: latest)   --no-start
#          --target-host H --port N --passphrase P   (written to the config)
# PERISCOPE_DOWNLOAD_BASE replaces the release URL (used by tests).
set -euo pipefail

REPO="crl-sdn-vpz/periscope"
role=view version=latest start=1
init_args=()

if [[ -t 1 && -z "${NO_COLOR:-}" ]]; then
    teal=$'\e[38;5;43m' amber=$'\e[38;5;214m' dim=$'\e[2m' bold=$'\e[1m' red=$'\e[31m' off=$'\e[0m'
else
    teal="" amber="" dim="" bold="" red="" off=""
fi
step() { printf '%s==>%s %s\n' "$teal" "$off" "$*"; }
warn() { printf '%s  !%s %s\n' "$amber" "$off" "$*"; }
die()  { printf '%s  ✗ install:%s %s\n' "$red" "$off" "$*" >&2; exit 1; }
printf '\n%s   ╭───%s◉%s %s))%s\n' "$teal" "$amber" "$off" "$amber" "$off"
printf '%s   │%s               %speriscope installer%s\n' "$teal" "$off" "$bold" "$off"
printf '%s ╭─┴──────────╮%s   %ssee another screen through your windows%s\n' "$teal" "$off" "$dim" "$off"
printf '%s ╰────────────╯%s\n\n' "$teal" "$off"

while (( $# )); do
    case $1 in
        --role)        role=${2:?}; shift ;;
        --version)     version=${2:?}; shift ;;
        --no-start)    start=0 ;;
        --target-host|--port|--passphrase) init_args+=("$1" "${2:?$1 needs a value}"); shift ;;
        *) die "unknown option $1" ;;
    esac
    shift
done
[[ $role == view || $role == send ]] || die "--role must be view or send"

case "$(uname -s)/$(uname -m)" in
    Linux/x86_64)          asset=periscope_linux_amd64 ;;
    Linux/aarch64|Linux/arm64) asset=periscope_linux_arm64 ;;
    *) die "$(uname -s)/$(uname -m) isn't supported yet (macOS arrives in milestone 3)" ;;
esac

base=${PERISCOPE_DOWNLOAD_BASE:-}
if [[ -z $base ]]; then
    if [[ $version == latest ]]; then base="https://github.com/$REPO/releases/latest/download"
    else base="https://github.com/$REPO/releases/download/$version"; fi
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
step "Downloading $asset ($version)"
curl -fsSL "$base/$asset" -o "$tmp/$asset"
curl -fsSL "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"
sum=$(grep " $asset\$" "$tmp/SHA256SUMS" || true)
[[ -n $sum ]] || die "SHA256SUMS has no entry for $asset"
(cd "$tmp" && sha256sum -c --quiet - <<<"$sum") || die "checksum mismatch for $asset"

mkdir -p "$HOME/.local/bin"
if command -v d1 >/dev/null; then   # the v0.2 viewer would hold the same UDP port
    d1 stop >/dev/null 2>&1 || true
fi
if [[ -x "$HOME/.local/bin/periscope" ]]; then   # an update: stop the old binary's roles first
    "$HOME/.local/bin/periscope" stop >/dev/null 2>&1 || true
    "$HOME/.local/bin/periscope" send stop >/dev/null 2>&1 || true
fi
install -m 755 "$tmp/$asset" "$HOME/.local/bin/periscope"
p="$HOME/.local/bin/periscope"
step "Installed $("$p" version) to $p"

if [[ $role == view ]]; then
    # + slop (drag a region) and tesseract (text from the screen)
    apt="mpv wmctrl xdotool x11-utils x11-xserver-utils xclip wl-clipboard libnotify-bin slop tesseract-ocr"
    dnf="mpv wmctrl xdotool xprop xrandr xclip wl-clipboard libnotify slop tesseract"
    pac="mpv wmctrl xdotool xorg-xprop xorg-xrandr xclip wl-clipboard libnotify slop tesseract tesseract-data-eng"
else  # capture (ffmpeg), the monitor layout (xrandr), notifications from the start/stop launcher
    apt="ffmpeg x11-xserver-utils libnotify-bin"
    dnf="ffmpeg xrandr libnotify"
    pac="ffmpeg xorg-xrandr libnotify"
fi
step "Installing dependencies"
if   command -v apt-get >/dev/null; then sudo apt-get update -q && sudo apt-get install -y $apt
elif command -v dnf     >/dev/null; then sudo dnf install -y $dnf
elif command -v pacman  >/dev/null; then sudo pacman -S --needed --noconfirm $pac
else warn "Unknown package manager; install: $apt"; fi

if [[ $role == view ]]; then
    protos=$(mpv --list-protocols 2>/dev/null || true)
    grep -qw 'srt://' <<<"$protos" || warn "Your mpv has no SRT support. Install a newer mpv (distro backports or Flathub io.mpv.Mpv)."
fi

step "Config"
"$p" config init "${init_args[@]}"
port=$("$p" config get port)

if [[ $role == view ]]; then
    # Open the port to the local network only (not to everyone on, say, a cafe's Wi-Fi when the
    # laptop moves): the subnet of the interface that carries the default route.
    dev=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "dev") print $(i + 1)}')
    net=""
    [[ -n $dev ]] && net=$(ip -4 route list dev "$dev" scope link 2>/dev/null | awk '$1 ~ /\// {print $1; exit}')
    if command -v ufw >/dev/null && sudo ufw status 2>/dev/null | grep -q "Status: active"; then
        if [[ -n $net ]]; then
            step "Opening UDP $port in ufw, for $net only"
            sudo ufw allow from "$net" to any port "$port" proto udp comment periscope
        else
            warn "Couldn't tell the local subnet: opening UDP $port in ufw for any source"
            sudo ufw allow "$port/udp" comment periscope
        fi
    fi
    if command -v firewall-cmd >/dev/null && sudo firewall-cmd --state >/dev/null 2>&1; then
        if [[ -n $net ]]; then
            step "Opening UDP $port in firewalld, for $net only"
            sudo firewall-cmd --permanent --add-rich-rule="rule family=ipv4 source address=$net port port=$port protocol=udp accept"
        else
            sudo firewall-cmd --permanent --add-port="$port/udp"
        fi
        sudo firewall-cmd --reload
    fi
fi

# App-grid launchers (Activities / app menu; right-click > Pin to Dash to keep them handy).
share="${XDG_DATA_HOME:-$HOME/.local/share}"
apps="$share/applications"
mkdir -p "$apps"
icon=video-display
# The icon is checked against SHA256SUMS like the binary; without a matching entry it's skipped.
if curl -fsSL "$base/periscope.png" -o "$tmp/periscope.png" 2>/dev/null &&
    isum=$(grep ' periscope\.png$' "$tmp/SHA256SUMS") &&
    (cd "$tmp" && sha256sum -c --quiet - <<<"$isum") >/dev/null 2>&1; then
    install -D -m 644 "$tmp/periscope.png" "$share/icons/hicolor/256x256/apps/periscope.png"
    icon=periscope
fi
# Desktop-entry quoting: a path with spaces in double quotes; one with characters that need more
# escaping falls back to the command name (found through PATH).
case "$p" in
    *[\"\`\$\\]*) exec_p=periscope ;;
    *) exec_p="\"$p\"" ;;
esac
launcher() {  # launcher <file> <name> <comment> <arguments> <terminal true|false>
    cat > "$apps/$1.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=$2
Comment=$3
Exec=$exec_p $4
Icon=$icon
Terminal=$5
Categories=Utility;
DESKTOP
}
launcher periscope-uninstall "Periscope: uninstall" "Remove periscope from this computer (asks first)" "uninstall --pause" true
if [[ $role == view ]]; then
    launcher periscope-toggle "Periscope: start or stop viewer" \
        "Start the periscope viewer, or stop it and make your windows solid again" toggle false
    launcher periscope-menu "Periscope menu" "Control the periscope viewer from a terminal menu" menu true
    step "Added app launchers: 'Periscope: start or stop viewer', 'Periscope menu', 'Periscope: uninstall'"
    hotkeys="Super+Shift+V/S/A/P/M/O/N" bind=()
else
    launcher periscope-send-toggle "Periscope: start or stop sending" \
        "Start sending this screen to the viewer, or stop" "send toggle" false
    launcher periscope-send-status "Periscope: sender status" "Is this computer sending its screen?" \
        "send status --pause" true
    step "Added app launchers: 'Periscope: start or stop sending', 'Periscope: sender status', 'Periscope: uninstall'"
    hotkeys="Super+Shift+B starts/stops sending" bind=(--send)
fi
# stdin is this script when piped from curl, so the question goes to the terminal.
# GNOME on Wayland (the only GNOME session since GNOME 49 / Ubuntu 25.10): only the compositor may
# place or fade windows, so the viewer uses a small GNOME Shell extension that periscope installs.
if [[ $role == view && "${XDG_CURRENT_DESKTOP:-}" == *GNOME* && ( "${XDG_SESSION_TYPE:-}" == wayland || -n "${WAYLAND_DISPLAY:-}" ) ]]; then
    step "Installing periscope's GNOME Shell extension (window placement and fading on Wayland)"
    "$p" extension install || warn "Extension not installed; window control stays off (retry: periscope extension install)"
fi
if [[ "${XDG_CURRENT_DESKTOP:-}" == *GNOME* ]] && { : </dev/tty; } 2>/dev/null; then
    read -r -p "Register GNOME hotkeys ($hotkeys)? [Y/n] " a </dev/tty
    [[ ${a:-y} =~ ^[Yy]$ ]] && "$p" bind-gnome "${bind[@]}"
fi

[[ ":$PATH:" == *":$HOME/.local/bin:"* ]] || warn "Add ~/.local/bin to your PATH"
echo

if (( ! start )); then
    echo "Installed. Start with: periscope $role"
elif [[ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]]; then
    echo "No graphical session here; start later with: periscope $role"
elif [[ $role == view ]]; then
    "$p" view
    echo
    "$p" pair
    echo
    printf '%s✓ Ready.%s Control it with %speriscope menu%s, Super+Shift+V or the app grid.\n' "$teal" "$off" "$bold" "$off"
else
    "$p" send --detach
    echo
    printf '%s✓ Sending.%s Start/stop it with the app grid (Periscope: start or stop sending) or Super+Shift+B.\n' "$teal" "$off"
fi
