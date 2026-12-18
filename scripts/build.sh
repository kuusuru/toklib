#!/usr/bin/env bash
# Build TokLib as a single static binary (pure Go, CGO_ENABLED=0).
set -euo pipefail
cd "$(dirname "$0")/../src"
out="${1:-../bin/toklib}"
mkdir -p "$(dirname "$out")"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$out" .
echo "built $out"
ls -l "$out"
