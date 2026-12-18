# TokLib — specification and invariant model (Phase 1)

Date: 15 Dec 2026. Status: Phase 1 artifact, written before feature code.

## Build environment finding (recorded, verified this turn)

- Host `sentinel`: Linux 7.0.0 aarch64, 4 cores, ~14 GB disk free, Go 1.22.2 present (toolchain auto-upgraded to
  Go 1.26.0 from proxy.golang.org for current deps), `gcc` present, `yt-dlp 2026.08.19` present, `cargo`/`rustc`
  **not installed** anywhere on this host.
- TikTok reachability from this datacenter IP: desktop-browser requests to `www.tiktok.com` return **HTTP 200
  with a small WAF JS challenge** ("Please wait...", `wafchallengeid`, `slardar_us_waf`) on home, profile and video
  URLs. The **mobile iPhone user-agent** path returns real SSR (`__UNIVERSAL_DATA_FOR_REHYDRATION__`,
  `webapp.reflow.video.detail`, 465 KB) on video pages and `webapp.user-detail` (238 KB) on profile pages; the
  media CDN URL served `206 Partial Content`, `video/mp4`, `content-range: bytes 0-1/3288875` when fetched with the
  same fresh mobile cookie jar and `Range: bytes=0-1`.
- Decision (permitted by the brief: "Fallback: Go `net/http` + `utls` + `rapid` if Android/Termux cross-compilation
  hits native-lib friction"): TokLib is implemented in **pure Go** (`net/http` stdlib + `utls` TLS
  fingerprint + pure-Go `modernc.org/sqlite`, no CGO) because no Rust toolchain exists on this host and an ARM64
  Android/Termux target is the primary platform. Single static binary, cross-compiles for `android/arm64`.

## Canonical domain allowlists (unmapped upstream fields are discarded at the boundary)

| Struct | Fields kept | Everything else |
|---|---|---|
| `Creator` | `id`, `handle`, `nickname`, `avatar` (local route only), `verified`, `followers` | dropped |
| `Video` | `id` (numeric), `creator`, `caption` (URL-stripped), `created_at`, `duration`, `width`, `height`, `stats{likes,comments,shares,plays}`, `cover` (local route), `play` (local route) | dropped |
| `DramaSeries` | `id`, `handle`, `title`, `total`, `source` (`playlist`/`detected`), ordered `parts` | dropped |
| `Part` | `number`, `final`, `total`, `label`, `video` | dropped |
| `FeedPage` | `creator`, `videos`, `series`, `cursor`, `has_more`, `note` | dropped |
| `ProxyStream` (server-only row) | `key`, upstream `url`, `kind`, `content_type`, `video_id` | never serialised to client |

## Explicit invariants

1. **Zero-leak privacy.** The browser/PWA never requests `tiktok.com`, `tiktokcdn.com`, `bytedance.com`, or any
   third-party analytics/CDN host. Every media/thumbnail/avatar URL sent to the client is a local route
   (`/s/v/<videoID>`, `/s/c/<videoID>`, `/s/a/<handle>`); upstream URLs live only in the server's SQLite `media`
   table. Every response carries exactly:
   `Content-Security-Policy: default-src 'self'; media-src 'self' blob:; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'`.
   Free-text fields (captions, nicknames, titles, labels) are URL-stripped at ingestion; HTML is auto-escaped by
   `html/template`; JSON is produced only from the allowlisted structs.
2. **Zero-ad / zero-slop.** Sponsored posts, ads, TikTok Shop tags/overlays, LIVE rooms, app-install nags and
   login walls are removed at the ingestion boundary by the allowlist mapper, never hidden with CSS. Items with any
   ad/sponsor/live flag are dropped; shop/product anchors, commerce `textExtra` entries and stickers are never
   mapped; only allowlisted fields reach the domain struct.
3. **Soft-block and deduplication.**
   - A response is a soft-block if status is 429/403-challenge or the body carries any challenge marker
     (`Please wait...`, `wafchallengeid`, `waforiginalreid`, `slardar_us_waf`, `captcha`, `verify to continue`,
     `Access Denied`, JSON `statusCode 10201`) or is an empty 200 body where SSR data was expected. A soft-block is
     never returned as a valid empty feed and never overwrites a cached good entry. Stale-while-revalidate serves
     the last good copy instead.
   - A video's canonical ID is its numeric `id` string (`^[0-9]{5,25}$`); IDs derived from URLs/query strings are
     rejected. Every merge across feed/playlist/profile pages deduplicates by canonical numeric ID, first
     occurrence wins, no drops of distinct IDs.
4. **Drama continuity.** `ParsePartToken` recognises `Part N`, `Pt N`, `Pt. N`, `P.N`, `Ep N`, `Episode N`, `E N`,
   `#partN`, `N/M`, `Part 1 of 12`, Roman numerals (`Part IV`), and `Final`/`Finale`/`The End` (terminal).
   Ordering is strict ascending part number with terminal finals last, tie-break `created_at` then numeric ID;
   duplicate video IDs are removed; no distinct video is dropped; ordering is deterministic and idempotent under
   input permutation. Multi-part grouping without playlists clusters same-creator videos by part-token presence
   plus normalised caption similarity; output series are sorted deterministically.
5. **Stream integrity.** `/s/...` proxies upstream bytes with full `Range` / `206 Partial Content` passthrough:
   single ranges (`bytes=0-1`, `bytes=500-`, `bytes=-500`) forward verbatim; responses preserve exact
   `Content-Length`, `Content-Range`, `Accept-Ranges: bytes`, and MP4/image MIME types. Malformed ranges are
   ignored (full 200 per RFC 9110); unsatisfiable ranges surface `416` with `Content-Range: bytes */<len>`;
   multi-range requests are answered with the full representation (200), which RFC 9110 permits, never a
   truncated or mislabelled body. Byte-range arithmetic (`ResolveRange`) is property-tested on arbitrary headers.
6. **Seamless PWA scroll and audio.** Manifest `display: standalone`, `orientation: portrait`, dark theme, PNG
   icons; viewport `viewport-fit=cover`; CSS `100dvh`, `scroll-snap-type: y mandatory`, `scroll-snap-stop: always`,
   safe-area insets; `<video playsinline>` inside a recycled 3-element pool (prev/current/next only attached);
   a single user tap unlocks unmuted playback and the same already-unlocked pool element is reused for every
   swipe, so audio is never re-muted. Service worker caches only the app shell and bypasses `/s/` and `/api/`.
   App-shell payload (HTML+CSS+JS+manifest+SW) is **< 40 KB gzipped**.

## Implicit invariants (found by attack, locked as tests)

7. **Bounded adversarial input.** Mutated/corrupt-up-to-random JSON/HTML never panics, never loops unboundedly
   (walk depth ≤ 24, node budget, body size cap 8 MiB), and yields either a valid allowlisted result or an error.
8. **No numeric-ID precision loss.** SSR JSON is decoded with `json.Decoder.UseNumber()`; IDs are never parsed
   through float64 (TikTok IDs exceed 2^53 in some payloads).
9. **Cache honesty.** Only successful, classified-good extractions are written to `feed_cache`; soft-blocks,
   parse failures and empty challenges never write or overwrite. Metadata TTL is short (10 min default) with
   stale-while-revalidate; media URLs are refreshed once on upstream 401/403/410.
10. **Rate-limit shield.** Maximum 2 concurrent upstream fetches (bounded semaphore), minimum inter-request
    pacing with jitter, exponential backoff with cap on soft-block/5xx, request timeout bounded by context.
11. **Secrets.** Proxy credentials, sidecar tokens, and any `.env` value are read only from environment variables;
    no credential is ever logged, serialised, embedded in HTML/JS, or committed. `.env.example` holds empty names.
12. **No external URL survives in output.** Every rendered HTML/JSON/JS/CSS byte served to the client matches a
    URL-leak fuzz gate: no `http://`, `https://`, protocol-relative `//host`, `www.`, or known ByteDance host
    appears in any response body (media bytes excepted).

## Verification map

- `src/*_test.go`: unit + `rapid` property tests for 1–12.
- `harness/verify_live.py` (or Go harness): live smoke against real TikTok mobile pages, range probe
  (`bytes=0-1`), local CONNECT proxy (`UPSTREAM_PROXY`) pass, soft-block classification on the desktop WAF page.
- `harness/audit.py`: network/HTML/CSP/manifest/SW/gzip-size audit over the running binary.
- `PROOF.md`: captured command output, byte sizes, timings, RAM.

---

## Second pass — live feed, collector and dramas (16 Dec 2026)

Additional invariants locked by `browser_test.go` and `harness/verify_feed.py`:

- **F1 — Collector output is untrusted input.** Collector stdout is size-capped (8 MB), parsed with
  `UseNumber`, and mapped only through `MapItem`; unknown fields and URLs never reach the client, and the
  browser session cookies/UA stay server-side (never serialised).
- **F2 — One browser at a time, always reaped.** A single-slot semaphore serialises collector runs; the
  child runs in its own process group and is SIGKILLed with its group on timeout/cancel; `WaitDelay` caps
  pipe drain at 3 s. Collector prints JSON only after closing the browser and never calls `process.exit`
  before stdout flushes.
- **F3 — Ads and LIVE posts never enter the feed DOM.** Home `/` and `/api/feed` use the same `adSignal`
  filter as creator/SSR paths (`TestLiveCapturedAdItemDropped` + `TestCollectorMappingAdDropAndSession`).
- **F4 — Feed batches are deduped and exclude-aware.** `/api/feed?exclude=` accepts at most 300 canonical
  IDs; excluded IDs never reappear; client skips invalid local routes and duplicate IDs; the PWA stops
  asking after repeated empty/failed batches.
- **F5 — First-page feed cache is short and bounded.** In-memory cache of the first `/` batch only, TTL
  `TOKLIB_FEED_TTL` (default 3 min); `refresh` batches are never cached; media rows and video metadata are
  persisted so playback/API resolves stay fast.
- **F6 — Session headers are scoped.** Cookies are sent only on `OpenMedia` requests (not on SSR page
  requests, not to the client) and only for `tiktok.com` domains from the collector, expiring after 45 min.
- **F7 — Profile limits are surfaced, not bypassed.** Failed collector profile runs (empty body, 403,
  timeout) fall back to existing SSR/yt-dlp paths and show a plain try-again note; no alternate endpoint,
  login or signature workaround is attempted in Go.
- **F8 — Ads-free means ad insertion is not run and ad items are filtered.** Paid Series and ad-unlock
  gates are not accessed or bypassed; ads baked into a creator's own upload are out of scope.

---

## Pass 3 — stalls, prefetch, playlists, paid guard, QR login (16 Dec 2026)

- **P3-1 Direct-first media with cookie snapshot.** A media row stores the browser cookie header from
  the batch that signed its URL; media fetch tries the direct CDN client first (when `TOKLIB_MEDIA_DIRECT`
  and `UPSTREAM_PROXY` are set), falls back to the proxy only on 401/403/410/transport error.
  (`TestPerRowMediaCookiePersists`, live cold TTFB < 1 s.)
- **P3-2 Bounded RAM prebuffer.** Only the first `TOKLIB_PREBUF_BYTES` (default 1 MiB) of at most
  `TOKLIB_PREBUF_ENTRIES` (default 4) videos are kept; FIFO eviction; prefix ranges served from RAM
  only when fully covered, suffix/unsatisfiable ranges keep exact 206/416 semantics; paid videos are
  never prefetched. (`TestPrebufRange`, live prefetched swipe < 100 ms.)
- **P3-3 One collector at a time, user requests never wait on a cold browser twice.** Warm worker
  single-flight + one-batch queue; concurrent feed calls share one collector run; profile calls
  singleflight per handle; startup warm; cache refresh after TTL/2; fallback to one-shot if worker fails.
  (`TestSingleflightCoalesces`, `TestHomeFeedCacheAndExclude`.)
- **P3-4 Paid/locked episodes are shown, never streamed or bypassed.** `paidSignal` flags mean
  `Video.Paid=true`, no video media row, empty play route, and a `Paid episode — skipped` template row;
  ordering keeps gaps (`Part 21` absent) intact; no alternate endpoint or signature is attempted.
  (`TestPaidEpisodeGuardAndQueue`, `TestPropertySeriesOrderAndPaid`.)
- **P3-5 Playlists outrank detected clusters; backfill is bounded.** Playlist series merge first and
  drop overlapping detections; `NeedsEarlier` is true only for detected queues whose lowest part > 1
  with hasMore; deep profile collection is capped (4 pages) and playlist queues never ask for backfill.
  (`TestSeriesMergePlaylistsAndBackfill`, `TestCollectorResultPlaylistsMapped`.)
- **P3-6 QR session secrets stay server-side.** Login cookies only live in the `0700` persistent
  profile directory; API responses expose state strings only; `/login/qr.png` is a screenshot canvas
  PNG; state file 0600; serving pages contain zero third-party URLs and CSP `connect-src 'self'`.
- **P3-7 Stale session detection + clean reset + anonymous fallback.** Active session returning empty
  items/auth expiry → `session_reset` keeps auth cookies only and wipes guest cookies + tiktok.com
  origin storage → retry once → still failing: state `expired` persisted 0600, anonymous feed served,
  UI badge `Session expired — re-scan QR`. (`TestStaleSessionStateMachineAndWorker`, live 08:56 UTC.)
