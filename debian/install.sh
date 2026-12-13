#!/bin/sh
# One-shot install for Debian 13.
# Usage: sudo bash debian/install.sh
set -eu

if [ "$(id -u)" -ne 0 ]; then
  echo "run as root: sudo bash debian/install.sh" >&2
  exit 1
fi

cd "$(dirname "$0")/.."

command -v go >/dev/null 2>&1 || { echo "install go first: apt install golang-go" >&2; exit 1; }

echo "== build"
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/claude-cage-linux-amd64 ./cmd/claude-cage

echo "== install binaries"
install -d /usr/local/bin /etc/claude-cage /var/lib/claude-cage /var/log/claude-cage
install -m 0755 bin/claude-cage-linux-amd64 /usr/local/bin/claude-cage
install -m 0755 examples/start-with-resume.sh /usr/local/bin/start-with-resume.sh

if [ ! -f /etc/claude-cage/config.json ]; then
  install -m 0644 examples/config.json /etc/claude-cage/config.json
  echo "created /etc/claude-cage/config.json — edit it (chat log path, regions, vpn)"
fi

echo "== systemd unit"
install -m 0644 debian/claude-cage.service /etc/systemd/system/claude-cage.service
systemctl daemon-reload

echo
echo "next steps:"
echo "  1) edit /etc/claude-cage/config.json"
echo "  2) claude-cage doctor -config /etc/claude-cage/config.json"
echo "  3) systemctl enable --now claude-cage"
echo "  4) journalctl -u claude-cage -f   (и state/journal.jsonl)"
