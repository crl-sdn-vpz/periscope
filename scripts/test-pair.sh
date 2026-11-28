#!/usr/bin/env bash
# Hardware test of an unreleased build, run on the Linux machine from a checkout. It builds the
# release files and serves them on the LAN (the Windows install downloads from here), then:
#   (default)         Windows -> Linux: installs and starts the Linux viewer, prints the PowerShell
#                     line that installs the Windows sender.
#   windows-view      Linux -> Windows: prints the PowerShell line that installs the Windows viewer,
#                     asks for the address and passphrase it shows, and starts this Linux as sender.
# Keeps serving until Ctrl+C.
#   scripts/test-pair.sh [windows-view] [http-port]
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
mode=linux-view
if [[ ${1:-} == windows-view ]]; then mode=windows-view; shift; fi
HTTP_PORT=${1:-8000}
cd "$ROOT"

echo "==> Building release files"
if ! out=$(just dist 2>&1); then echo "$out"; exit 1; fi
cp install/install.sh install/install.ps1 dist/

ip=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") print $(i + 1)}')
[[ -n $ip ]] || { echo "could not find this machine's LAN IP"; exit 1; }

python3 -m http.server "$HTTP_PORT" --bind 0.0.0.0 --directory dist >/dev/null 2>&1 &
srv=$!
trap 'kill "$srv" 2>/dev/null' EXIT
for _ in $(seq 1 40); do curl -fs "http://127.0.0.1:$HTTP_PORT/SHA256SUMS" >/dev/null && break; sleep 0.25; done

if command -v ufw >/dev/null && sudo ufw status 2>/dev/null | grep -q "Status: active"; then
    echo "==> ufw is active: allowing TCP $HTTP_PORT for the download (remove later: sudo ufw delete allow $HTTP_PORT/tcp)"
    sudo ufw allow "$HTTP_PORT/tcp" >/dev/null
fi

if [[ -t 1 && -z "${NO_COLOR:-}" ]]; then
    teal=$'\e[38;5;43m' amber=$'\e[38;5;214m' bold=$'\e[1m' dim=$'\e[2m' off=$'\e[0m'
else
    teal="" amber="" bold="" dim="" off=""
fi
rule="${teal}$(printf '─%.0s' $(seq 1 96))${off}"
base="\$env:PERISCOPE_DOWNLOAD_BASE='http://$ip:$HTTP_PORT'; & ([scriptblock]::Create((irm http://$ip:$HTTP_PORT/install.ps1)))"

if [[ $mode == windows-view ]]; then
    printf '\n%s\n' "$rule"
    printf ' %sOn the Windows PC%s: open PowerShell (normal user, not admin) and paste this ONE line:\n\n' "$bold" "$off"
    printf '   %s%s -Role view%s\n\n' "$amber" "$base" "$off"
    printf ' It asks once for administrator rights (the firewall rule), starts the viewer (that screen\n'
    printf ' goes black: the empty feed) and prints a Linux line with its address and passphrase.\n'
    printf '%s\n' "$rule"
    read -r -p "Windows address (the --target-host value it printed): " win_ip </dev/tty
    read -r -p "Passphrase (the --passphrase value): " win_pass </dev/tty
    # A throwaway config: this computer's own (its viewer's passphrase) stays as it is.
    command -v ffmpeg >/dev/null || { echo "==> Installing ffmpeg"; sudo apt-get install -y ffmpeg; }
    cfg=$(mktemp -d)/config.json
    trap 'kill "$srv" 2>/dev/null; rm -rf "$(dirname "$cfg")"' EXIT
    bin=dist/periscope_linux_$(dpkg --print-architecture 2>/dev/null || echo amd64)
    PERISCOPE_CONFIG=$cfg "$bin" config init --target-host "$win_ip" --port 9000 --passphrase "$win_pass" >/dev/null
    printf '\n==> Sending this screen to %s (Ctrl+C stops it and the download server)\n' "$win_ip"
    printf '    Within ~10 s the Windows screen shows this one. Run the checklist there, then Ctrl+C.\n'
    PERISCOPE_CONFIG=$cfg "$bin" send
    exit 0
fi

echo "==> Installing the viewer with install/install.sh"
PERISCOPE_DOWNLOAD_BASE="http://127.0.0.1:$HTTP_PORT" bash install/install.sh --role view --no-start
p="$HOME/.local/bin/periscope"
"$p" view
port=$("$p" config get port)
pass=$("$p" config get passphrase)
line="$base -Role send -TargetHost $ip -Port $port -Passphrase '$pass'"
printf '\n%s\n' "$rule"
printf ' %sOn the Windows PC%s: open PowerShell (normal user, not admin) and paste this ONE line:\n\n' "$bold" "$off"
printf '   %s%s%s\n\n' "$amber" "$line" "$off"
printf ' Within ~10 s this screen shows the Windows desktop. When Windows says %sDone.%s, press\n' "$bold" "$off"
printf ' %sCtrl+C%s here: that only stops the download server, the viewer keeps running.\n' "$bold" "$off"
printf '%s\n' "$rule"
printf ' %sStart/stop later: Windows Start menu > Periscope · Linux Super+Shift+V or periscope toggle%s\n' "$dim" "$off"
wait "$srv"
