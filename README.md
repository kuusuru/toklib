# TokLib

Self-hosted, private, ad-free Progressive Web App front end for TikTok, built for Android/Termux (Huawei
Nova 8i class, aarch64) and a VPS with a residential proxy. One static Go binary, embedded SQLite (WAL),
zero JS frameworks, server-rendered HTML + lean native CSS + minimal vanilla JS. A bundled headless-Chromium
collector (`src/collector/collect.js`) supplies the live For You feed and creator/drama pages.

## Status (16 Dec 2026, second pass)

Working prototype proven on sentinel through the phone residential proxy (`UPSTREAM_PROXY`);
**deployment on the VPS behind a Cloudflare Tunnel is with Tariq** (see `deploy/COLLECTOR.md`). Evidence:
[PROOF.md](PROOF.md), summary: [REPORT.md](REPORT.md), invariants: [INVARIANTS.md](INVARIANTS.md),
deletion pass: [deletion-pass/REPORT.md](deletion-pass/REPORT.md), state: [STATE.md](STATE.md).

- 22/22 Go tests pass (0 fail, 0 skip), including the original 10 `rapid` property suites and 6 new
  collector/feed tests; earlier live audit 26/26 pass.
- **Live feed:** `/` renders 12–14 ad-filtered For You slides from a real headless-Chromium session through
  the residential proxy; infinite scroll fetch appends a fresh ad-filtered batch (8 more unique slides in
  the browser test); headless PWA check: 13 → 21 unique slides, tap-to-play state set, 0 console errors.
- **Live dramas:** creator profile `@ch1n3s3drama` loaded 30 live items via the browser collector; TokLib
  detected a drama queue (11 parts, labelled Part 19–30) and `/series/{id}` rendered them in ascending
  order; episode Range `206` MP4. Real ad item captured from `/foryou` is dropped by the ingestion filter
  (`TestLiveCapturedAdItemDropped`).
- Media proxy returns exact `206` for feed video and episode range requests and `416` with
  `Content-Range: bytes */<total>`; covers 200 image/jpeg. Warm video requests 0.01–0.1 s after the first
  proxy connection (first request over the phone proxy took ~15 s).
- Production Go (first pass): 3,121 → 2,164 non-comment LOC before the feed pass.

## Pass 3 (16 Dec 2026, latest)

- Root cause of the 15 s cold-video stall: Every Proxy's first CONNECT to a new CDN host (15.08 s in
  `dialRaw`), not Go or TikTok. CDN media now goes **direct from the host** with phone-proxy fallback;
  cold `Range 0-1023` TTFB is **50–69 ms**; the next two slides' first 1 MB are prebuffered in RAM
  (`/api/prefetch/{id}`) so prefetched swipes answer in **1–2 ms**.
- A warm collector worker (`collect.js serve`) keeps one Chromium alive, creates a fresh context per
  request, blocks heavy/third-party assets, and prefetches the next feed batch after the home feed;
  warm `/` is **33–52 ms TTFB** and `/api/feed` from the buffer is **~3 ms**.
- Dramas: Watch Full Drama links on creator slides, playlist/collection capture, bounded deep backfill
  (Load earlier parts; live 18→27 parts on one queue), live Part 1–3 queue streaming 206, and a
  paid/locked guard that renders `Paid episode — skipped` without streaming or bypassing.
- QR login: `/login` shows a live TikTok QR PNG (persistent profile dir 0700); `/api/login/status`
  drives the Signed in badge; stale sessions reset cleanly and fall back to anonymous with a
  `Session expired — re-scan QR` badge. The QR scan itself needs Mikaeel on the deployed tunnel.
- Audits: **30/30 Go tests**, `verify_live.py` **26/26**, `verify_feed.py` **21/21**; second deletion
  pass −19 prod Go LOC (−0.52%, final 3,626 after cookie hardening); RSS: Go 18.8 MB, collector tree
  819.7 MB summed (upper bound). Full evidence in [PROOF.md](PROOF.md) §7 and
  `deletion-pass/PASS3-REPORT.md`; deploy steps in `deploy/COLLECTOR.md`.

## Pass 7 (17 Dec 2026, session import + session-aware video resolver)

- **Copied session, no re-authentication.** The worker can take a signed-in browser's TikTok cookies
  once: drop a Playwright cookie export at `$TOKLIB_PROFILE_DIR/session-import.json` (0600, service
  user) and start TokLib. Startup hands the cookies to worker 0 (`session_import`), writes them into
  the persistent profile, removes the file, and marks the login active. No password, QR or env change.
  Missing files are ignored; invalid files or imports without a TikTok login are logged (never the
  cookie values) and left in place.
- **Login-gated drama links now play.** `FetchVideo` still tries the fast Tier 1 mobile page first,
  then, when signed in, loads the video page in the persistent collector context (`mode=video`,
  `useSession=1`) and reads the video's `itemStruct` (with playable media) from
  `__UNIVERSAL_DATA_FOR_REHYDRATION__`. Logged-out requests never touch the session worker. Paid or
  locked episodes stay marked paid and are never streamed.
- Binaries arm64 `0bed07b1…b78e1`, amd64 `c4b42f17…ec62c`; collect.js sha256 `84ce20f4…78546`.
- **Hotfix 17 Dec (single-video isAd drama):** TikTok sets `isAd:true` on a real organic drama
  episode's single-video `itemStruct` even though it carries `dramaInfo` and playable
  `playAddr`/`downloadAddr`. `MapVideoItem` now allows that lone `isAd` signal only in collector
  `mode=video`; feed/profile ad dropping is unchanged, other ad/live signals still drop, and
  paid/locked items still map as Paid and never stream. Arm64 binary `dd5c9ec4…acec0`, amd64
  `d5477b9c…1d11`; collect.js unchanged `84ce20f4…78546`.

## Pass 8 Stage 1 (17 Dec 2026, drama episode selector)

- **Real episode data, signed-in only.** Single-video `itemStruct` drama metadata (`dramaID`,
  `dramaName`, `numVideos`, `VideoData.EpisodeNumber`) is mapped onto the video. The collector adds
  `mode=episodes`, which loads the TikTok video origin in the persistent signed-in profile and calls
  `/api/drama/episode/item_list/` (dramaID, cursor, count 29, aid 1988) page by page inside the page
  context, producing an ordered `DramaSeries` for all 116 episodes of "My GOD Only Says Yes". Partial
  or failed pages return only real fetched items with a retry note and 60-second partial cache;
  logged-out requests never touch worker 0.
- **Episodes bottom sheet + Next.** Drama video pages show visible `Episodes` and `Next` controls.
  The sheet lists every numbered episode, highlights the current one (`aria-current="true"`), shows
  paid/locked episodes disabled and marked `Paid` (never playable), and supports Retry for partial
  failures. Selecting a free episode jumps within a series page or opens its cached single-video
  page immediately. `GET /api/episodes/{videoId}` serves the cached series; episode videos and their
  media rows are cached on fetch and resume on `/resolve` from cache. Feed/profile ad dropping,
  paid guards and Pass 7b playback remain unchanged.
- Binaries arm64 `811653f4…c865`, amd64 `48aed670…b998d`; collect.js sha256 `725ca3f9…0af99`.
- **Stage 2 built + gate fixes (17 Dec 12:25 SAST, Tariq gate pending):** signed-in collector gains worker
  `mode=dramas` (`captureDramas`: real `/api/drama/theme/drama_list/`, `/api/drama/filter/category_list/`,
  `/api/drama/detail/`, `/api/drama/recommend/drama_list/`, `/api/search/general/full/`) with compact
  allowlisted payloads, the same one-retry navigation-race handling as episodes, and session cookies
  kept server-side for local cover proxy `/s/d/{id}`. New dark mobile pages: `/discover` (Popular
  theme 10, New theme 9, Ranking theme 7 with real rank order/updated time, Categories from real
  filter categories, real search results; only returned badges HOT/NEW/LIMITED FREE, episode count
  and view count), `/drama/{id}` (real hero/description/themes/views, Play/Continue, My List toggle,
  Share, creator link, full episode grid with paid episodes locked and disabled, real More like
  this), `/watch/{id}` (full dark portrait player with back, creator, Episodes sheet, Share, My
  List, next episode or locked-skip message, scrubber with times, speed, mute, play/pause,
  end-of-video Up next plus real recommended dramas, progress save/resume) and `/mylist` (saved
  dramas, creators/queues and continue watching). Unexposed rating/year/seasons/download are omitted;
  service worker cache bumped to v3. Real signed-in captures confirmed all five endpoints and the
  29-drama recommend list; `/api/related/item_list/` returned empty 200 so end-of-video suggestions
  use real recommend/drama_list plus the real next episode. Pasted single-video links
  (`/resolve?url=...`) now `302` straight to `/watch/{id}` (preserving a valid `?t=<ms>` start
  offset); paid links redirect to the locked `/watch/{id}` page with no `<video>` or `/s/v/` route.
  Creator and series `/resolve` flows and all APIs are unchanged. The watch Episodes sheet also
  renders a scrollable "More dramas" strip below the episode grid from the same real
  recommend/drama_list suggestions (cover if returned, title, EP label, `/drama/{id}` link; omitted
  when suggestions are empty). **Cache/PWA hardening (17 Dec 15:52 SAST):** embedded asset responses
  send `Cache-Control: no-cache` with a content SHA-256 ETag (`If-None-Match` → 304), and every page
  references content-versioned `/static/app.css?v=<12hex>` / `/static/app.js?v=<12hex>` links
  derived from a SHA-256 of all embedded web files. `/sw.js` injects that hash into
  `const CACHE = 'toklib-shell-v4-<hash>'` (at that build `toklib-shell-v4-27bc24059ab0`), installs with
  `cache: 'reload'` fresh shell fetches, deletes old caches on activate, and serves static shell
  requests network-first with `cache: 'no-cache'` and cached offline fallback ignoring `?v=`
  queries (media/API still bypass the SW; navigation keeps its network-first offline fallback).
  `/discover` cards are plain `<a class="dramacard" href="/drama/{id}">` anchors with no inline JS
  or overlay. Arm64 binary `68b6dc2e…8627`, amd64 `cdf4562e…8240`; collect.js `3838eb14…fd9d`
  (unchanged; deploy binary + collect.js). Stage 2 tests + full suite **60/60 PASS** (new
  `src/web_cache_test.go`: content-hash cache version changes with CSS/sw.js edits, sw.js install
  reload + no-cache network-first + cache-name/ETag, static no-cache/ETag/304 + versioned links,
  Discover plain anchors/no overlay) plus headless mobile Playwright check (versioned assets,
  SW cache `toklib-shell-v4-27bc24059ab0` only, card tap under SW lands `/drama/...`, tap works
  with JavaScript disabled, offline fallback + versioned cached assets, zero JS errors; also the
  earlier pasted link `/watch/{id}?t=42000` + sheet check passed before the cache change).
  (Superseded by the 17 Dec 20:02 watch-gesture build below; use its hashes and cache version.)
- **Firefox watch player PiP/rail fix + next-episode preload + link prefetch (18 Dec 00:59 SAST,
  Tariq gate pending):** In Firefox the controls-less UA widget paints its native PiP toggle at the
  video's right edge, in the same vertical band as the Next rail button. `#watchVideo` now carries
  `controlslist="nopictureinpicture"`; `disablepictureinpicture` was deliberately **not** shipped
  because Firefox 157 then rejects `requestPictureInPicture` with `InvalidStateError`, which would
  remove PiP entirely instead of keeping it in the video context menu. Instead `.watchstage`
  reserves a `4.35rem` right lane, `.watchrail` gets `z-index:24; isolation:isolate;
  pointer-events:none` with buttons `pointer-events:auto`, so native chrome can never sit under a
  rail tap while PiP stays available. Verified in real Firefox (Playwright Firefox 157.0) at
  390x844, 1280x800, 1440x900 and 1920x1080: video-to-rail gap 10.3 px, all 15 rail hit points per
  size return rail descendants, Next navigates without opening PiP, and Creator/Episodes/Share/My
  List/Next each click correctly at 390 and 1280. Also added one-episode-ahead warmup at ~15%
  watched (2-byte Range GET to `/s/v/{next}` so M3 fills in the background, plus next-page HTML
  fetch; only for a real free `/watch/{id}` Next anchor, aborted on pagehide, never on the last
  episode or a locked Next) and hover/touch/focus page prefetch (same-origin drama/watch/series
  links only, 45 s dedupe, max 3 in flight, skipped on save-data/2g, never `/s/` media). Measured in
  Firefox: next-episode click-to-loadeddata wall p50 **563 → 244 ms** (p95 661 → 733 ms, one
  outlier), cold `loadeddata` ~400 ms vs preloaded ~115-150 ms; link-navigation wall p50 **274 →
  201 ms**, p95 **449 → 274 ms** over 12 navigations each, while `responseStart-requestStart`
  TTFB is 0-1 ms in both modes on localhost so it cannot discriminate locally (re-measure at the
  edge; `?noprefetch=1` turns prefetch off). New `src/prefetch_test.go` + `src/prefetch_node_test.js`
  (6 scheduler scenarios) and `src/watch_firefox_test.go`; full suite **95/95 PASS**.
- **Edge cache headers (18 Dec, Soren request; D&CM owns the Cloudflare rules):** versioned
  `/static/app.css?v=<hash>`, `/static/app.js?v=<hash>` and `/static/hub/*?v=<hash>` now send
  `Cache-Control: public, max-age=31536000, immutable` (validated against the current content
  hash; unversioned or stale `?v=` stays `no-cache` + ETag + 304). Images (`/s/d`, `/s/c`, `/s/a`)
  send `public, max-age=86400, s-maxage=604800, stale-while-revalidate=86400` with a strong
  SHA-256 ETag and 304 support. Video `/s/v/*` is public CDN-cacheable **only for a complete
  HTTP 200** (`public, max-age=86400, s-maxage=604800, stale-while-revalidate=86400`); every 206
  stays `private, max-age=300` so an edge can never store a partial object, and 416 stays
  no-store. Paid/locked media returns 404 `no-store` before any tier. The `/` shell (no session
  data) is `public, s-maxage=60, stale-while-revalidate=60`; `/discover`, `/drama/{id}`,
  `/watch/{id}`, `/mylist` and `/for-you` stay `no-store` because they embed login badge, saved
  state or progress; `/api/home` stays `no-store` because it embeds login state; `/api/catalog`
  and `/api/catalog/search` are `public, s-maxage=30, stale-while-revalidate=60` with
  `Cache-Tag: toklib-catalog` as the purge hook. New `src/edge_cache_test.go` checks every header,
  ETag/304, cross-session boundaries and paid no-store.
- **Telegram (tg-s3) cold media tier built (18 Dec 00:59 SAST, Soren goal; live proof pending
  deploy/credentials):** new `src/s3_blobstore.go` is an S3-compatible `S3Store` over plain
  `net/http` with hand-rolled SigV4 (no AWS SDK), HEAD/Range GET/PUT/DELETE/List, payload-hash
  signed uploads, and object keys `prefix + hex(blob key)`. `MediaCache.EnableCold` adds the
  remote tier behind the local hot LRU: a local miss checks tg-s3 and streams the requested range
  through the player with Range passthrough, then queues a bounded background promote; a committed
  local fill queues a bounded, retried upload that never blocks playback. Queues drop work when
  full. Paid/locked ids are rejected before any tier. Config: `TOKLIB_TG_S3_ENDPOINT`,
  `TOKLIB_TG_S3_BUCKET`, `TOKLIB_TG_S3_REGION`, `TOKLIB_TG_S3_PREFIX`,
  `TOKLIB_TG_S3_ACCESS_KEY_FILE`, `TOKLIB_TG_S3_SECRET_KEY_FILE` (root-only files read at runtime,
  never logged). The media cache dir stays fully configurable (`TOKLIB_MEDIA_CACHE_DIR`); no host
  path is hardcoded in the Telegram-tier code. Unit-tested against a fake S3 server (signed
  requests, HEAD, ranges, list, delete, writer/abort) and a gated live integration test
  (`TOKLIB_TG_S3_TEST_ENDPOINT` + key file paths). The live Telegram-group proof needs the
  deployed binary, real tg-s3 credentials on the host and the public URL, so it is not claimed
  here.
- **Previous-episode gestures + auto-advance (18 Dec, same build as the PiP fix):** the watch
  player now goes both ways: wheel up / swipe down loads the PREVIOUS episode from the ordered
  series list (`PrevHref` computed in `handleWatch`, rendered as `data-prev-href` + a rail Prev
  anchor; never skips a paid/locked episode, never wraps, episode 1 stays put), sharing one
  consumed flag with the forward gestures so one gesture changes episodes once. On natural
  playback end the normal-case popup is replaced by AUTO-ADVANCE to a free next episode plus a
  transient tooltip "Moved to episode N" (aria-live polite, auto-dismiss 2.6 s, ↺ Replay);
  paid/locked next and the last episode keep the end card. Guard: advance only when not
  mid-seek and either playing at end or the end-pause had no later seek (Firefox fires `pause`
  before `ended`). Live-proven in Firefox 157.0 at 1280x800 and 390x844 (14/14 checks: auto-
  advance + tooltip + Range 206, scroll-up prev + Range 206, ep1 stays, paid end card, last-
  episode end card, sheet blocks wheel, in-place swap same-document + Back/Forward). Tests: `src/watch_autoadv_node_test.js` +
  `src/watch_autoadv_test.go`, gesture suite 10 scenarios, full suite 95/95.
- **In-place episode swap + tg-s3 live proof (18 Dec, same build):** episode switching now swaps
  the video IN PLACE inside the one player DOM and one `<video>` (fetch the target page, mirror
  src/poster/titles/rail/end-card/episode-list, `pushState` the URL, 180 ms opacity crossfade that
  `prefers-reduced-motion` skips); Back/Forward restore via `popstate`, deep links load directly,
  a spinner shows only past 300 ms, and one delegated click handler keeps swapped-in rail/sheet/
  end-card controls working with no duplicate listeners. The Telegram tier is now live-proven:
  mid-file Range 206 reads return correct bytes against `tg-s3.kuu.co.za`/`toklib-test`, D1 object
  accounting before=0 after=0, cold sequential 64 KiB Range p50 918 ms / p95 1.17 s, 4 concurrent
  reads correct; the paid guard runs before any S3 lookup in every tier. MediaCacheDir stays
  `/var/lib/toklib/media-cache` (local disk, no new knob). Tests: `src/watch_swap_test.go` +
  `src/watch_swap_node_test.js`, full suite 95/95.
- **M3 local-disk hot media cache built (17 Dec 23:11 SAST, Tariq gate pending):** `/s/v/{id}` now
  checks a bounded LRU disk cache before upstream (default `/var/lib/toklib/media-cache`, cap 20 GB,
  both configurable). A committed blob serves the full HTTP range surface through `http.ServeContent`
  (200, 206 with `Content-Range`, start/mid/end/suffix/open-ended ranges, HEAD, 416 with
  `bytes */total`, `video/*` content type). On a miss one single-flight fill streams the upstream
  full GET into a `.tmp-*` file and serves the requested range from the growing file through an
  independent read descriptor; only a complete HTTP 200 whose byte count matches the advertised
  length is published by atomic rename, and any error or partial body aborts and removes the temp
  file. Concurrent ranges for one id join the same fill (one upstream fetch) and can read bytes
  already written. Paid/locked ids are rejected from cached video metadata before any cache lookup
  or upstream fetch, and are never cached or served. `BlobStore` is the pluggable boundary with
  `LocalDiskStore` now (restart rebuilds its LRU index from files and removes stale temps/orphans);
  a future S3-compatible store only needs to implement the interface, with no SDK or network calls
  in tests. Read-only `GET /api/cache/stats` reports hits/misses/hit rate, used and capacity bytes,
  entries, evictions, fills/failures, bytes cached, in-flight fills and first-watch vs
  repeat-watch average latency; `POST /api/cache/purge` with `{"confirm":true}` is the manual safe
  purge. Arm64 binary `a95bb028…fddd`, amd64 `ee23bd1e…ed0a`; collect.js unchanged
  `d877e6e0…71bf` (binary-only deploy). Full Go suite **77/77 PASS** (new `src/blobstore_test.go`:
  restart persistence + partial temp/orphan cleanup, LRU eviction/touch/oversize rejection, remove
  and env byte parsing; new `src/media_cache_test.go`: cached range matrix incl 416/HEAD, single-flight
  concurrent ranges from the growing file, failed fill leaves no blob/temp and retries upstream,
  paid rejection before upstream/cache, disabled-cache passthrough, stats + confirmed purge,
  restart hit without upstream; targeted `-race` run passes). Cache version stays
  `toklib-shell-v4-4598bb79c7ff` because no web asset changed.
- **Drama-first pivot M1 built (17 Dec 20:46 SAST, Tariq gate pending):** main `/` is now a drama
  discovery hub (Go shell + React island `#toklib-root`) with a featured hero carousel, ranked
  What's Hot, Categories, New dramas, theme shelves, live catalog coverage, a paginated search
  dialog and nav to For You (`/for-you`, the old feed), Discover, My List and Account/login. The
  SnapReels template is archived privately under `templates/snapreels/` (React/Tailwind/Radix web
  source + intact Android Compose tree + adaptation notes) and Dramora under `templates/dramora/`
  as reference only; paywalls/VIP/coins/payments/AdMob/AI/demo catalog/placeholder images and
  third-party config are stripped or inactive and none is built or served. The UI is compiled
  once by esbuild + Tailwind from `ui/` into `src/web/hub/` (embedded, content-versioned with
  ETag/no-cache and the existing SW cache versioning); no Next.js SSR, MongoDB or Firebase runs on
  the VPS. Real TikTok catalog storage in SQLite `drama_catalog` dedupes by dramaID across
  Popular/New/Ranking/every category/search, merges richer metadata, filters explicit
  paid/locked dramas (isLimitedFree stays as a real badge; episode paid guard unchanged) and
  reports counts, pages, source counts and incomplete pages. Arm64 binary `9afe10e2…fcce`,
  amd64 `9f809f23…926a`, collect.js changed `d877e6e0…71bf` (paid flags + theme type; deploy all
  three). Full Go suite **66/66 PASS** (new `src/catalog_test.go`: hub shell/versioned hub assets,
  real catalog build + paid filter, cross-source dedupe/merge, logged-out never touches worker 0,
  full theme/category pagination, SQLite search pagination/LIKE escaping, store merge rules);
  `node --check` app.js/sw.js/collect.js/hub sources OK; mobile 390x844 + desktop Playwright passed
  (hub hero/shelves, search -> drama, watch swipe 1→2→3 and desktop wheel 1→2 with `/s/v/` 206,
  scrubber/sheet exclusions, last episode no wrap, normal scrolling on drama/My List, For You feed,
  SW cache containing versioned hub assets, offline hub shell; zero unexpected JS errors).
  Live catalog count is computed at runtime on the signed-in server (hub "Live catalog" panel and
  `/api/catalog`), so it is not measured in this build sandbox; D&CM verifies it after deploy.
- **Watch swipe/scroll next episode built (17 Dec 20:02 SAST, Tariq gate pending):** on the
  full-height `/watch/{id}` drama player only, a deliberate swipe up (touch) or scroll-down wheel
  (desktop) triggers the existing Next control, so free-next navigation to the next `/watch/{id}`,
  player controls/autoplay and the paid/locked stop behavior stay in one code path. Arming after
  500 ms; swipe threshold 64 px with 1.5× vertical dominance; wheel threshold 80 px accumulated
  within a 220 ms gesture gap; touchmove consumed only after 12 px vertical intent on the player.
  Starts inside scrubber `.watchbottom`/`.watchrail`/`.watchtop`/buttons/links/inputs/
  `#episodeSheet`/`#episodeBackdrop`/`#sheetMore`/`#endCard` are excluded; gestures are ignored
  while the Episodes sheet or end card is open, while advancing, or on the last episode (no Next
  control, no wrap). No previous-episode gesture added (the ordered API parts would allow one, but
  the ask was next only). No animations added; reduced-motion CSS applies unchanged, no hover
  requirement. New `src/watch_gesture_test.go` + `src/watch_gesture_node_test.js` cover arming,
  thresholds, control/sheet exclusion, one-advance-per-gesture during load, last-episode no-wrap,
  and paid/locked stop (never streaming paid media). Full Go suite **62/62 PASS**; `node --check`
  app.js/sw.js/collect.js OK. Local Playwright (temp harness removed): mobile 390×844 swipe ep1→2
  and ep2→3 with media Range 206, scrubber/control swipe no change, open sheet scroll 310 px and
  More dramas no change, ep116 no wrap; desktop wheel ep1→2 and ep2→3 Range 206, scrubber/control
  no change, open sheet scroll 300 px, ep116 no wrap, `/discover` normal wheel scroll; mobile
  normal touch scroll `/discover` 0→625, `/drama/...` 0→656, `/mylist` 0→678; paid-next swipe
  stayed ep1, opened sheet with "Episode 2 is paid/locked and skipped.", zero `/s/v/` ep2 requests;
  zero console/page errors. New binary hashes reflect updated `web/app.js` and cache version
  `toklib-shell-v4-57f151d80a01` / asset URLs `?v=57f151d80a01`: arm64
  `e950202720c051d5937e9c133c0ad13964eecd99f54e63350cdaf55536a01f37`, amd64
  `10ffefc7ae90ab2c7fa15244565e25c1bd7ace416acb3049253729a610c2f68b`; collect.js unchanged
  `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d` (binary-only deploy).
- **Hotfix 17 Dec (login-state preserve on shutdown):** the personal-feed login path only treats the
  collector worker's explicit `code:"session_expired"` as an expired session. Browser-closed,
  worker-exit, empty-feed and context-canceled failures leave the login state active, never run a
  session reset against a dying worker and return the error so that request falls back to the
  anonymous feed. Arm64 binary `80c6a941…7b25`, amd64 `a7dc8eb4…1f4`; collect.js unchanged
  `725ca3f9…0af99`.
- **Hardening 17 Dec (episodes navigation race):** `captureEpisodes` retries `page.evaluate` once
  after a short re-wait when TikTok's home page replaces its document mid-fetch (execution context
  destroyed / cannot find context / frame detached), and `CollectDramaEpisodes` retries the worker
  call once after 300 ms on that exact navigation-race error. Shutdown/browser-closed errors,
  session expiry and real API failures are never retried; failed attempts return nothing, so no
  partial episode list is merged twice. Arm64 binary `803f2da8…5387`, amd64 `f4825a8f…071b`;
  collect.js sha256 `917e827a…5ed1` (deploy both).

## Layout

```
src/                 Go module (single static binary; embeds web/)
  main.go config.go  wiring, env config
  server.go media.go HTTP handlers, home feed + /api/feed, PWA routes, media Range proxy
  service.go         home feed batches + cache, creator/playlist resolve, drama building
  upstream.go        uTLS mobile client, UPSTREAM_PROXY (HTTP CONNECT + SOCKS5h), pacing/retry, yt-dlp Tier 2
  browser.go         headless collector driver, session cookies for media, collector result mapping
  extract.go         SSR scan, strict allowlist mapping, ad/live dropping, yt-dlp mapper
  drama.go           part-token parser, ordering, grouping, playlist series
  collector/         collect.js + package.json (Node 20+, playwright-core, Chromium)
  softblock.go       HTTP 200 challenge / login-wall classifier
  range.go           byte-range parsing/resolution decisions
  store.go           embedded SQLite (WAL): cache, media URLs, progress, bookmarks
  model.go           canonical allowlist structs + URL stripping
  web/               PWA: pages.html.tmpl, app.css, app.js, sw.js, manifest.webmanifest, icons/
    hub/             compiled drama-hub React bundle (hub.js, hub.css) generated from ui/
  catalog.go         SQLite drama catalog sync (quick seed + full background crawl, paid filter, coverage)
  catalog_store.go   drama_catalog upsert/dedupe/merge, ranked/new/sample/page/search reads
  blobstore.go       pluggable BlobStore + bounded LRU LocalDiskStore (atomic temp->rename, restart index)
  media_cache.go    single-flight media fills, growing-file range serving, cold-tier tiering, metrics
  s3_blobstore.go    S3-compatible tg-s3 cold tier (SigV4, Range GET/HEAD/PUT/DELETE/List, no SDK)
  server_home.go     drama hub page + /api/home, /api/catalog, /api/catalog/search, /api/catalog/sync
  testdata/          recorded TikTok SSR, WAF challenge, and 2 real 16 Dec /foryou items (ad + normal)
ui/                  React 19 + Tailwind + Radix hub source; `npm run build` writes src/web/hub/
templates/           private template archives (snapreels web/Android reference, dramora zip); never served
harness/             loc.py, verify_live.py, verify_feed.py
benchmarks/          benchmarks.json, live-verify.json, feed-verify.json, logs
deletion-pass/       before.json, after.json, REPORT.md
scripts/ deploy/     build/run scripts, systemd unit, Dockerfile, COLLECTOR.md (VPS collector install)
bin/                 toklib-linux-arm64 + toklib-linux-amd64 + sha256
```

## Run

Build:
```bash
./scripts/build.sh                                  # -> bin/toklib (static, CGO_ENABLED=0)
# or both VPS/phone targets:
CGO_ENABLED=0 go build -C src -trimpath -ldflags "-s -w" -o ../bin/toklib-linux-arm64 .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -C src -trimpath -ldflags "-s -w" -o ../bin/toklib-linux-amd64 .
```

Live feed prerequisites (one-time, in `src/collector/`):
```bash
npm install --omit=dev
npx playwright-core install chromium-headless-shell     # or point TOKLIB_CHROME at a Chrome/Chromium binary
```

Local run:
```bash
UPSTREAM_PROXY=http://100.119.252.106:59338 \
TOKLIB_COLLECTOR=$PWD/src/collector/collect.js \
TOKLIB_DATA_DIR=./data ./bin/toklib-linux-arm64
# open http://127.0.0.1:8787/  (home feed; paste bar lives in the Library drawer)
```

VPS: see `deploy/COLLECTOR.md` (Node 20+, Chromium, collector copy, env, checks). `deploy/Dockerfile`
builds a Node 22 + Chromium image with the Go binary and collector. Publish only through a Cloudflare
Tunnel (with Access) or `tailscale serve`; never a raw public origin port.

## Environment variables

| Variable | Default | Meaning |
|---|---|---|
| `TOKLIB_ADDR` | `127.0.0.1:8787` | listen address |
| `TOKLIB_DATA_DIR` | `./data` | SQLite location (`toklib.db`, WAL mode) |
| `UPSTREAM_PROXY` | unset | optional `http://user:pass@host:port` or `socks5h://user:pass@host:port`; routes page, browser collector and media requests; passed to `yt-dlp --proxy` |
| `TOKLIB_COLLECTOR` | `collector/collect.js` | path to the bundled collector; empty/missing disables the live feed (paste page still works) |
| `TOKLIB_NODE` | `node` | Node 20+ binary for the collector |
| `TOKLIB_CHROME` | empty | explicit Chromium/Chrome binary; empty lets Playwright use its installed headless shell |

| `TOKLIB_NO_SANDBOX` | `0` | set `1` where Chromium cannot sandbox (containers) |
| `TOKLIB_COLLECT_TIMEOUT` | `75s` | one collector run timeout (browser killed with its process group) |
| `TOKLIB_FEED_TTL` | `3m` | home feed first-page cache (persisted to SQLite as `feed:v2`) |
| `TOKLIB_FEED_BUFFER_ITEMS` | `50` | queued unseen videos kept ready for instant infinite scroll (10–80; queue and served IDs persist in SQLite; each `/api/feed` returns at most 4) |
| `TOKLIB_FEED_MAX_ITEMS` | `30` | max items asked from a collector batch (6–50) |
| `TOKLIB_COLLECTOR_WORKER` | `1` | keep a warm Node/Chromium worker pool (`0` = one-shot per collect) |
| `TOKLIB_COLLECTOR_WORKERS` | `3` | warm worker pool size: worker 0 keeps login/session, the others run anonymous feed/page batches in parallel (1–4) |
| `TOKLIB_PROFILE_PAGES` | `3` | creator profile pages per load (1–4; deep backfill is +1 capped at 4) |
| `TOKLIB_MEDIA_DIRECT` | `1` | fetch CDN media directly from the host, fall back to `UPSTREAM_PROXY` on 401/403/410 |
| `TOKLIB_PAGE_DIRECT` | `1` | try single-video/profile SSR page fetches direct from the host first, fall back to `UPSTREAM_PROXY` |
| `TOKLIB_PREBUF_BYTES` | `1048576` | first bytes of each upcoming video held in RAM (128 KiB–2 MiB) |
| `TOKLIB_PREBUF_ENTRIES` | `4` | max prebuffered videos (1–8) |
| `TOKLIB_MEDIA_CACHE` | `1` | local-disk hot cache for `/s/v/{id}` media (`0` = previous passthrough behavior) |
| `TOKLIB_MEDIA_CACHE_DIR` | `/var/lib/toklib/media-cache` | cache directory (0700; production sits under the service's writable StateDirectory) |
| `TOKLIB_MEDIA_CACHE_BYTES` | `20G` | bounded LRU capacity; plain bytes or K/M/G/T suffix; `0` disables storage |
| `TOKLIB_MEDIA_CACHE_FILLS` | `4` | max concurrent fills; extra requests stream upstream without caching |
| `TOKLIB_MEDIA_CACHE_FILL_TIMEOUT` | `10m` | timeout for one full upstream fill |
| `TOKLIB_CATALOG_FULL_ASYNC` | `1` | allow the background full drama-catalog crawl after startup |
| `TOKLIB_TG_S3_ENDPOINT` | empty | tg-s3 S3-compatible endpoint; empty keeps the local-only tier |
| `TOKLIB_TG_S3_BUCKET` | empty | tg-s3 bucket (e.g. `toklib`) |
| `TOKLIB_TG_S3_REGION` | `us-east-1` | SigV4 region string for tg-s3 |
| `TOKLIB_TG_S3_PREFIX` | `toklib/` | object key prefix inside the bucket |
| `TOKLIB_TG_S3_ACCESS_KEY_FILE` | empty | root-only file holding the tg-s3 access key id |
| `TOKLIB_TG_S3_SECRET_KEY_FILE` | empty | root-only file holding the tg-s3 secret key |
| `TOKLIB_PROFILE_DIR` | empty | persistent browser profile for `/login` and signed-in playback (0700); a `session-import.json` cookie export there is imported once on startup |
| `YTDLP_PATH` | `yt-dlp` | Tier-2 fallback subprocess; set empty to disable |
| `TOKLIB_METADATA_TTL` | `10m` | metadata fresh window; stale entries serve then revalidate in background |
| `TOKLIB_UPSTREAM_MIN_INTERVAL` | `180ms` | pacing between upstream requests (plus jitter) |
| `TOKLIB_UPSTREAM_CONCURRENCY` | `2` | hard cap 1–2 concurrent upstream requests |
| `TOKLIB_MAX_BODY_BYTES` | `8388608` | upstream page body cap |
| `TOKLIB_REQUEST_TIMEOUT` | `25s` | per upstream page request |

No credential is logged, serialised or embedded in client assets; `ProxyStream.URL` is server-only.

## How it works

1. **Home feed + collector**: `/` asks the browser collector for one `/foryou` batch. A bundled Node script
   launches headless Chromium through `UPSTREAM_PROXY`; TikTok signs its own `/api/recommend/item_list/`
   request in the page. The collector prints only allowlisted-domain raw items + session cookies (stdout,
   capped, killed with process group on timeout). Go maps them through the same `adSignal` filter, drops
   ads/sponsored/LIVE, stores media URLs and returns local-route slides. The first page is cached
   `TOKLIB_FEED_TTL`; near the end the PWA calls `/api/feed?exclude=<seen ids>` for another batch.
2. **Creator pages and dramas**: `@handle` resolves through the same collector (`/api/post/item_list/` in a
   real page) when available, then existing SSR/yt-dlp fallbacks. Numbered episodes group by caption
   similarity into a drama queue, sorted ascending with finale last. Each feed slide has a **Creator**
   button to jump to the full episode list; the queue is cached and its episodes stream in order.
3. **Ad-free playback**: ad items are dropped before they reach the DOM; episodes are played from the
   direct video URL through the local media proxy, so TikTok's in-feed ad insertion never runs. Ads baked
   inside a creator's own video, and episodes TikTok itself gates (paid Series, ad-unlock Minis), are not
   touched or bypassed.
4. **Media proxy** `/s/{v|c|a}/{id}`: looks up the upstream URL in SQLite (never sent to the client); sends
   the collector session cookies for signed CDN URLs; forwards one valid byte range verbatim, preserves
   headers, handles `416` with `Content-Range: bytes */<total>`, and refreshes an expired signed URL once
   on 401/403/410 (SSR re-resolve).
5. **PWA**: server-rendered slides with infinite scroll (new slides built in JS, intersection observer
   rebound), `100dvh` + `scroll-snap-type: y mandatory` + `scroll-snap-stop: always`, safe-area insets,
   installable manifest, service worker caches the shell only and bypasses `/s/` + `/api/`. Shell
   cache names and asset URLs are content-versioned (`toklib-shell-v4-<hash>` / `?v=<hash>`); web
   assets serve `no-cache` + ETag and shell fetches are network-first with reload install and cached
   offline fallback. JS keeps a recycled 3-element `<video playsinline>` pool (prev/current/next),
   unlocks unmuted audio on first tap, prefetches next metadata + media plus N+2 metadata, saves
   resume progress and creator/series bookmarks.
6. **CSP** on every response: `default-src 'self'; media-src 'self' blob:; img-src 'self' data:;
   style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'`, plus `nosniff` and
   `Referrer-Policy: no-referrer`.

## API

| Route | Purpose |
|---|---|
| `GET /` | drama hub (hero, What's Hot, categories, new, theme shelves, catalog coverage, search dialog); nav to For You/Discover/My List/Account |
| `GET /for-you` | the original ad-filtered For You feed with infinite scroll + library drawer |
| `GET /api/home` | hub JSON: real hero/hot/new/theme rows, categories, login state and catalog coverage |
| `GET /api/catalog?offset=&limit=` | paginated SQLite catalog rows (most-viewed first) + coverage summary |
| `GET /api/catalog/search?q=&offset=&limit=` | paginated SQLite title/description search with total and `has_more` |
| `POST /api/catalog/sync?full=1` | one explicit quick/full signed-in catalog refresh (no-op for logged-out) |
| `GET /api/feed?exclude=<ids>` | JSON `{items:[{id,play,cover,handle,nick,caption}]}` for the next ad-filtered batch |
| `GET /api/prefetch/{id}` | async (or `?sync=1`) fill of the RAM media prebuffer for one video |
| `GET /login`, `/login/qr.png`, `/api/login/status` | QR sign-in page/image/state (keep `/login` behind Cloudflare Access) |
| `GET /resolve?url=...&t=<ms>` | creator/playlist feed page; single-video links `302` to `/watch/{id}` (preserving `?t=<ms>`) |
| `GET /series/{id}` | server-rendered ordered drama queue |
| `GET /api/video/{id}` | cached video JSON (local media routes only); `?force=1` refresh |
| `GET /api/episodes/{id}` | signed-in cached drama episode list for a drama video; `?refresh=1` retries collection |
| `GET /api/library` | `{continue:[...], bookmarks:[...]}` |
| `POST /api/progress` | save watch position (JSON) |
| `POST /api/bookmark` | toggle creator/series bookmark |
| `GET/HEAD /s/{v|c|a}/{id}` | media/thumbnail/avatar proxy with Range support; video media uses the bounded disk cache |
| `GET /api/cache/stats` | read-only media cache metrics (hits, hit rate, bytes, evictions, first/repeat latency) |
| `POST /api/cache/purge` | manual media cache purge; body `{"confirm":true}` required |
| `GET /manifest.webmanifest`, `/sw.js`, `/static/app.js`, `/static/app.css`, `/static/hub/{hub.js|hub.css}`, `/icons/*` | PWA and compiled hub assets (content-versioned) |

## Tests and audit

```bash
cd src && go test ./... -count=1 -v        # 95 tests: unit, integration, collector stub, live ad fixture, rapid properties, session import + video resolver, single-video isAd drama guard, drama episode selector/API/paid guard, login-state shutdown regression, episodes navigation retry, Stage 2 discover/detail/player/My List, pasted-link redirect + sheet More dramas, SW cache/asset headers/Discover anchors, watch swipe/scroll-next gesture synthetic tests + Next/paid contract, drama catalog hub/paid filter/dedupe/pagination/search, disk media cache ranges/single-flight/LRU/paid/restart/stats-purge, tg-s3 store, edge cache headers, watch preload/link prefetch schedulers, Firefox PiP/rail layout
cd ../ui && npm run build && npm run check    # rebuild content-versioned hub assets (hub.js, hub.css)
cd .. && python3 harness/verify_live.py bin/toklib-linux-arm64   # earlier 26-check live audit (video SSR path)
UPSTREAM_PROXY=... TOKLIB_COLLECTOR=... TOKLIB_CHROME=... \
  python3 harness/verify_feed.py bin/toklib-linux-arm64           # live feed + scroll batch + playlist/drama audit
python3 harness/loc.py src                 # non-comment LOC report
```

## Known limits (see PROOF.md)

- **"My feed" is the logged-out For You feed** routed through the phone's residential IP, not Mikaeel's
  personalised Following feed. Personalising needs his TikTok login session in a persistent browser profile
  (owner-only account gate; not done).
- **TikTok rate-limits profile pages** after roughly ten rapid browser loads from one IP (HTTP 200 empty
  body or 403); it recovered for feed batches but profile tests were still cooling down at handover. TokLib
  caches creator pages and shows a try-again note; it does not bypass the limit. Feed batches stayed
  working through the same burst.
- **Ads:** in-feed ad items are dropped (live-captured ad fixture + unit test; raw collector batches carried
  1 ad in 13 on one run, server batches so far happened to carry 0). Pre-roll/rewarded ads served by
  TikTok's app player are not part of direct episode playback; ads baked into a video cannot be removed.
- No physical phone run: scroll feel, audio unlock and first-frame timing on a Huawei Nova 8i remain
  unverified; headless Chromium confirmed DOM, infinite-scroll append and zero JS errors.
- TikTok's signed parameters (`X-Bogus`/`X-Gnuc`/`msToken`) are generated by TikTok's own page inside the
  collector; replaying modified signed URLs or cursors in Go is not supported and not attempted.
- Optional Tier-3 sidecar hook was removed in the deletion pass; Tier 2 `yt-dlp` remains fallback.

## Source of truth (18 Dec 2026)

This project is published to GitHub: https://github.com/kuusuru/toklib (private by policy, Mikaeel).
Every build commits and pushes to origin main before the gate report. The repo has a git credential helper reading the vault GITHUB_TOKEN, so `git push` works as-is from this directory.
