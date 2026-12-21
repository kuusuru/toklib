#!/usr/bin/env bash
# Build TokLib as a single static binary (pure Go, CGO_ENABLED=0).
set -euo pipefail
cd "$(dirname "$0")/../src"
out="${1:-../bin/toklib}"
mkdir -p "$(dirname "$out")"
commit=$(git rev-parse --short=12 HEAD 2>/dev/null || echo dev)
built=$(date -u +%Y-%m-%dT%H:%M:%SZ)
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.commitSHA=$commit -X main.builtAt=$built" -o "$out" .
echo "built $out (commit $commit)"
ls -l "$out"
