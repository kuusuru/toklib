#!/data/data/com.termux/files/usr/bin/bash
# TokLib on Termux (Android arm64, e.g. Huawei Nova 8i). No Docker, no Chromium.
# One-time: pkg install golang ; then run this script.
set -euo pipefail
cd "$(dirname "$0")/../src"

export TOKLIB_ADDR="${TOKLIB_ADDR:-127.0.0.1:8787}"
export TOKLIB_DATA_DIR="${TOKLIB_DATA_DIR:-$HOME/.toklib}"
mkdir -p "$TOKLIB_DATA_DIR"

# Pure-Go static build (embedded SQLite, no CGO). ~1 min on a phone.
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$HOME/toklib" .

# Keep Wi-Fi + CPU awake while browsing. Release later with: termux-wake-unlock
command -v termux-wake-lock >/dev/null && termux-wake-lock || true

echo "TokLib listening on $TOKLIB_ADDR (data: $TOKLIB_DATA_DIR)"
echo "Phone browser: open http://$TOKLIB_ADDR/ in Chrome, then Menu > Add to Home screen."
echo "For a full-screen installable PWA over HTTPS from your laptop, expose it only over Tailscale:"
echo "  tailscale serve --bg 8787        # or a Cloudflare Tunnel; never a raw public origin port"
echo
echo "Background daemon alternative (termux-services): pkg install termux-services; sv-enable toklib (after placing a run script in \$PREFIX/var/service/toklib/run)"
exec "$HOME/toklib"
