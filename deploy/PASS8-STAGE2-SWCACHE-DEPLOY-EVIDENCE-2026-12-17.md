# TokLib Pass 8 Stage 2 cache/SW hardening deploy — 17 Dec 2026

Gate: Tariq message `25e6156a-9429-4be4-a492-024343c4e601` (approved cache/SW hardening hotfix). Operator: D&CM. Deploy window: 14:16–14:32 UTC (16:16–16:32 SAST).

## Result

- **Deployed and live:** arm64 binary sha256 `68b6dc2e9bf87b0318150a9bed968edd2dabd81437a5cc9a03b2883a4bdf8627` (14,549,154 B) and `collect.js` sha256 `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d` (62,247 B). Service active MainPID `3818987`, NRestarts `0`, ExecMainStatus `0`, active since `2026-12-17 16:16:44 SAST` (14:16:44 UTC).
- **Public stale static confirmed and purged:** before purge Cloudflare JNB still served Stage 2 `app.js`/`app.css` from cache (HIT, age ~1010 s, public,max-age=3600, old hashes `b800967e…`/`0983bead…`), while `/sw.js` already matched origin (`toklib-shell-v4-27bc24059ab0`, REVALIDATED). Purged exactly `https://toklib.kuu.co.za/static/app.js` and `https://toklib.kuu.co.za/static/app.css` at 14:26:45 UTC (`success:true`); no other Cloudflare/config/DNS/tunnel/Access change. After purge public static MISS then REVALIDATED with new hashes matching origin.
- **Browser checks passed** in mobile 390x844 Chromium: fresh clean context, warmed/PWA-restarted persistent context, and JavaScript-disabled context. Clean/warmed `/discover` cards -> `/drama/7716799289175790593` -> Play -> `/watch/7716808931527511314` -> video plays (206 `video/mp4`). Cache Storage contains only `toklib-shell-v4-27bc24059ab0` (no v3) with fresh Stage-2+ asset hashes. JS-disabled tap lands the same drama.
- **Residual:** Cloudflare edge injects the Web Analytics beacon (`static.cloudflareinsights.com/beacon.min.js/...`) which the app CSP `script-src 'self'` blocks; this causes 4 console errors/failed requests per flow (pageErrors 0, app-origin console errors 0). Internal speculation-prefetch returns a 503 beside the final 200 drama document (same edge behavior noted in the earlier public investigation). No live service or test-data issues remain.

## Backup and install

On control-plane (`ubuntu@100.69.70.68`, `sudo`):

- Prior backups preserved.
- New backups root:root 0600:
  - `/root/toklib.bin.pre-swcache.20261217T1416Z.bak` — 14,549,154 B, sha256 `a1a8c7f48d9f185df759120b84249a37e78a567a339e5e92e373feffd9aed8b4` (old Stage 2 binary)
  - `/root/toklib.collect.js.pre-swcache.20261217T1416Z.bak` — 62,247 B, sha256 `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d` (unchanged collector, backed up per gate)
- Installed:
  - `/usr/local/bin/toklib` root:root 0755, 14,549,154 B, sha256 `68b6dc2e9bf87b0318150a9bed968edd2dabd81437a5cc9a03b2883a4bdf8627`
  - `/opt/toklib/collector/collect.js` root:root 0644, 62,247 B, sha256 `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d`
- No env/WARP/profile/login-state/session/password/QR/npm changes. No test data left behind.
- Restart at 14:16:43 UTC; service active since 14:16:44 UTC (16:16:44 SAST), MainPID `3818987`, NRestarts `0`, ExecMainStatus `0`.
- `login-state.json`: `toklib:toklib` 0600, 18 B, `{"state":"active"}`; `/api/login/status`: `{"enabled":true,"label":"Signed in","notice":"","state":"active"}`.
- Journal since restart: normal stop/start, `toklib listening on 127.0.0.1:8787 (proxy=true, yt-dlp=true, collector=true)`, `home feed warm: 6 slides`; 0 matches for expired/session_reset/session import/personal feed failed/error/panic/fatal/warning.

## Origin checks (127.0.0.1:8787)

| Request | Status / headers | Body | Conditional |
|---|---|---|---|
| `/static/app.js` | 200; `Cache-Control: no-cache`; `ETag: "2dd207a4b9b8c609431e23f8481dc6b3a87377be1bdd498c5d13d7d8ec91e6e3"` | 41,728 B, sha256 `2dd207a4…91e6e3` | `If-None-Match` -> 304, 0 B, same ETag/no-cache |
| `/static/app.css` | 200; `Cache-Control: no-cache`; `ETag: "2111744d477064854808a3156b842a5405829f5b3304be2880b4001a66040456"` | 32,218 B, sha256 `2111744d…040456` | `If-None-Match` -> 304, 0 B, same ETag/no-cache |
| `/static/app.js?v=27bc24059ab0` | 200; `Cache-Control: no-cache`; same ETag | 41,728 B, sha256 `2dd207a4…` | — |
| `/static/app.css?v=27bc24059ab0` | 200; `Cache-Control: no-cache`; same ETag | 32,218 B, sha256 `2111744d…` | — |
| `/sw.js` | 200; `Cache-Control: no-cache`; `ETag: "9b9f68d90835602de23a707788969213bb093fc29b8a5874a98c8c234d5da04e"`; `Service-Worker-Allowed: /` | 2,277 B, sha256 `9b9f68d9…5da04e` | — |

`/sw.js` contains `const CACHE = 'toklib-shell-v4-27bc24059ab0';`, `cache: 'reload'`, `cache: 'no-cache'`, `ignoreSearch: true`; 0 `__SW_VERSION__` placeholders; no v3 name.

`/discover` (14:17:07 UTC): 200, 2.2 ms origin, `Cache-Control: no-store`, 20 plain `<a class="dramacard" href="/drama/{id}">` anchors, first cards `/drama/7716799289175790593`, `/drama/7713881830550082612`, `/drama/7717322520063857684`. Exactly one `/static/app.css?v=27bc24059ab0` and one `/static/app.js?v=27bc24059ab0`; 0 unversioned asset references; single script tag `<script src="/static/app.js?v=27bc24059ab0" defer>`.

## Public vs origin comparison

Public requests made through Cloudflare Access authenticated headless Chromium at `https://toklib.kuu.co.za` (owner one-time email code consumed; no Access config change). Origin fetched directly from `127.0.0.1:8787` over control-plane SSH.

### Before purge (14:26:15–14:26:18 UTC)

- `/static/app.js` public: 200, 41,637 B, sha256 `b800967e85c318c1…` (old Stage 2), `Cache-Control: public, max-age=3600`, `CF-Cache-Status: HIT`, `Age: 1010`, `Last-Modified: Thu, 17 Dec 2026 14:09:25 GMT` — **stale vs origin** 41,728 B `2dd207a4…`.
- `/static/app.css` public: 200, 32,169 B, sha256 `0983bead3871e3cb…` (old Stage 2), `Cache-Control: public, max-age=3600`, `CF-Cache-Status: HIT`, `Age: 1008`, `Last-Modified: Thu, 17 Dec 2026 14:09:27 GMT` — **stale vs origin** 32,218 B `2111744d…`.
- `/sw.js` public: 200, 2,277 B, sha256 `9b9f68d90835602d…` — **matches origin**; `Cache-Control: no-cache`, `ETag: W/"9b9f68d9…"`, `CF-Cache-Status: REVALIDATED`; `const CACHE = 'toklib-shell-v4-27bc24059ab0';`, reload/no-cache/ignoreSearch true, no v3. Edge was **not** serving a stale `sw.js`.
- `/discover` public: 200, 16,875 B, sha256 `574b47482076f7ac…`, `Cache-Control: no-store`, `CF-Cache-Status: DYNAMIC`; versioned CSS/JS links and 20 dramacard anchors.
- Side effect observed before purge: initial new v4 SW cache installed the then-public stale unversioned assets into Cache Storage (`b800967e…`/`0983bead…`); after purge, network-first fetch refreshed both cache entries and direct responses to fresh hashes.

### Purge action (only two allowed URLs)

- `POST https://api.cloudflare.com/client/v4/zones/c04150d884213aa7b20c69d0ef635bfe/purge_cache`
- Body: `{"files":["https://toklib.kuu.co.za/static/app.js","https://toklib.kuu.co.za/static/app.css"]}` at `14:26:45 UTC`; response `success: true`.
- No other URL, rule, DNS, tunnel, Access or config change; no service restart from purge.

### After purge (14:26:58–14:27:16 UTC)

| Path | Public | Origin | Body equal / notes |
|---|---|---|---|
| `/discover` | 200, 16,875 B, sha256 `574b47482076f7ac1691fbc90a1da1ef96cabffbab1325c1b909a7b215f54a35`; no-store; DYNAMIC | 200, 16,875 B, same sha256; no-store | Yes; versioned v4 links + 20 cards |
| `/drama/7716799289175790593` | 200, 21,895 B, sha256 `09891ec1607dc1f58c7d8417ca095a8aea2ca26bf19a7dc0716366946be73d40`; no-store; DYNAMIC | 200, 21,895 B, same sha256; no-store | Yes |
| `/static/app.js` | 200, 41,728 B, sha256 `2dd207a4b9b8c609…`; `no-cache`; `ETag: W/"2dd207a4…"`; first MISS then `CF-Cache-Status: REVALIDATED` | 200, 41,728 B, same sha256; `no-cache`; `ETag: "2dd207a4…"` | Yes; weak public ETag is edge form of same hash |
| `/static/app.css` | 200, 32,218 B, sha256 `2111744d47706485…`; `no-cache`; `ETag: W/"2111744d…"`; first MISS then `CF-Cache-Status: REVALIDATED` | 200, 32,218 B, same sha256; `no-cache`; `ETag: "2111744d…"` | Yes |
| `/sw.js` | 200, 2,277 B, sha256 `9b9f68d90835602d…`; `no-cache`; `ETag: W/"9b9f68d9…"`; REVALIDATED | 200, 2,277 B, same sha256; `no-cache`; `ETag: "9b9f68d9…"`; `Service-Worker-Allowed: /` | Yes; same v4 cache line |

Public static first request after purge: `CF-Cache-Status: MISS`, then `REVALIDATED` (no stale HIT, no old hash).

## Public browser tests (mobile Chromium 390x844)

Harness: temporary Playwright/headless-shell profiles under `/tmp/opencode` (removed after evidence). Access login completed once via owner email one-time code sent to `mikaeelza@gmail.com` and read in Gmail (Gmail MCP search lagged; Gmail web search showed current code); cookies copied in memory to new contexts, never printed or saved. All pages blocked POST `/api/progress` and `/api/bookmark` in-page; each flow logged 1 blocked `POST /api/progress`.

### Fresh clean context (new browser context, only Access cookies, no app cache/SW)

- `/discover`: 200, title `Discover · TokLib`; 20 `a.dramacard`; SW registration active `/sw.js`, controller true; Cache Storage keys only `["toklib-shell-v4-27bc24059ab0"]` (no v3).
- Before and after hard reload: cache entries include `/static/app.js` 41,728 B sha256 `2dd207a4…` and `/static/app.css` 32,218 B sha256 `2111744d…` (plus versioned copies after reload with same hashes); no v3.
- Tap first card: pointer hit `STRONG.dramatitle` inside anchor; landed `/drama/7716799289175790593`, title `The Billionaire My Daughter Hired · TokLib`, heading `The Billionaire My Daughter Hired`, Play link `▶ Play · Episode 1` href `/watch/7716808931527511314`, 79 episode elements.
- Tapped Play -> `/watch/7716808931527511314`, title `The Billionaire My Daughter Hired · Episode 1 of 79 · TokLib`; `#watchRoot` data-id `7716808931527511314`, episode `1`, total `79`, title `The Billionaire My Daughter Hired`; video src `/s/v/7716808931527511314`; controls play/scrub/speed/mute/episodes present.
- Video played: `paused:false`, `currentTime:2.97 s`, `readyState:4`, duration `65.79 s`, `error:null`; media `206`, `Content-Type: video/mp4`, `Content-Range: bytes 0-6919270/6919271`, `Cache-Control: private, max-age=300`, `CF-Cache-Status: DYNAMIC`.
- Errors: pageErrors 0; only console error/failed request was Cloudflare-injected `https://static.cloudflareinsights.com/beacon.min.js/vce701823e78c4301a35b7e07294d87301792088814092` blocked by app CSP `script-src 'self'` (4 occurrences across navigate/reload/drama/watch). A 503 speculation-prefetch response for `/drama/7716799289175790593` appeared beside the final 200 document.

### Previously-visited / PWA warmed context (persistent profile, browser closed and relaunched)

- Same profile reused after login visit; browser closed and relaunched with same profile so Access cookie, SW and Cache Storage persisted.
- `/discover` 200, title `Discover · TokLib`, SW controller true, registration active `/sw.js`; cache names only `["toklib-shell-v4-27bc24059ab0"]` (no v3); before and after hard reload `/static/app.js` 41,728 B `2dd207a4…` and `/static/app.css` 32,218 B `2111744d…` (unversioned + versioned entries fresh).
- Tap card -> `/drama/7716799289175790593` title/heading/Play `▶ Play · Episode 1` `/watch/7716808931527511314`; tap Play -> watch page same metadata/controls; video played `paused:false`, `currentTime:3.01 s`, `readyState:4`, `error:null`; media 206 `video/mp4` `bytes 0-6919270/6919271`, private max-age=300, DYNAMIC.
- Errors same as clean: pageErrors 0; only Cloudflare beacon CSP console error/failed request (4); internal speculation 503 beside 200.
- Extra old-cache cleanup probe: created a `toklib-shell-v3` cache with a probe entry on the configured public origin, then registered/activated public `/sw.js`; once active, Cache Storage keys were only `toklib-shell-v4-27bc24059ab0` (v3 probe gone) with fresh `/static/app.js` 41,728 B `2dd207a4…` and `/static/app.css` 32,218 B `2111744d…`.

### JavaScript-disabled context

- New context with `javaScriptEnabled:false` and same Access cookies; `/discover` 200, title `Discover · TokLib`, 20 `a.dramacard`, first href `/drama/7716799289175790593`.
- Tapped first card with JS disabled -> URL `/drama/7716799289175790593`, title `The Billionaire My Daughter Hired · TokLib`, body shows `LIMITED FREE`, `The Billionaire My Daughter Hired`, `79 EP`, `▶ Play · Episode 1`. Passed; no page/console errors recorded.

## Test-data and service guardrails

- Browser requests blocked in-page: clean and warmed each attempted `POST /api/progress` once and were blocked; no POST/bookmark reached server. No `/api/login/password`, QR, import, reset, or env/profile changes.
- Control-plane SQLite read-only check before and after all browser tests: progress `21 -> 21`, bookmarks `0 -> 0`, tested video id `7716808931527511314` rows `0`, `pragma integrity_check` `ok`.
- Service after tests: active MainPID `3818987`, NRestarts `0`, ExecMainStatus `0`; installed hashes unchanged `68b6dc2e…8627` / `3838eb14…fd9d`; login-state `{"state":"active"}`; `/api/login/status` active/Signed in; journal bad-pattern matches 0.
- Temporary Playwright profiles/scripts/results and one-time code files removed from `/tmp/opencode`.
