# TokLib — Deletion & Simplification Pass

Date: 16 Dec 2026. Method: `harness/loc.py` counts physical non-comment, non-blank production Go lines
(comments `//`, `/* */` and blank lines excluded; tests counted separately). Before = frozen v1 snapshot
(`deletion-pass/before.json`, copied to `/tmp/opencode/toklib/v1-src`), after = final `src/`
(`deletion-pass/after.json`).

## Result

**3,121 → 2,164 non-comment production Go LOC: 957 lines deleted (30.7%).** All 16 tests pass after the pass.

| File | Before | After | Removed |
|---|---:|---:|---:|
| upstream.go | 521 | 370 | 151 |
| extract.go | 586 | 343 | 243 |
| server.go | 400 | 305 | 95 |
| drama.go | 360 | 273 | 87 |
| service.go | 337 | 242 | 95 |
| model.go | 217 | 140 | 77 |
| store.go | 223 | 125 | 98 |
| media.go | 127 | 91 | 36 |
| range.go | 117 | 92 | 25 |
| config.go | 85 | 62 | 23 |
| main.go | 56 | 46 | 10 |
| softblock.go | 59 | 43 | 16 |
| web.go | 33 | 32 | 1 |
| **Total** | **3,121** | **2,164** | **957 (30.7%)** |

Test code: 1,110 → 1,091 lines (two assertions for the removed optional API/sidecar paths).

Reproduce: `python3 harness/loc.py src` (prints JSON + `PROD non-comment LOC`).

## What was genuinely removed

- **Redundant extraction layers:** two SSR walkers (`ssrWalk`, `findPlaylistIn`), a separate sidecar parser
  and duplicated media builders collapsed into one `scan()` plus shared `itemListFrom`, `firstOr`, `mediaRow`
  helpers. `asInt64` reuses `asString`; media/author/stat fallbacks moved to nil-safe map reads.
- **Speculative optional Tier-3 sidecar hook removed** (`sidecar()`, `ParseSidecarJSON`, `SIDECAR_URL`,
  `SIDECAR_TOKEN`): optional in the brief, unused by the PWA, and the pluggable fallback requirement stays
  satisfied by Tier 2 (`YTDLP_PATH` / `yt-dlp --proxy`). Re-adding it is a ~60-line isolated patch.
- **Service layer:** per-key singleflight map (`do`, `call`, `inflight`) removed; the two copy-pasted
  cache/refresh paths became one generic `cached[T]` helper; `creator-head` special cache removed.
- **Drama engine:** union-find (`dsu`, `find`, `union`) replaced by deterministic representative clustering;
  helper methods deduplicated.
- **Store:** separate `series` table and CRUD removed (series live in the same `cache` table), media `size`
  column and size-tracking removed (a 416 probe now supplies the missing `Content-Range: bytes */N`),
  `bookmarks` table unchanged.
- **Server:** unused `/api/resolve` and `/api/series` handlers removed, handler-level redundant
  `context.WithTimeout` wrappers removed (upstream request timeout/retry already bounds work), `Progress`
  and `Bookmark` decoded directly into their structs, `viewFromResult` condensed, unused `FeedView`/`SlideView`
  fields, `cfg` field, favicon route removed.
- **Upstream:** `hostPort`, `firstLine`, `sleep`, `tier1Video`/`tier1URL` merged into `tier1`, `FetchURL`
  collapsed to Tier 1, `FetchCreator` tier loop condensed, error-string plumbing removed.
- **Model/config/main:** `normCaption` + `unicode` walker inlined into `seriesID`; unused helpers
  (`cleanTags`, `SortVideosByTimeDesc`, `DedupeAcross`, `Cursor`/`HasMore`, `IsDrama`) removed; concurrency
  clamp simplified to `min(max(...))`; `onOff` helper replaced with `%v`.

## Honest limits of this pass

- No Go dependencies were removed: v1 already used only `utls`, `x/net` (SOCKS5), pure-Go `sqlite`
  (+ `rapid` in tests). Direct 4 / indirect 12 before and after.
- Binary size barely moved: 14,221,474 → 14,155,938 bytes (−65,536 B, −0.5%); most bytes are the Go runtime,
  pure-Go SQLite and the embedded CA/TLS tables, not code lines.
- Functionality kept: mobile Tier-1 video SSR, yt-dlp Tier-2 fallback, `UPSTREAM_PROXY` HTTP CONNECT +
  SOCKS5h, soft-block classifier, allowlist/ad stripping, numeric-ID dedupe, drama ordering/detection,
  playlist ingestion, range proxy (incl. 416 total probe), SQLite WAL cache/progress/bookmarks, PWA shell and
  every invariant test. The one dropped capability is the optional Tier-3 sidecar hook noted above.
