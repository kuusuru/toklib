# TokLib — report

Date: 16 Dec 2026. Request: pasted TokLib build spec (self-hosted private TikTok PWA, Rust or Go fallback,
five phases with invariants, property tests, live proof and a 30–50% deletion pass). Owner of the record:
Soren; technical handover to Tariq (no deploy).

## Short version

- **Built a working single-binary Go app** (`bin/toklib-linux-arm64`, 14,155,938 B, static, pure Go) in
  `Shared/projects/toklib/` because sentinel has no Rust toolchain and the brief explicitly permits the Go
  `net/http + utls + rapid` fallback.
- **Live proof:** real TikTok video resolved live via mobile SSR in 914–1,330 ms across runs; cached API TTFB 0.8–1.0 ms; media proxy
  returned exact `206` on `bytes=0-1`, `bytes=0-99999`, suffix, and `416` with `bytes */3288875`; cover
  74,394 B; live audit **26/26 PASS**; Go suite **16/16 PASS** (0 fail, 0 skip).
- **Shell weight 7,674 B gzipped** (budget 40 KB); cold start 38–53 ms; RSS 19.9–20.3 MB.
- **Deletion pass:** 3,121 → 2,164 non-comment production Go LOC (**957 lines, 30.7% deleted**); tests stayed
  green; the optional Tier-3 sidecar hook was the only capability dropped.
- **Not deployed anywhere.** Hosting/deploy is Mikaeel's production gate and Tariq's lane. Termux, systemd,
  Docker and `.env.example` deliverables are ready.

## What is in the folder

- `INVARIANTS.md` — Phase 1 specification, 6 explicit + 6 implicit invariants and verification map.
- `src/` — Go module + embedded PWA + recorded test fixtures; `README.md` documents routes, env and design.
- `PROOF.md` — exact command outputs, benchmarks, honest DoD checklist; raw logs under `benchmarks/`.
- `deletion-pass/REPORT.md` — per-file before/after LOC and list of real removals.
- `scripts/` (`build.sh`, `run-termux.sh`, `run-vps.sh`), `deploy/` (`toklib.service`, `Dockerfile`),
  `.env.example`, `STATE.md`.

## Verified this build (checked)

- 16 Go tests pass, including 10 `rapid` property suites (part parser/sorting/grouping/determinism,
  range math, URL stripping, mutation fuzzing over SSR/WAF/fixture seeds, ad flags, dedupe, soft-block).
- Mock-upstream end-to-end flow: SSR page → local routes → range proxy → creator feed with ad/LIVE dropped
  → 5-part drama ordered `Part 1, Part 2, Part 3, Part 4, Final` → progress/bookmark library → PWA audit.
- Soft-block honesty: recorded 1,462 B HTTP-200 WAF page classified; challenge never cached; forced refresh
  under challenge served byte-identical cached good copy.
- `UPSTREAM_PROXY`: TLS mock upstream fetched through a local authenticating HTTP CONNECT proxy with uTLS,
  including media `bytes=0-1`; wrong credentials fail closed. SOCKS5h dialer implemented via `x/net/proxy`
  (compiled, not live-tested against a SOCKS server).
- Live TikTok: video resolve, media ranges 206/416, multi-range full 200, cover image, desktop 200 WAF
  witness, creator header resolves with honest "feed unavailable" note.

## Unchecked / unverified (do not read as done)

- **Live creator item feeds and multi-part dramas from real TikTok**: this datacenter IP gets an empty
  mobile profile `itemList` and signed-parameter APIs; `yt-dlp` also fails from this IP. Proven on recorded
  SSR fixture + mock upstream instead. Needs a residential `UPSTREAM_PROXY` (or a working yt-dlp) to prove
  live. The sidecar hook that could have supplied signed feeds was removed as optional speculation.
- **On-device PWA behaviour**: no phone/browser on this host; scroll-snap feel, recycled-pool audio unlock
  across swipes, and <100 ms time-to-first-frame are implemented and statically audited but not measured on
  a Huawei Nova 8i or mobile Safari/Chrome.
- **Real residential proxy path**: `UPSTREAM_PROXY` is tested with a local CONNECT proxy against a TLS
  mock, not against live TikTok CDN with user credentials (none exist on the host).
- **"100× faster than TikTok mobile web"**: only proxy-side numbers are measured (7,674 B gzip shell vs
  320,453 B raw / 67,049 B gzip TikTok mobile HTML; 0.8–1.0 ms cached TTFB); no device rendering benchmark.

## Handover

Nothing was deployed, published, or sent to a client. Written for Tariq's review and Mikaeel's deploy gate:
repo `Shared/projects/toklib/`, binary `bin/toklib-linux-arm64` (sha256 `0b9dceb8…e1bd5`). Workers used: 0
(single agent build, no subagents).

---

## Second pass — live feed + dramas (16 Dec 2026, 08:00–09:00 SAST)

Trigger (recorded, Mikaeel): complete = "a working TikTok feed with no ads and dramas I can scroll through
the episodes of with no ads and watch"; explicitly not trying to get past paid locked episodes.

### What changed

- **Bundled browser collector** `src/collector/collect.js` (+ `package.json`): Node 20+ / playwright-core /
  headless Chromium through `UPSTREAM_PROXY`; modes `feed`, `profile <handle>`, `url <tiktok-url>`. TikTok's
  own page signs its `/api/recommend/item_list/` and `/api/post/item_list/` requests; the collector prints
  one JSON object (items, creator, playlist, cookies, UA) on stdout and closes the browser before exit.
- **Go side** `browser.go`: runs the collector as a child process (single browser semaphore, process-group
  kill on timeout, 8 MB output cap), maps items through the existing allowlist + `adSignal` filter, stores
  session cookies/UA so the media proxy can fetch signed feed CDN URLs. `upstream.go` sends those headers
  on `/s/` media requests; `FetchCreator` tries the collector first then SSR/yt-dlp fallbacks;
  `resolvePlaylist` gets a collector fallback.
- **Home feed**: `GET /` is the ad-filtered For You feed (falls back to the paste page when the collector
  is missing/failing); `GET /api/feed?exclude=<ids>` returns a fresh batch for infinite scroll.
  `service.go` caches the first batch `TOKLIB_FEED_TTL`, stores media rows and caches video metadata.
- **PWA**: `app.js` supports appended slides (`makeSlide`, `bindSlide`, `loadMore`), prefetches the next
  batch two slides before the end, shows a small "Loading more" pill, adds a **Creator** button on every
  slide (jumps to `/resolve?url=@handle` where drama queues and episodes live). Template + CSS updated.
- **Config/env**: `TOKLIB_COLLECTOR`, `TOKLIB_NODE`, `TOKLIB_CHROME`, `TOKLIB_PROFILE_DIR` (empty default =
  ephemeral session), `TOKLIB_NO_SANDBOX`, `TOKLIB_COLLECT_TIMEOUT`, `TOKLIB_FEED_TTL`,
  `TOKLIB_FEED_MAX_ITEMS`. `deploy/Dockerfile` now uses Node 22 + Chromium; `deploy/toklib.service` adds
  `WorkingDirectory`; new `deploy/COLLECTOR.md` has the VPS steps. Binaries: `bin/toklib-linux-arm64`
  (sha256 `271b685f…3aa6`), `bin/toklib-linux-amd64` (sha256 `b7e9f0bd…46c9`).
- **Tests**: 6 new (`browser_test.go`), 22 total: cookie-header filter, stub collector mapping/ad
  drop/session, collector error surfacing, HomeFeed cache+exclude+media rows, ErrNoCollector, and
  `TestLiveCapturedAdItemDropped` using a real 16 Dec `/foryou` ad item + normal item.

### Verified live (sentinel, phone proxy `100.119.252.106:59338`, 08:10–08:57 UTC)

- **Home feed** `/` 200 feed page, 12–14 slides per batch, cold 22–26 s; `/api/feed` next batches 6–12
  unique items, zero overlap with excluded IDs (18–28 s). PWA browser test on the final binary: 13 → 25
  unique slides after the scroll trigger; "Loading more" shown then cleared; tap sets playing; 0 console
  and page errors.
- **Playback** feed video `Range: bytes=0-1023` → 206 `video/mp4`, `Content-Range: bytes 0-1023/1191624`;
  suffix range → 416 `bytes */1191624`; cover 200 `image/jpeg` 1,466,852 B; warm follow-up request 0.01 s
  after the first proxy connection (15.2 s cold first byte).
- **Ad filter**: a raw live `/foryou` batch had 13 items including 1 `isAd=true` item; captured as
  `testdata/live_ad_item.json` and dropped by `MapItem` (normal item beside it maps). Five live server
  batches during this run logged `dropped=0`; TikTok serves feed ads intermittently.
- **Dramas (08:20 UTC, live)**: `/resolve?url=@ch1n3s3drama` 200, 30 slides in 9.8 s, "Drama queue (11
  parts)" → `/series/s_0b75bd0672`; series page 11 slides ordered `Part 19 … Part 30`; first episode
  `Range: bytes=0-1023` → 206 `bytes 0-1023/9160893`. HTML evidence in
  `benchmarks/live-drama-20261216-0820/`.
- **Final harness run 15/15 PASS** (09:01 UTC): all feed/media/cover/scroll checks plus profile
  (`@ch1n3s3drama`, 30 slides, 12.3 s), drama queue (`s_0b75bd0672`, 11 parts ordered Part 19–30) and
  episode Range 206. An earlier run at 08:56 UTC scored 11/13 because TikTok temporarily answered
  `/api/post/item_list/` with HTTP 200 and a zero-length body (and a profile probe with 403) after ~10
  rapid test browser sessions from the phone IP; feed batches kept working, the limit recovered after
  ~20 minutes, and it was not bypassed (try-again note + 10 min creator cache).

### Unverified / limits

- **Personalised "my feed"**: `/` serves the logged-out For You feed via the phone's residential IP. His
  own Following feed needs a TikTok login session in a persistent browser profile (owner-only account
  gate; not set up, and a persistent profile went stale in testing).
- Physical phone PWA feel/audio/first-frame; VPS deployment through the Cloudflare Tunnel (Tariq);
  TikTok's occasional profile rate limit (recovers; cached 10 min; try-again note); ads baked into a
  creator's own video and TikTok's paid/ad-unlock gates (not touched or bypassed). `verify_live.py`
  (prior 26-check audit) was not re-run; an end-to-end live ad drop in the server log was not observed
  (raw batch capture + fixture test only).

---

## Pass 3 — kill the 15s stall, warm collector, prefetch, Part-1 dramas, QR login (16 Dec 2026)

Trigger (recorded, pasted Pass 3 spec from Mikaeel): fix four defects before Complete — the 15.3s
first-byte stall, the 20s scroll wall, dramas starting mid-series, and add optional QR login — with
property tests, both audit suites, a second deletion pass and live proof.

### 1. Root cause of the 15.3s stall

- Cold `/s/v/<id>` `Range 0-1023` through Go took **15.154 s**; the immediate follow-up took 33 ms.
- Manual hops through the same phone proxy: proxy TCP dial 5.6 ms, `CONNECT` 18.5 ms, TLS 20.4 ms,
  TTFB 19.3 ms (**63.7 ms total**); direct from sentinel to the CDN: **16.6 ms**, 206, with cookies.
- Go `httptrace`: `connectDone` at 7.4 ms, `gotConn` at 15.113 s. A phase test put the whole wait in
  `dialRaw` = proxy TCP + `CONNECT` (**15.080 s**); uTLS handshake after it was 56 ms. The phone's
  Every Proxy takes ~15 s to answer the first `CONNECT` to a new CDN destination; it was not Go, uTLS
  or TikTok.
- **Fix:** `TOKLIB_MEDIA_DIRECT=1` fetches CDN URLs straight from the server, falling back to the
  phone proxy on 401/403/410 or transport error. Each media row now stores the browser cookie snapshot
  from the batch that signed its URL, so a newer background batch cannot invalidate older slides.
  Cold `Range 0-1023` TTFB dropped from **15.3 s to 50–69 ms**.

### 2. RAM prebuffer, warm worker, prefetch and singleflight

- **Warm collector worker**: `collect.js serve` keeps one Chromium and one Node process alive; each
  request gets a fresh incognito context (warm browser stays, new cookies), JSON-line protocol over
  stdin/stdout with worker restart + one-shot fallback. At most one collector run at a time.
- **Asset blocking**: page routes abort image/media/font/beacon/third-party requests so only TikTok's
  core page and signed API calls load; feed collection 23–26 s → ~11–18 s including retries for a
  fuller batch.
- **Bounded RAM prebuffer**: `/api/prefetch/{id}` fetches the first 1 MB of the next two slides
  (`TOKLIB_PREBUF_BYTES`, 4 entries max, FIFO eviction) straight into memory; `/s/v/` serves prefix
  ranges from RAM. Live: fill 13–25 ms; prefetched `Range 0-1023` answered in **1.0–1.9 ms**.
- **Buffered next feed batch**: after the home page is served, one next batch is prefetched in the
  background into a one-batch queue; `/api/feed?exclude=` pops it in **1.6–3.5 ms**. Boot warms the
  home feed (`svc.Start`), so a warm `/` through Go took **27–52 ms TTFB** (harness; 1.2–3 ms local
  curl). The PWA requests the next batch at 6 slides from the end and prefetches next-slide media.
- **singleflight** on feed collection, creator profile collection, media prefetch fill and warm-cache
  refreshes; tests prove 12 concurrent callers share one run and the flight map cleans up.

### 3. Dramas: playlists, deep pagination, Paid guard

- Collector captures `/api/...playlist|collection|mix...` `itemList` responses and returns them;
  Go builds playlist series (`Source: "playlist"`) and merges them ahead of detected clusters,
  dropping detected clusters that overlap a playlist.
- Creator pages show **Watch Full Drama** links on each slide that belongs to a playlist or detected
  drama, plus the drama queue switch. Series pages now carry their `Series` in the template and show
  **Load earlier parts** when the queue starts above Part 1 and the profile reports more pages.
- Deep link `/series/{id}?earlier=1` re-collects the creator with bounded deeper pagination
  (default 3 pages, deep 4). Live on `@ch1n3s3drama`: the main queue went from Parts 12–30 (18 parts)
  to Parts 2–30 (27 parts, one click, bounded; still no Part 1 because it is beyond the cap and the
  button stays). Another live queue, **hidden glory** (`s_97a60b3887`), is a complete Part 1–3 binge
  with all three episodes streaming 206.
- **Paid/locked guard**: `paidSignal` detects paid/paywall/locked/seriesInfo/playable=false flags;
  paid items map only as metadata (no video media row, no play route) and render as a clean
  `Paid episode — skipped` row in the queue (never streamed, never crashes the queue). Gone are the
  days of treating a missing/paid part as an error; gaps such as missing Part 21 simply order around
  it. Never attempts to bypass TikTok paid Series or ad-unlock gates.

### 4. QR login (`/login`) and stale-session recovery

- **Diagnosis:** a reused persistent Chromium profile returned HTTP 200 with a zero-length
  `/api/post/item_list/` body; fresh contexts worked. Wiping cookies + `tiktok.com` origin storage
  (`Storage.clearDataForOrigin`) restored it (16+24 items live) — stale guest cookies/storage in the
  persistent profile, not a TikTok block. A persistent profile used for anonymous scouting is why
  Pass 2 saw it "go stale".
- **Login flow:** `/login` renders a QR from a persistent context (`TOKLIB_PROFILE_DIR`, dir 0700)
  by opening TikTok's login page, switching to the QR tab and screenshotting the live canvas.
  `/login/qr.png` returned a real 7,561–7,637 B PNG in 6.8–20 s; `/api/login/status` reports
  `awaiting` → `active`. `/api/login/status` never exposes cookies; the browser profile stays
  server-side. `/login` must stay behind the Cloudflare Access gate.
- **Personalised feed + fallback:** while login state is `active`, feed collection uses the
  persistent logged-in context; if it returns an empty item list or auth expires, Go sends
  `session_reset` (keeps auth cookies only, wipes guest cookies + storage) and retries once, then
  marks the session `expired`, falls back to the anonymous feed, persists state 0600, and the UI shows
  **Session expired — re-scan QR**. Live check: forcing `active` with no session cookie produced
  `personal feed failed (login session expired) → clean session reset → serving anonymous feed`,
  14 slides, persisted `expired`, badge shown. QR flow test covers anonymous → awaiting → scan
  (`logged_in`) → active; actual phone scan is pending Mikaeel on the deployed tunnel.
- PWA/shell audit: zero TikTok/ByteDance URLs in served `/`, `/login`, JS, CSS and manifest; CSP
  unchanged (`connect-src 'self'`).

### 5. Tests, audits, deletion pass, memory

- Go suite **30/30 PASS**: prior 22 + 7 Pass 3 tests (singleflight coalescing, prebuf range/eviction,
  paid guard + queue template, playlist/merge/gap/backfill flags, collector playlist mapping,
  rapid property test on series order/paid/backfill flag, fake-worker state machine for QR + stale
  reset/fallback) + 1 per-row media cookie persistence test. Live captured ad fixture still dropped.
- `verify_live.py` **26/26 PASS** (JS assertion now checks `/api/prefetch/` instead of the old
  `bytes=0-65535` literal) and `verify_feed.py` **21/21 PASS** on final arm64 binary sha256
  `f84c499b…31eb` (warm home 33 ms TTFB; prefetched batch 3.4 ms; cold video 68.9 ms; RAM swipe
  1.87 ms; Part 1–3 queue + episode 206; QR PNG 7,561 B / 6.8 s; zero third-party shell URLs).
- Second deletion pass: 3,634 → 3,615 production Go non-comment lines (−19, −0.52%); collect.js 337
  non-comment lines (dead prefetch capture branch and `pages` output removed); final after a live
  per-row cookie hardening 3,626 prod Go lines, 1,684 test lines. Detail:
  `deletion-pass/PASS3-REPORT.md`.
- Steady-state RSS: Go server **18.8 MB**; collector tree **819.7 MB summed RSS** (Node 177.8 MB +
  six Chromium processes 641.9 MB summed, upper bound due to shared pages) — VPS budget ~1 GB RAM.
- Binaries: arm64 sha256 `f84c499b…31eb`, amd64 sha256 `5745cf3c…823e`. Deploy notes
  `deploy/COLLECTOR.md`; handover to Tariq.

### Unverified / limits after Pass 3

- Phone scan of the QR login and the resulting personalised For You feed are not yet executed on a
  live tunnel/session (QR generation, status polling, state transitions and stale-session fallback
  are verified; the scan itself is Mikaeel's owner step once deployed).
- Creator playlist API capture is implemented and unit-tested with playlist payloads; no live
  TikTok creator playlist response appeared in the tested profiles, so the live Part 1–3 proof came
  from the detected queue (`@ch1n3s3drama` → hidden glory) and deep backfill from the Load earlier
  parts action (Parts 12–30 → 2–30 on the long series; Part 1 of that series is still older than the
  bounded cap).
- No live paid/locked item appeared in test batches; the Paid guard is proven with unit/property
  tests and template output only.
- Real phone PWA feel/audio/first-frame remains unverified; VPS/tunnel deployment is Tariq's.
- Live ad drop still seen only on a raw batch capture + fixture (server batches this run again
  logged `dropped=0`; TikTok serves feed ads intermittently).

### Pass 3b — live follow-ups from the VPS deploy (16 Dec 2026, 09:30–10:05 UTC)

Tariq's deploy proved Pass 3 live on `toklib.kuu.co.za` (21/21 VPS harness, hash `f84c499b`), with two
live issues: QR generation flaky on repeats (502 after the first PNG) and `hidden glory` Part 1
returning 403 from TikTok while Parts 2–3 streamed. Both fixed locally in this follow-up.

- **QR flakiness:** root cause was reopening the TikTok login page on every `/login/qr.png` and waiting
  only 12 s for the canvas. `collect.js` now reuses the open login page (a repeat costs one canvas
  screenshot), reopens only when the page is gone or older than 40 s (QR codes expire), waits 20 s then
  30 s across two attempts, rejects blank canvases, and closes the page on failure. The PWA keeps the
  last QR visible, shows a retry message and backs off (8 s → 120 s) on a 502 instead of blanking.
  Live on sentinel: first PNG 20.0 s, repeats **0.47 s each** (was 6–26 s or 502 after the first).
- **Part 1 403:** the stored CDN URL and its cookie snapshot had expired together (stored URL + stored
  cookie and no-cookie both 403; the same video page in a browser returned 206 because its URL and
  cookies were from the same fresh session). A fresh profile collection rewrote the row and Part 1
  streamed **206 in 27 ms**. Media handling now: a denied video gets a fast `404 this video is
  unavailable from TikTok right now` plus a singleflighted **background refresh** (creator profile
  first, URL and cookie stored together; SSR fallback), so the next visit plays instead of stalling
  ~30 s. The PWA marks the slide `Unavailable on TikTok`. Cookie snapshots are retried once against
  the live session cookie before giving up (`TestMediaCookieRetryOnDenied`).
- Re-verified after the changes on the new arm64 binary sha256 `c3710383…bb09`: Go tests **31/31**,
  `verify_live.py` **26/26**, `verify_feed.py` **21/21** (Part 1 episode 206 in 8.1 ms, QR PNG 7,398 B
  in 6.1 s). amd64 sha256 `35338b6d…b493`. Redeploy request sent to Tariq.

### Pass 3c — QR login stuck root cause fixed (16 Dec 2026, 12:10 UTC)

Mikaeel scanned the live QR and approved in the TikTok app, but `/login` stayed on "Waiting for scan".
Tariq's read-only live probe showed auth cookies never appeared and the collector worker's Node PID
was changing every ~1 minute while `login-state.json` stayed awaiting. Root cause in `browser.go`:
`collectorWorker.call` held a mutex while a long collect/QR command ran and ignored the caller's
context, then, once the reply arrived, saw the 10 s `/api/login/status` poll context had expired and
called `stopLocked()` — SIGKILLing the worker and its persistent Chromium, dropping the QR login page
and its session. Every 2 s poll could therefore restart the browser; TikTok never had a live page to
complete the approved login on.

Fix: worker serialization now uses a context-aware semaphore; a poll that times out while the worker
is busy returns `context.DeadlineExceeded` without touching the worker; once a command is sent, only
the worker watchdog (`CollectTimeout`) can kill a hung worker. Worker restart is no longer triggered by
short caller deadlines. Login QR handler timeout raised to 120 s; awaiting badge on the feed now reads
"Scan QR to sign in". New Go test `TestWorkerSurvivesShortPollingTimeouts` (6 queued 30 ms polls behind a
slow command; worker PID unchanged; next call succeeds). Live local storm: QR request 23.5 s, then 60
status polls every 0.25 s plus feed collect → worker Node PID unchanged 105794, polls 200 in 3–28 ms,
repeat QR 0.46 s. Final binaries: arm64 `000a3ceb…735e`, amd64 `9d90a7b9…a14`.
Re-verified on final arm64: Go tests 32/32; `verify_live.py` 26/26; `verify_feed.py` 21/21.
