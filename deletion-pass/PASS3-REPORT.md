# Deletion & simplification pass 3 — 16 Dec 2026

Scope: `browser.go`, `login.go`, `prebuf.go`, `singleflight.go`, `collector/collect.js`, and the
modified Go files. Counted with `harness/loc.py` (non-comment Go lines) and a non-comment line count
for the collector JS.

## LOC delta

| Measure | Before cleanup | After cleanup | Delta |
|---|---:|---:|---:|
| Production Go (`src/*.go`, non-comment) | 3,634 | 3,615 | **−19 (−0.52%)** |
| Collector `collect.js` (non-comment code lines) | 337 | 337 | 0 |
| Tests (`*_test.go` non-comment) | 1,658 | 1,684 | +26 (new tests) |

After the cleanup a final live hardening added per-row media cookie snapshots (+11 Go lines), so
the shipped production Go total is **3,626** non-comment lines (`src`, 12 prod files) and **1,684**
test lines across 30 tests. The earlier Pass 1 baseline was 2,164 production Go lines; Pass 2+3
added the browser collector, feed prefetch/buffer, RAM prebuffer, QR login and safety guards.

## What was removed or simplified

- `login.go`: deleted the unused `SessionDirIsPrivate` helper, its `filepath` import and `var _`.
- `model.go` / `service.go`: dropped unused `FeedPage.Playlists` field and assignment (series already
  carry playlists).
- `server.go`: dropped unused `LoginView.State` and `Expired` fields (template uses `StateLabel`).
- `prebuf.go`: removed unused `prebufEntry.at` timestamp; simplified the expired-URL retry condition.
- `browser.go`: `collectOnce` now builds one `exec.CommandContext` directly instead of building a
  command and re-wrapping it; worker response matching compares IDs in one branch.
- `collector/collect.js`: removed the dead `prefetch` response-capture branch (never used in pools)
  and the unused `pages` output field; removed unused `kept` field in `session_reset`. Net
  non-comment line delta is 0 after reformatting, but a whole response class and output field are gone.

## Steady-state RSS (final arm64 binary, warm home + next feed batch buffered, 09:16:59 UTC)

- Go server: **18.8 MB** (`VmRSS 19,272 kB`), same 19–20 MB class as Pass 1.
- Collector tree: **819.7 MB summed RSS** — Node worker 177.8 MB; six Chromium headless-shell
  processes 641.9 MB summed. Summed RSS double-counts shared pages, so this is an upper bound; it
  does mean the VPS should keep about 1 GB RAM headroom.
- After SIGTERM, `defer up.Close()` reaped the worker and Chromium: 0 `collect.js serve` or Chromium
  processes left.

Raw measurement: `benchmarks/pass3-rss.txt`.
