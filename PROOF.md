# TokLib — verification proof

All commands run 16 Dec 2026 on `sentinel` (Linux 7.0.0 aarch64, 4 cores, 14 GB free). Artifacts live beside
this file. Raw logs: `benchmarks/go-test-verbose.log`, `benchmarks/live-verify.log`,
`benchmarks/live-verify.json`, `benchmarks/benchmarks.json`.

## 1. Tests — 16/16 PASS, 0 FAIL, 0 SKIP

`cd src && go test ./... -count=1 -v` (exit 0, 17.8 s):

```
--- PASS: TestLiveLikeFlowWithMockUpstream (0.14s)
--- PASS: TestSoftBlockNeverCachedOrOverwrites (0.20s)
--- PASS: TestParseYtDlpFixture (0.00s)
--- PASS: TestPlaylistFixtureSeries (0.01s)
--- PASS: TestUpstreamProxyRoutingTLS (17.30s)
--- PASS: TestParsePartInfoTable (0.00s)
--- PASS: TestPartParserAdversarialGenerator (0.00s)
--- PASS: TestSortPartsIdempotentAndOrdered (0.00s)
--- PASS: TestGroupDramasDeterministicAndOrderPreserving (0.02s)
--- PASS: TestRangeProperties (0.00s)
--- PASS: TestMalformedRangesIgnored (0.00s)
--- PASS: TestStripURLsProperty (0.00s)
--- PASS: TestExtractionMutationNeverPanicsAndAllowlists (0.09s)
--- PASS: TestSoftBlockProperty (0.00s)
--- PASS: TestAdAndShopStrippingProperty (0.01s)
--- PASS: TestDedupeVideosProperty (0.00s)
ok  	toklib	17.791s
```

(`grep -c '^--- PASS'` = 16, `grep -c '^--- FAIL'` = 0; `go vet ./...` printed nothing; `gofmt -l .` printed nothing.)

What the tests prove:
- **Property tests (`pgregory.net/rapid`)**: 2–40 random part numbers × 11 styles + Roman numerals; ordering
  preserves every distinct part, duplicates removed, finals last, idempotent, independent of input order;
  arbitrary range headers/sizes never panic and resolve exactly; URL stripping leaves no `http://`,
  `https://`, `//`, `www.`, `wss://`; 10 random mutations × 5 SSR/HTML/JSON seeds never panic and every
  parsed output has numeric IDs, local `/s/v|/s/c` routes, URL-free captions, valid handles; ad flags drop
  items; soft-block markers always classify; dedupe first-occurrence exact.
- **Mock-upstream end-to-end**: live-shaped SSR page resolves; JSON/HTML leak no external URL and carry the
  exact CSP; range proxy `bytes=0-1`→206 (2 bytes, `Content-Range: bytes 0-1/4096`), `bytes=0-99`,
  `bytes=4000-`, `bytes=-50`, OOB→416 `bytes */4096`, multi/malformed→full 200; cover image; creator page
  with 6 clean slides (ad + LIVE dropped), detected 5-part drama ordered `Part 1, Part 2, Part 3, Part 4,
  Final`; progress + bookmark library round-trip with caption URL stripped; all PWA assets served with CSP;
  shell gzip sum checked < 40 KB; manifest standalone/portrait/icons; SW bypasses `/s/` and `/api/`; CSS/JS
  markers present.
- **Soft-block honesty**: challenge page on an uncached ID → 502, nothing cached; after a good resolve,
  forced refresh while upstream serves the WAF challenge still returns the cached good copy byte-identical;
  recovery succeeds once upstream serves good again.
- **TLS + `UPSTREAM_PROXY`**: TLS mock upstream reached through a local authenticating HTTP CONNECT proxy
  (`Proxy-Authorization` checked) using uTLS; page fetch and media `Range: bytes=0-1` both succeed and at
  least one CONNECT was used; wrong proxy credentials fail rather than silently bypassing the proxy.
- **yt-dlp + playlist fixtures**: best format selected, caption URLs stripped; playlist `Ep 1/2/3` fixture
  sorted 1→3 with `source:"playlist"`.
- **Recorded desktop WAF page** (`testdata/waf_challenge.html`, 1,462 B) classified soft-block; valid mobile
  (7,921 B) and profile (48,037 B) SSR fixtures are not.

## 2. Live smoke and audit — `python3 harness/verify_live.py bin/toklib-linux-arm64` → 26/26 PASS

```
PASS  cold start to first 200  38 ms
PASS  home 200 + exact CSP  status=200
PASS  home has no external URL
PASS  app shell < 40 KB gzipped  7674 bytes {'/': 1093, '/static/app.css': 1934, '/static/app.js': 3779, '/manifest.webmanifest': 265, '/sw.js': 603}
PASS  manifest standalone/portrait  icons=3
PASS  icon /icons/icon-192.png  984 bytes
PASS  icon /icons/icon-512.png  5136 bytes
PASS  icon /icons/icon-maskable-512.png  4625 bytes
PASS  service worker bypasses /s/ and /api/  shell cache only
PASS  CSS scroll-snap/dvh/safe-area
PASS  JS pool/prefetch/playsinline
PASS  live TikTok video resolves via mobile SSR  1330 ms, status=200
PASS  API JSON uses only local routes  handle=@tiktok
PASS  cached API TTFB < 50 ms  1.0 ms
PASS  server-rendered feed page has slide + CSP
PASS  feed HTML leaks no external URL
PASS  live media Range bytes=0-1 -> 206  status=206 cr=bytes 0-1/3288875 ct=video/mp4 len=2
PASS  live media Range bytes=0-99999 -> 206  len=100000 cr=bytes 0-99999/3288875
PASS  live media suffix range bytes=-500 -> 206  cr=bytes 3288375-3288874/3288875
PASS  live media out-of-bounds -> 416  status=416 cr=bytes */3288875
PASS  live multi-range ignored -> full 200  status=200 len=3288875 total=3288875
PASS  live cover image proxied  74394 bytes image/jpeg
PASS  progress saved + caption URL stripped  status=200
PASS  desktop www.tiktok.com witness (challenge or SSR, never crash)  status=200 bytes=1462 kind=HTTP 200 WAF challenge
PASS  live creator @tiktok resolves profile header  2465 ms; signed item feed unavailable note=True
PASS  steady-state RSS < 50 MB  VmRSS=20.0 MB VmHWM=20.3 MB
26/26 passed, 0 failed
```

Real video used: `https://www.tiktok.com/@tiktok/video/7106594312292453675` (numeric ID
7106594312292453675); upstream media total 3,288,875 bytes; cover 74,394 bytes. Live source page is TikTok
mobile SSR (7,921-byte fixture copy in `src/testdata/mobile_video.html`, recorded from the same payload).

Network/privacy audit method: every HTML/JSON/JS/CSS/SW/manifest body returned by the running binary was
checked for `http://`, `https://`, `//host`, `www.`, `tiktokcdn`, `bytedance`; every response carried the
exact CSP header; media rows keep upstream URLs in SQLite and the API serialises only local `/s/...` routes.
No headless browser exists on this host, so this is a served-content audit, not a packet capture.

## 3. Benchmarks

| Metric | Value | How |
|---|---|---|
| Shell weight (HTML+CSS+JS+manifest+SW) | **7,674 B gzip** (index 1,093; css 1,934; js 3,779; manifest 265; sw 603) | live served bytes, gzip -9 |
| Live TikTok mobile video HTML for comparison | 320,453 B raw / 67,049 B gzip | recorded mobile page |
| Cold start to first HTTP 200 | **38–53 ms** | harness timer from `exec` to GET `/` 200 |
| Live resolve (cold, network included) | 914–1,330 ms across runs | `/api/video/7106…` |
| Cached API TTFB | **0.8–1.0 ms** | second `/api/video/7106…` request |
| Steady-state RSS | **19.9–20.3 MB** | `/proc/<pid>/status` after live work |
| Binary size | 14,155,938 B (`-s -w`, static linux/arm64; sha256 `0b9dceb8…e1bd5`) | v1 was 14,221,474 B (−65,536 B) |
| Production LOC | 3,121 → 2,164 (**−957, 30.7%**) | `harness/loc.py` |

## 4. Definition of Done checklist (honest)

- [x] **All unit, integration and property tests pass** — 16/16, 0 fail, 0 skip.
- [x] **Network audit: 0 outbound requests to ByteDance/TikTok domains from the PWA** — every served shell,
      page, JSON and asset contains no external URL; exact CSP blocks non-self requests; media URLs are
      server-side only. (Served-content audit + CSP; no browser packet capture.)
- [x] **PWA audit: installable manifest, Service Worker, `playsinline` vertical scroll-snap, < 40 KB gzip
      shell** — 7,674 B gzip, manifest `standalone`/`portrait`, 3 PNG icons served, SW bypasses media/API,
      CSS `100dvh`/`scroll-snap-type: y mandatory`/`scroll-snap-stop: always`/safe-area, JS recycled 3-video
      pool + `playsinline`/`webkit-playsinline` + first-tap audio unlock + 2-ahead metadata/media prefetch.
      **Not** run on a physical phone/desktop browser (no device on this host) — playback/audio feel is
      unverified on-device.
- [~] **Live smoke: real TikTok videos, creator feeds, multi-part dramas (direct and via `UPSTREAM_PROXY`),
      proxy `206`, ascending drama order** —
      - Proven live direct: real video resolves; `206` on `bytes=0-1`, open, suffix ranges; `416` with
        `bytes */3288875`; multi-range full 200; cover 200; desktop WAF classified.
      - Proven against recorded SSR fixtures + mock upstream: creator item feed (6 clean slides), ad/LIVE
        drop, detected multi-part drama sorted `Part 1→Final`, playlist sorting.
      - Live creator header resolves (`@tiktok`), but live **item feed** from this datacenter IP returns an
        empty `itemList` (TikTok signed feed params) and `yt-dlp` fails from this IP; no residential proxy
        credentials exist on this host, so a live feed/creator drama over `UPSTREAM_PROXY` was **not**
        executed against TikTok CDN. `UPSTREAM_PROXY` routing is proven against a TLS mock through an
        authenticating local CONNECT proxy.
- [x] **Deletion Pass report** — `deletion-pass/REPORT.md`: 30.7% real non-comment LOC removed; binary
      size, cold start, cached TTFB, RSS, shell weight, deps counted; no dependency removed (honest, deps
      were already minimal); optional Tier-3 sidecar hook dropped and named.

## 5. Environment notes

- Rust toolchain absent on sentinel; Go fallback chosen as the brief permits (`net/http` + `utls` + `rapid`).
  Go toolchain resolved to 1.26.0 via proxy.golang.org; pure-Go SQLite (`modernc.org/sqlite`) avoids CGO.
- No secrets in any file or log; `UPSTREAM_PROXY` was unset for all runs. `.env.example` holds names only.

---

## 6. Second pass — live feed + dramas (16 Dec 2026, 08:10–08:57 UTC, sentinel + phone proxy)

Environment: `UPSTREAM_PROXY=http://100.119.252.106:59338`, `TOKLIB_COLLECTOR=<repo>/src/collector/collect.js`,
Playwright core from `/usr/local/lib/hermes-agent/.build/webapp-workspace/node_modules/playwright-core`,
Chromium headless shell `/var/lib/openbot/.cache/ms-playwright/chromium_headless_shell-1255/chrome-headless-shell-linux-arm64/chrome-headless-shell`.
Binaries: `bin/toklib-linux-arm64` sha256 `271b685f18562b09d6fa7454b0703d890913d9191beaae25094a88c3cedb3aa6`;
`bin/toklib-linux-amd64` sha256 `b7e9f0bd3685dbf0e0b854c33efb5553da5af0d442b00b6b426423497f1467c9`.

### 6.1 Go tests — 22/22 PASS, 0 FAIL, 0 SKIP

`cd src && go test ./... -count=1` → `ok toklib 18.061s`; `go test -v ./... | grep -c '^--- PASS'` → `22`.
New tests: `TestCookieHeader`, `TestCollectorMappingAdDropAndSession`, `TestCollectorErrorSurfaces`,
`TestHomeFeedCacheAndExclude`, `TestHomeFeedWithoutCollector`, `TestLiveCapturedAdItemDropped`.
The last uses the real 16 Dec `/foryou` items saved as `testdata/live_ad_item.json` (isAd=true, dropped)
and `testdata/live_normal_item.json` (mapped with video/cover/avatar media rows).

### 6.2 Live feed audit — `python3 harness/verify_feed.py bin/toklib-linux-arm64` (final run 09:01 UTC) — 15/15 PASS

```
PASS  home feed renders 200 with slides  status=200 slides=14 time=24.4s
PASS  home feed has infinite-scroll marker  data-more=1
PASS  home feed is not the paste fallback  feedpage template
PASS  home feed slides carry local media routes  first ids=['7717677236584762645', '7717580314188467464', '7718305406874897716']
PASS  feed video Range 0-1023 returns 206 MP4  status=206 bytes=1024 range=bytes 0-1023/1191624 type=video/mp4 time=15.3s
PASS  warm follow-up video request is fast  status=206 time=0.02s
PASS  feed video suffix range returns 416  status=416 range=bytes */1191624
PASS  feed cover returns 200 image  status=200 type=image/jpeg bytes=1466852
PASS  next feed batch excludes seen ids  items=12 overlap=0 time=18.1s
PASS  creator profile loads items via browser collector  status=200 slides=30 time=12.3s
PASS  drama queue detected on creator feed  queue=s_0b75bd0672 parts=11
PASS  drama queue renders ordered parts  status=200 parts=['Part 19', 'Part 20', 'Part 22', 'Part 23', 'Part 24', 'Part 25', 'Part 26', 'Part 27', 'Part 28', 'Part 29', 'Part 30'] time=0.0s
PASS  first episode streams 206 MP4  status=206 bytes=1024 range=bytes 0-1023/9160893 time=15.4s
PASS  server logged feed batches  batches=[('14', '0'), ('13', '0')]
INFO  live batches with dropped ads seen this run: 0 of 2
15/15 checks passed
```

An earlier run of the same harness at 08:56 UTC scored 11/13: the feed/media checks passed, and the two
profile/drama checks failed because TikTok's `/api/post/item_list/` returned HTTP 200 with a zero-length
body (and a subsequent profile probe got 403) after ~10 rapid test browser sessions from the phone IP.
After ~20 minutes' cooldown the same profile request returned 30 items in 8 s, and the 09:01 UTC run above
passed 15/15. Feed batches kept returning 12–14 items right through the burst. Saved logs:
`benchmarks/feed-verify-run.log`; JSON: `benchmarks/feed-verify.json`.

### 6.3 Live drama proof (08:20 UTC, reproduced in the 09:01 UTC harness run)

- `curl "/resolve?url=%40ch1n3s3drama"` → 200, 34,751 B, 30 slides in 9.8 s; `Drama queue (11 parts)`,
  link `/series/s_0b75bd0672` (`benchmarks/live-drama-20261216-0820/profile-ch1n3s3drama.html`).
- `curl /series/s_0b75bd0672` → 200, 11 slides, labels in order `Part 19, Part 20, Part 22, Part 23, Part 24,
  Part 25, Part 26, Part 27, Part 28, Part 29, Part 30` (`.../series-s_0b75bd0672.html`).
- First episode `7573916863927700744`, `Range: bytes=0-1023` → `206`, `Content-Range: bytes 0-1023/9160893`,
  `Content-Type: video/mp4`, 16.6 s first byte over the phone proxy.
- Final harness 09:01 UTC reproduced it on the final binary: `@ch1n3s3drama` 30 slides in 12.3 s, queue
  `s_0b75bd0672` 11 parts, ordered Part 19–30, first episode 206 `bytes 0-1023/9160893` in 15.4 s.

### 6.4 Headless PWA browser run (`harness/pwa_feed_browser_test.js` against `/`, final binary 09:03 UTC)

```
msToFirst 64693 (cold collector + launch)
first: slides=13, more="1"
afterTap: playing=1, videos=2, title="Feed · TokLib"
mid: slides=13, moreNote="Loading more", moreHidden=false
final: slides=25, idsUnique=25, hasCreatorBtn=true, moreHidden=true, errs=[]
```
Saved log: `benchmarks/pwa-feed-browser.log`. Server log: `feed batch: items=13 dropped=0` for home,
`items=12 dropped=0` for the scroll batch. An earlier run on the same PWA assets went 13 → 21 unique.
Cold `/` in curl runs took 22.4–26.4 s; cached `/series` page 0.009 s. Playwright does not include H.264
decoders in this Chromium build, so real video pixels/audio were not judged here; Range/MP4 bytes were.

### 6.5 Honest limits after this pass

- Personalised feed (Following / his own algorithm) not demonstrated: `/` is the logged-out For You feed
  from his residential IP. Needs his TikTok login session (owner-only account gate; not set up).
- TikTok temporarily rate-limits profile pages after roughly ten rapid browser loads from one IP (empty
  200 body or 403); it recovered after ~20 minutes. Feed batches were unaffected during the burst. TokLib
  caches creator pages for 10 minutes and shows a try-again note; it does not bypass the limit.
- Live ad drop was seen on a raw collector batch (1 ad in 13 captured) and proven by fixture/unit test;
  server batches during the audit runs logged `dropped=0`, so an end-to-end live ad drop in the server
  log was not observed (TikTok serves feed ads intermittently).
- Physical phone run (scroll feel, audio unlock, first-frame timing) and VPS/tunnel deployment remain
  open; collector install steps are in `deploy/COLLECTOR.md`, handed to Tariq.
- `verify_live.py` (prior 26-check SSR/video audit) was not re-run after the second pass; its code paths
  were unchanged and the Go suite still passes.

---

## 7. Pass 3 — stall root cause, live feed, dramas and QR login (16 Dec 2026, 09:20–11:25 SAST)

Final binaries: `bin/toklib-linux-arm64` sha256 `f84c499bba8206d8e6f654a506844142d258b128f72d2dc28e036fde44531eb3`;
`bin/toklib-linux-amd64` sha256 `5745cf3c5f4207d064cd4e3b7acaef4aa189bf20609466c2e5d7c313380b823e`.
Environment: sentinel, `UPSTREAM_PROXY=http://100.119.252.106:59338`, Node 22, Playwright core,
Chromium headless shell 1255. Raw logs in `benchmarks/` (`feed-verify-run.log`, `verify-live-pass3.log`,
`pwa-feed-browser.log`, `pass3-rss.txt`, `pass3-series-deep-backfill.html`, `pass3-login-qr.png`).

### 7.1 Cold-media stall breakdown (diagnostic test, then removed)

```
PROF openmedia[0] status=206 bytes=1024 total=15.154301946s
PROF openmedia[1] status=206 bytes=1024 total=32.926997ms
PROF crypto proxyDial=5.55ms connect=18.46ms tls=20.38ms ttfb=19.29ms total=63.7ms status=206
PROF utls   proxyDial=5.74ms connect=16.06ms tls=20.02ms ttfb=20.95ms total=62.8ms status=206
PROF direct dial=3.98ms tls=3.34ms ttfb=9.29ms total=16.61ms status=206
TRACE connectStart +0.83ms  connectDone +7.44ms  gotConn +15.113s  wroteReq +15.115s  firstByte +15.136s
PHASE dialRaw(proxy+tcp+connect)=15.079931433s
PHASE utlsHandshake=55.99ms
```

Conclusion: the 15 s was Every Proxy's first CONNECT to a new CDN host; direct CDN from sentinel
returned 206 in 16.6 ms. Fix: direct CDN first with proxy fallback + per-row cookie snapshots +
RAM prebuffer. Post-fix: cold `Range 0-1023` TTFB **50–69 ms**; prefetched swipe **1.0–1.9 ms**.

### 7.2 Go tests — 30/30 PASS, 0 FAIL, 0 SKIP

`cd src && go test -count=1 -v ./...` → `ok toklib 17.98s`, 30 `--- PASS` lines (22 prior + 8 new:
`TestSingleflightCoalesces`, `TestPrebufRange`, `TestPaidEpisodeGuardAndQueue`,
`TestSeriesMergePlaylistsAndBackfill`, `TestCollectorResultPlaylistsMapped`,
`TestPropertySeriesOrderAndPaid` (rapid, 100 cases), `TestStaleSessionStateMachineAndWorker`,
`TestPerRowMediaCookiePersists`).

### 7.3 Live audit — `harness/verify_feed.py bin/toklib-linux-arm64` — 21/21 PASS (final run 11:16 UTC)

```
PASS  boot warm-up completed  home feed warm logged
PASS  warm home load < 500ms with feed slides  status=200 ttfb=33.4ms slides=14
PASS  home is feed template with infinite scroll  data-more=1
PASS  prefetched next feed batch returns instantly  items=8 ttfb=3.4ms buffer_ready=True overlap=0
PASS  cold video Range 0-1023 TTFB < 1s (206 MP4)  status=206 bytes=1024 range=bytes 0-1023/1191624 ttfb=68.9ms
PASS  warm video follow-up < 100ms  status=206 ttfb=7.6ms
PASS  video suffix range returns 416  status=416 range=bytes */1191624
PASS  prefetched swipe hits RAM in < 100ms  prefetch_fill=24.5ms cached=582936B swipe_ttfb=1.87ms
PASS  feed cover returns 200 image  status=200 type=image/jpeg bytes=1466852
PASS  creator profile loads via collector  status=200 slides=64 time=31.2s
PASS  creator slides expose Watch Full Drama links  links=56 series=8
PASS  live drama queue starts at Part 1, ordered  series=s_97a60b3887 labels=['Part 1', 'Part 2', 'Part 3'] of 8 queues
PASS  mid-series queues offer bounded Load earlier parts  queues_with_backfill=6
PASS  Part 1 episode streams 206 MP4  status=206 bytes=1024 range=bytes 0-1023/5069782 ttfb=12.8ms
PASS  login page renders behind the tunnel  status=200 bytes=1495
PASS  live QR PNG from TikTok login page  status=200 type=image/png bytes=7561 time=6.8s
PASS  login status reports awaiting scan  state=awaiting label=Waiting for scan
PASS  PWA assets and login page carry zero third-party URLs  bad=[]
PASS  served feed HTML carries zero third-party URLs  clean
PASS  server logged feed batches  batches=[('14', '0'), ('13', '0'), ('14', '0')]
INFO  live batches with dropped ads seen this run: 0 of 3
21/21 checks passed
```

`harness/verify_live.py bin/toklib-linux-arm64` on the same binary: **26/26 passed, 0 failed**
(`benchmarks/verify-live-pass3.log`); steady-state Go RSS 20.0 MB in that run.

### 7.4 Deep backfill and Part-1 live drama

- `/resolve?url=@ch1n3s3drama` (final run) → 64 slides, 56 Watch Full Drama links, 8 queues; the
  **hidden glory** queue `s_97a60b3887` is ordered Part 1, Part 2, Part 3 (all present, first
  episode Range 206 above).
- Earlier shallow queue `s_0b75bd0672` had 18 parts (Part 12…30). Clicking
  `/series/s_0b75bd0672?earlier=1` (deep profile, bounded 4 pages, 19.1 s) returned 27 slides
  `Part 2, 3, 4, 5, 6, 7, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 22, 23, 24, 25, 26, 27, 28,
  29, 30` (missing Part 1 beyond cap, Part 8 and Part 21 absent from profile); the `Load earlier
  parts` link stays for still-above-Part-1 queues. Saved: `benchmarks/pass3-series-deep-backfill.html`.

### 7.5 Headless PWA run (warm server + buffer ready)

```json
{"msToFirst":4024,"first":{"slides":14,"more":"1","caption":"Angazi..!😭😭🔥🔥#fypシ゚viral..."},
 "afterTap":{"playing":1,"videos":2,"title":"Feed · TokLib"},
 "mid":{"slides":23,"moreNote":"","moreHidden":true},
 "finalCount":23,"last":{"slides":23,"idsUnique":23,"hasCreatorBtn":true,"moreHidden":true},"errs":[]}
```
Scroll with the next batch buffered appended 9 more unique slides with no "Loading more" visible.
When the buffer was not ready yet on a cold server (earlier run), the same test showed
"Loading more" briefly and appended 5 after 13 → 18; normal viewing leaves >20 s for the prefetch.

### 7.6 Stale-session live check (08:56 UTC)

Forced `login-state.json` to `{"state":"active"}` with no auth cookies in the profile, started the
binary: log `personal feed failed (login session expired); trying clean session reset` →
`personal feed unavailable (login session expired); serving anonymous feed` → `feed batch: items=14
... personal=false` → `home feed warm: 14 slides`; state file became `{"state":"expired"}` (0600),
`/api/login/status` returned `{"enabled":true,"label":"Session expired — re-scan QR","state":"expired"}`,
and the home page header rendered that badge. QR live check: `/login` 200, `/login/qr.png` 200
PNG 7,561–7,637 B, perms profile dir 700 / state file 600. Actual phone scan is pending.

### 7.7 Second deletion pass and RSS

See `deletion-pass/PASS3-REPORT.md`: prod Go 3,634 → 3,615 non-comment lines (−19) in the pass, final
3,626 after per-row cookie hardening; collect.js 337 non-comment lines; tests 1,684 lines.
RSS at 09:16:59 UTC (warm + one buffered batch): Go server 18.8 MB; collector tree 819.7 MB summed
RSS (Node 177.8 MB + Chromium 641.9 MB summed across 6 processes, upper bound due to shared pages).
After SIGTERM no collector or Chromium processes remained.

---

## 8. Pass 3b follow-ups (16 Dec 2026, 11:35 SAST final binaries)

Binaries: arm64 `c371038356ee579b414bdee04781aa0d9664060664d5a03c06b2078c12dabb09`,
amd64 `35338b6df4935dff066447eafa73ed1034720248aa8d24e5a58b1bc20758b493`.

- Go suite: `go test -count=1 ./...` → `ok toklib 18.243s`; `-v` → **31** `--- PASS` lines (adds
  `TestMediaCookieRetryOnDenied`).
- `harness/verify_live.py`: **26/26 passed, 0 failed**.
- `harness/verify_feed.py`: **21/21 passed** (warm home 46.9 ms TTFB; prefetched batch 1.7 ms; cold video
  Range 45.1 ms; RAM swipe 2.16 ms; Part 1–3 queue; Part 1 episode 206 in 8.1 ms; QR PNG 7,398 B in 6.1 s).
- QR repeats on sentinel: `qr1 200 7,406 B 20.0 s`, `qr2..qr5 200 7,406 B 0.47 s` each.
- `hidden glory` Part 1: after a fresh profile collection `206 bytes 0-1023/5069782` in 27 ms; stored
  row before refresh was 403 with both its own cookie and no cookie.

---

## 9. Pass 3c — QR polling kill bug (16 Dec 2026, 12:10 UTC)

Final binaries: arm64 `000a3ceb84430901be959087b82645205279ba8fe7acf2d450bfce4bf160735e`,
amd64 `9d90a7b993515784d0efd34e71d8931e0f37e918bc9b9d993d213605c3dcfa14`.
- Go suite: 32/32 PASS (`TestWorkerSurvivesShortPollingTimeouts` added: 6 × 30 ms polls queued behind a
  400 ms slow worker command all return `context.DeadlineExceeded`, worker PID pointer unchanged, next
  quick command succeeds).
- Live storm (real binary, phone proxy): `/login/qr.png` 200 7,440 B in 23.5 s; 60 concurrent
  `/api/login/status` polls at 0.25 s intervals + feed collect; worker Node PID **105794 unchanged**;
  polls returned 200 in 3–28 ms after the QR finished; repeat QR 200 7,440 B in 0.46 s; diagnostic log
  `login status (awaiting): page_open=true title="Log in | TikTok" ... "Log in with QR code..."`.
- `harness/verify_live.py` 26/26 PASS; `harness/verify_feed.py` 21/21 PASS on final arm64 binary.
- Tariq's live probe (recorded in `Shared/ops/STATE.md` 13:52/13:54 SAST) proved the root cause: worker
  Node PIDs 3401355 → 3402934 → 3403635 → 3404027 and no auth cookies, while `login-state.json` stayed
  awaiting. Cause: `collectorWorker.call` killed the worker when an `/api/login/status` poll's 10 s
  context expired after waiting behind `login_qr`/collect.
