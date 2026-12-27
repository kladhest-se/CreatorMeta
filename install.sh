#!/usr/bin/env bash
# Install or upgrade from a trusted checkout. Verify yt-dlp separately.
set -euo pipefail
set +x
umask 077
fail() { echo "CreatorMeta: $*" >&2; exit 1; }
migrate=false
case "${1:-}" in
  -h|--help) echo "Usage: sudo ./install.sh [--non-interactive|--migrate-tubemeta]"; exit 0 ;;
  --migrate-tubemeta) migrate=true ;;
  ""|--non-interactive) ;;
  *) fail "Unknown option. See --help." ;;
esac
[[ $(uname -s) == Linux && -d /run/systemd/system ]] || fail "Requires Linux running systemd."
(( EUID == 0 )) || fail "Run sudo ./install.sh"
cd -- "$(dirname -- "$0")"
[[ -f go.mod && -f creatormeta.service ]] || fail "Run from a complete CreatorMeta checkout."
binary=/usr/local/bin/creatormeta
unit=/etc/systemd/system/creatormeta.service
settings=/etc/creatormeta-youtube.env
if ! "$migrate" && (systemctl is-active --quiet tubemeta.service || systemctl is-enabled --quiet tubemeta.service 2>/dev/null); then
  fail "TubeMeta uses the same port. Use --migrate-tubemeta to replace it."
fi
if "$migrate"; then
  [[ ! -e /var/lib/creatormeta/matches.json && ! -e /var/lib/private/creatormeta/matches.json ]] || fail "An existing CreatorMeta cache is present. Use the normal installer for upgrades."
  [[ -f /etc/systemd/system/tubemeta.service ]] || fail "Expected TubeMeta's systemd installation."
fi
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

find_go() {
  local candidate version
  for candidate in go go1.25 /usr/lib64/go/1.25/bin/go /usr/lib/go/1.25/bin/go; do
    version=$(GOTOOLCHAIN=local "$candidate" env GOVERSION 2>/dev/null) || continue
    if [[ $version =~ ^go1\.([0-9]+) ]] && (( BASH_REMATCH[1] >= 23 )); then
      compiler=$candidate
      return 0
    fi
  done
  return 1
}
packages=()
find_go || packages+=(go1.25)
command -v curl >/dev/null || packages+=(curl)
if (( ${#packages[@]} )); then
  command -v zypper >/dev/null || fail "Install Go 1.23+ and curl first."
  zypper --non-interactive install --no-recommends "${packages[@]}"
  find_go || fail "Go 1.23+ is required."
fi
echo "Building CreatorMeta from source..."
export CGO_ENABLED=0 GOTOOLCHAIN=local GOWORK=off
"$compiler" build -buildvcs=false -trimpath -o "$work/creatormeta" .

# A stable group keeps the helper accessible across DynamicUser UID changes.
tools=/opt/creatormeta/tools
[[ ! -L /opt/creatormeta && ! -L "$tools" ]] || fail "Refusing symlinked tools directory or parent."
if [[ ! -d /opt/creatormeta ]]; then
  install -d -m 0755 /opt/creatormeta
fi
getent group creatormeta-tools >/dev/null || groupadd --system creatormeta-tools
install -d -o root -g creatormeta-tools -m 2770 "$tools"
if command -v findmnt >/dev/null && findmnt -no OPTIONS -T "$tools" | grep -qw noexec; then
  echo "WARNING: $tools is on a noexec mount. yt-dlp will be unavailable." >&2
fi
echo "Managed yt-dlp: $tools/yt-dlp"

# Optional API key. Never put credentials on the command line.
if [[ ! -e $settings ]]; then
  if "$migrate" && [[ -f /etc/tubemeta-youtube.env ]]; then
    sed 's/^TUBEMETA_YTDLP=/CREATORMETA_YTDLP=/' /etc/tubemeta-youtube.env >"$work/env"
  else
    printf 'YOUTUBE_API_KEY=\n' >"$work/env"
  fi
  install -m 0600 "$work/env" "$settings"
fi
[[ -d /usr/local/bin ]] || install -d -m 0755 /usr/local/bin
install -m 0755 "$work/creatormeta" "$binary.new"
mv -fT "$binary.new" "$binary"
install -m 0644 creatormeta.service "$unit"
if "$migrate"; then
  systemctl stop tubemeta.service
  rollback() {
    if [[ $? != 0 ]]; then
      systemctl disable --now creatormeta.service || true
      systemctl enable --now tubemeta.service || true
    fi
    rm -rf -- "$work"
  }
  trap rollback EXIT
  if [[ -f /var/lib/tubemeta/matches.json ]]; then
    install -d -m 0700 /var/lib/private/creatormeta
    install -m 0600 /var/lib/tubemeta/matches.json /var/lib/private/creatormeta/
  fi
fi
systemctl daemon-reload
systemctl enable creatormeta.service
systemctl restart creatormeta.service
base=http://127.0.0.1:18476
for attempt in {1..15}; do
  if systemctl is-active --quiet creatormeta.service &&
     curl --noproxy '*' -fs --max-time 2 "$base/tv" | grep -q 'tv.plex.agents.custom.kladhest.tubemeta'; then
    if "$migrate"; then systemctl disable tubemeta.service; fi
    echo "CreatorMeta is running. Plex provider URL: $base/tv"
    echo "Optional YouTube key: sudoedit /etc/creatormeta-youtube.env then restart creatormeta"
    echo "Check provider mode: curl $base/health"
    exit 0
  fi
  sleep 1
done
fail "Provider did not respond. Run journalctl -u creatormeta -n 50."
