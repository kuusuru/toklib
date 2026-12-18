#!/usr/bin/env bash
# Minimal VPS build + install instructions (systemd or Docker). Never opens a public origin port:
# keep TOKLIB_ADDR on 127.0.0.1 and publish through Tailscale Serve or a Cloudflare Tunnel.
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== build static binaries (arm64 + amd64) =="
CGO_ENABLED=0 go build -C src -trimpath -ldflags "-s -w" -o ../bin/toklib-linux-arm64 .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -C src -trimpath -ldflags "-s -w" -o ../bin/toklib-linux-amd64 .

echo
echo "== live feed collector (see deploy/COLLECTOR.md) =="
cat <<'EOS'
  Needs Node 20+, Chromium and the bundled collector:
    sudo apt-get install -y nodejs npm chromium fonts-liberation
    sudo mkdir -p /opt/toklib/collector
    sudo cp -r src/collector/collect.js src/collector/package.json /opt/toklib/collector/
    cd /opt/toklib/collector && sudo npm install --omit=dev
  Env: TOKLIB_COLLECTOR=/opt/toklib/collector/collect.js TOKLIB_CHROME=/usr/bin/chromium
  Then run: python3 harness/verify_feed.py /usr/local/bin/toklib
EOS

echo
echo "== systemd unit (copy deploy/toklib.service to /etc/systemd/system/toklib.service) =="
cat deploy/toklib.service

echo
echo "== enable =="
cat <<'EOS'
  sudo useradd --system --home /var/lib/toklib --create-home toklib
  sudo cp bin/toklib-linux-arm64 /usr/local/bin/toklib
  sudo cp deploy/toklib.service /etc/systemd/system/
  sudo install -d -o toklib -g toklib /etc/toklib
  sudo cp .env.example /etc/toklib/toklib.env   # edit values; never commit real proxy credentials
  sudo systemctl daemon-reload && sudo systemctl enable --now toklib
  # reach it only through a tunnel:
  #   tailscale serve --bg 8787
  #   or configure a Cloudflare Tunnel ingress to http://127.0.0.1:8787
EOS
