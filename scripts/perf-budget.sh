#!/usr/bin/env bash
# Performance budget gate for TokLib.
#
#   scripts/perf-budget.sh              static budgets (offline, hard gate)
#   scripts/perf-budget.sh --build      rebuild the hub from ui/ first
#   scripts/perf-budget.sh --gtmetrix   also run the live GTmetrix gate (needs GTMETRIX_API_KEY)
#
# Static budgets live in src/perf_budget_test.go and are enforced by `go test`:
#   shell (index + app.css + app.js + manifest + sw.js)  < 45,056 B gzip
#   hub first paint (hub.js + static chunks)            <= 86,016 B gzip
#   hub.css <= 8,192 B   app.js <= 40,960 B   app.css <= 12,288 B
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BUILD=0
GTMETRIX=0
for arg in "$@"; do
  case "$arg" in
    --build) BUILD=1 ;;
    --gtmetrix) GTMETRIX=1 ;;
    -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
    *) echo "unknown option: $arg" >&2; exit 2 ;;
  esac
done

if [ "$BUILD" = 1 ]; then
  echo "== rebuilding hub from ui/ =="
  (cd "$ROOT/ui" && node build.mjs)
fi

echo "== static budgets =="
OUT=$(cd "$ROOT/src" && go test -count=1 -run 'TestPerfBudget' -v ./... 2>&1) || {
  echo "$OUT" | grep -E 'perf-budget|budget|FAIL' || true
  echo "static budget gate FAIL"
  exit 1
}
echo "$OUT" | grep -oE 'perf-budget [a-z0-9.-]+ value=[0-9]+( budget=[0-9]+)?' | sed 's/^/  /'
LINES=$(echo "$OUT" | grep -c 'perf-budget')
if [ "$LINES" -lt 8 ]; then
  echo "expected the budget tests to report at least 8 values, got $LINES" >&2
  exit 1
fi
echo "static budget gate pass"

if [ "$GTMETRIX" = 1 ]; then
  echo "== gtmetrix gate =="
  if [ -n "${GTMETRIX_REPORT:-}" ]; then
    python3 "$ROOT/scripts/gtmetrix_gate.py" --report "$GTMETRIX_REPORT"
  else
    python3 "$ROOT/scripts/gtmetrix_gate.py"
  fi
else
  echo "gtmetrix gate not run (pass --gtmetrix; budgets LCP<=2500ms TBT<=200ms CLS<=0.1 score>=80)"
fi
