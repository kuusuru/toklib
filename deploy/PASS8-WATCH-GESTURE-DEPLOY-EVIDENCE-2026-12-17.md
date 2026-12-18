# TokLib watch swipe/scroll next-episode deploy — 17 Dec 2026

Gate: Tariq message `e62ca29f-e8bc-480c-a89b-3e71736fad96` (approved watch swipe-up / scroll-down next-episode build, binary-only swap). Operator: D&CM. Deploy window: 18:11 UTC restart; origin checks 18:11–18:12 UTC; public edge and gesture checks 18:13–18:20 UTC (20:11–20:20 SAST).

## Result

- **Deployed and live:** `/usr/local/bin/toklib` sha256 `e950202720c051d5937e9c133c0ad13964eecd99f54e63350cdaf55536a01f37` (14,549,154 B, root:root 0755). `collect.js` unchanged sha256 `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d` (62,247 B, root:root 0644).
- **Service:** active MainPID `3894988`, NRestarts `0`, ExecMainStatus `0`, active since `2026-12-17 20:11:36 SAST` (18:11:36 UTC). `login-state.json` `toklib:toklib` 0600 18 B `{"state":"active"}`; `/api/login/status` active/Signed in. Journal since restart: normal stop/start, listening `proxy=true, yt-dlp=true, collector=true`, `home feed warm: 9 slides`, feed batch `personal=true`, reserve `batches=9 items=53`; 0 matches for expired/session_reset/session import/personal feed failed/error/panic/fatal.
- **Public edge fresh, no purge needed:** public `/discover`, `/drama`, `/watch`, `/static/app.js`, `/static/app.css`, `/sw.js` hashes all match origin at the same moment; public static/sw are `CF-Cache-Status: REVALIDATED` with `Cache-Control: no-cache` and fresh hashes. No Cloudflare API changes or static purge performed. Cache Storage in both browser contexts only `toklib-shell-v4-57f151d80a01`, with cached app.js/css fresh hashes matching origin.
- **Watch gestures passed:** mobile 390x844 touch swipes ep1→ep2→ep3 and desktop 1280x800 wheel ep1→ep2→ep3, every episode video playing with HTTP 206 `video/mp4`; scrubber drag and controls exclusion left URL unchanged; open Episodes sheet information/list scroll and More dramas interaction left URL unchanged; Next anchor advanced ep3→ep4 with 206; last episode (79 of 79) had no Next control and stayed on same URL; `/discover`, `/drama` and `/mylist` scrolled normally on both contexts.
- **Residual / interpretation notes:** live hero CTA on drama `7716799289175790593` is `▶ Continue · Episode 3` to `/watch/7716808935906364690?t=0` because existing user progress rows for episodes 1–3 were already in the DB before tests (progress count 32 before; ep1/ep2/ep3 updated 17:41–18:05 UTC, pre-test). Episode 1 grid link `a.epcard[data-episode="1"]` still targets `/watch/7716808931527511314`, and episode 1 watch page plays; tests used direct episode 1 URL for the swipe chain without altering user progress. On 1280px desktop the More dramas strip has `scrollWidth == clientWidth == 1251` (all 8 cards fit, no overflow), so its wheel scrollLeft movement is 0 by layout; the episode URL stayed unchanged. pageErrors 0 and app-origin console errors 0; remaining console/failed noise is Cloudflare edge-injected Web Analytics beacon blocked by CSP (12 per context), plus browser `net::ERR_ABORTED` on superseded `/s/v/` range requests during navigation/seek (normal media cancellation) and internal speculation 503 refusals beside final 200 documents.

## Backup and install

- New backup root:root 0600 `/root/toklib.bin.pre-watchgestures.20261217T1810Z.bak`, 14,549,154 B, sha256 `68b6dc2e9bf87b0318150a9bed968edd2dabd81437a5cc9a03b2883a4bdf8627` (old live cache/SW-hardened binary). Prior backups preserved.
- `collect.js` verified unchanged `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d`; not replaced.
- Installed only approved arm64 binary `e950202720c051d5937e9c133c0ad13964eecd99f54e63350cdaf55536a01f37` to `/usr/local/bin/toklib` root:root 0755, 14,549,154 B.
- Restart 18:11:36 UTC; no env/WARP/profile/login-state/session/import/password/QR/npm changes.
- Note: first install attempt created backup under a temporary unexpanded `..bak` name before failing the stat guard; verified its sha256 equaled old live `68b6dc2e…`, renamed to the timestamped path above root:root 0600, preserved prior backups, then installed/restarted cleanly. No live file was changed by the failed attempt before the proper install.

## Origin checks (127.0.0.1:8787)

| Request | Status / headers | Body | Conditional |
|---|---|---|---|
| `/static/app.js` | 200; `Cache-Control: no-cache`; `ETag: "8d8c4eb0a29695db192c0e26d555bd5c5a578db464557755d9384eb03ad40b00"` | 48,675 B, sha256 `8d8c4eb0…0b00` | `If-None-Match` -> 304, 0 B, same ETag/no-cache |
| `/static/app.css` | 200; `Cache-Control: no-cache`; `ETag: "2111744d477064854808a3156b842a5405829f5b3304be2880b4001a66040456"` | 32,218 B, sha256 `2111744d…0456` | `If-None-Match` -> 304, 0 B, same ETag/no-cache |
| `/static/app.js?v=57f151d80a01` | 200; `no-cache`; same ETag | 48,675 B `8d8c4eb0…` | — |
| `/static/app.css?v=57f151d80a01` | 200; `no-cache`; same ETag | 32,218 B `2111744d…` | — |
| `/sw.js` | 200; `Cache-Control: no-cache`; `ETag: "b8b8e980fa0065125103570c0e12b4bf87864adbac9332ee751e033bb3590b8b"`; `Service-Worker-Allowed: /` | 2,277 B, sha256 `b8b8e980…0b8b` | — |

`/sw.js` contains `const CACHE = 'toklib-shell-v4-57f151d80a01';`, `cache: 'reload'`, `cache: 'no-cache'`, `ignoreSearch: true`; 0 `__SW_VERSION__`; no old cache version.

`/discover`: 200, 3.9 ms origin, `Cache-Control: no-store`, 20 plain `<a class="dramacard" href="/drama/{id}">` anchors, exactly one `/static/app.css?v=57f151d80a01` and one `/static/app.js?v=57f151d80a01`, 0 unversioned asset references. First cards `/drama/7716799289175790593`, `/drama/7713881830550082612`, `/drama/7717322520063857684`.

`/drama/7716799289175790593`: 200, `Cache-Control: no-store`, title `The Billionaire My Daughter Hired`, 79 episode elements. Hero CTA at check time: `<a class="bigplay" href="/watch/7716808935906364690?t=0">…Continue · Episode 3</a>` due existing user progress. Episode 1 grid link `<a class="epcard " href="/watch/7716808931527511314" data-episode="1">` present; episode 3 current marker points `/watch/7716808935906364690`.

`/watch/7716808931527511314`: 200, `Cache-Control: no-store`, `<main id="watchRoot" data-id="7716808931527511314" data-drama="7716799289175790593" data-series="s_672c95505c" data-episode="1" data-total="79" data-title="The Billionaire My Daughter Hired" …>`, `<video id="watchVideo" src="/s/v/7716808931527511314" …>`, Next anchor `<a class="railbtn" href="/watch/7716808904495090951" data-act="next" aria-label="Next episode">`, sheet note `Episode 1 · 79 episodes`, `#episodeList`/`#sheetMore`/`#watchPlayBtn`/`#watchScrub` present. Range `bytes=0-1023` on `/s/v/7716808931527511314` -> 206, `Content-Type: video/mp4`, `Content-Range: bytes 0-1023/6919271`.

Episodes API `/api/episodes/7716808931527511314`: 200, `ok:true`, `series.total=79`, 79 parts, paid count 0. IDs: ep1 `7716808931527511314`, ep2 `7716808904495090951`, ep3 `7716808935906364690`, ep4 `7716808935084264722`, ep79 `7716809132522671368`.

## Public edge vs origin (no stale edge assets; no purge)

Authenticated mobile/desktop Playwright contexts and signed-in OpenBot browser at `https://toklib.kuu.co.za`. No Cloudflare changes made.

| Path | Public | Origin | Body / notes |
|---|---|---|---|
| `/discover` at 18:20:23 UTC | 200, 16,873 B, sha256 `137ca85f4adc5ce5059f2330fa77eab92fb1ea53787154f6203144e8d53776f2`; `no-store`; DYNAMIC | 200, 16,873 B, same sha256 | Equal; new versioned links + 20 cards. (Earlier 18:13 fetch was 16,873 B `2016ab6f…`, also equal to origin then; dynamic discover content refreshed.) |
| `/drama/7716799289175790593` | 200, 21,937 B, sha256 `f7a1b5d0892ab7992276b259f74957f22c416e98b4e2aeabcbc8955520a2f299`; no-store; DYNAMIC | 200, 21,937 B, same sha256 | Equal; includes Continue Episode 3 from live progress |
| `/watch/7716808931527511314` | 200, 18,395 B, sha256 `504f3468ced9a397a5143d4fe7842368476df07fd5971cbf6a922c1213dd027b`; no-store; DYNAMIC | 200, 18,395 B, same sha256 | Equal |
| `/static/app.js` (and `?v=57f151d80a01`) | 200, 48,675 B, sha256 `8d8c4eb0a29695db192c0e26d555bd5c5a578db464557755d9384eb03ad40b00`; `no-cache`; `ETag: W/"8d8c4eb0…"`; `REVALIDATED` | 200, 48,675 B, same sha256; `no-cache`; `ETag: "8d8c4eb0…"` | Equal body hash; no stale HIT/age |
| `/static/app.css` (and `?v=57f151d80a01`) | 200, 32,218 B, sha256 `2111744d477064854808a3156b842a5405829f5b3304be2880b4001a66040456`; `no-cache`; `ETag: W/"2111744d…"`; `REVALIDATED` | 200, 32,218 B, same sha256; `no-cache`; `ETag: "2111744d…"` | Equal body hash |
| `/sw.js` | 200, 2,277 B, sha256 `b8b8e980fa0065125103570c0e12b4bf87864adbac9332ee751e033bb3590b8b`; `no-cache`; `ETag: W/"b8b8e980…"`; `REVALIDATED`; cache line `toklib-shell-v4-57f151d80a01` | 200, 2,277 B, same sha256; `no-cache`; `ETag: "b8b8e980…"`; `Service-Worker-Allowed: /` | Equal; no old cache version |

Public unversioned static before test showed fresh hashes immediately (`REVALIDATED`, 48,675 / 32,218 B), so no stale edge static was present and no purge was called. OpenBot signed-in browser cache keys after navigation: `["toklib-shell-v4-57f151d80a01"]`, service worker active; no old cache.

## Public browser gesture tests

Harness: Playwright + Chromium headless shell, temporary profiles under `/tmp/opencode`. Access login completed once via owner one-time email code sent to `mikaeelza@gmail.com` and read in Gmail web; cookies copied in memory to mobile/desktop contexts, not printed/saved. Each context had an init script blocking all non-GET `/api/*` fetch/XHR/beacon writes; each context logged `TEST_BLOCKED_WRITE POST /api/progress` once. Result JSON had raw flags; desktop `passed:false` only because `moreScrolled` was false from no horizontal overflow (details below); all required gesture/playback/URL/error checks pass in raw data.

### Desktop context (1280x800, no touch)

- `/discover` 200 title `Discover · TokLib`, 20 cards. After hard reload: Cache Storage keys only `toklib-shell-v4-57f151d80a01`; cached `/static/app.js` 48,675 B sha `8d8c4eb0…`, `/static/app.css` 32,218 B sha `2111744d…`, fresh matching origin. (Hard reload with `ignoreCache:true` bypassed SW controller for that document as Chrome does; registration active, cache only v4; normal OpenBot tab controller true.)
- Card tap -> `/drama/7716799289175790593`, title `The Billionaire My Daughter Hired · TokLib`, heading `The Billionaire My Daughter Hired`, Play/Continue `▶ Continue · Episode 3` href `/watch/7716808935906364690?t=0`, episode 1 link href `/watch/7716808931527511314`, 79 episode elements.
- Hero Continue -> `/watch/7716808935906364690`, root episode 3, video src `/s/v/7716808935906364690`; played `paused:false`, currentTime 0.65 s, readyState 4, error null; media 206 `video/mp4` `bytes 0-7598201/7598202`.
- Opened episode 1 `/watch/7716808931527511314`: next anchor href `/watch/7716808904495090951` (ep2), video playing (readyState 4), media 206 `bytes 0-6919270/6919271`.
- Wheel 1 on video safe point (448,360, target `VIDEO.watchvideo`): URL -> `/watch/7716808904495090951`, episode 2, video `paused:false` 0.67 s readyState 4 error null, media 206 `bytes 0-7312895/7312896`.
- Wheel 2: URL -> `/watch/7716808935906364690`, episode 3, video `paused:false` 0.65 s readyState 4 error null, media 206 `bytes 0-7598201/7598202`.
- Scrubber drag on episode 3: value `7 -> 804`, video time `0.66 s -> 51.46 s`, URL unchanged `/watch/7716808935906364690`.
- Wheel over `.watchbottom` (target `DIV.watchtime`, excluded): URL unchanged.
- Open Episodes sheet: note `Episode 3 · 79 episodes`; wheel over `#episodeList` scrolled `scrollTop 0 -> 320` px (`scrollHeight 906`, `clientHeight 279`), URL unchanged; More dramas strip has `scrollWidth 1251 == clientWidth 1251` (no overflow, 8 cards fit) so wheel `deltaX 260` moved `scrollLeft 0 -> 0`, URL unchanged; sheet closed after.
- Next anchor `/watch/7716808935084264722` clicked -> `/watch/7716808935084264722`, episode 4, video playing 0.63 s readyState 4 error null, media 206 `bytes 0-9573647/9573648`.
- Last episode `/watch/7716809132522671368`: title `The Billionaire My Daughter Hired · Episode 79 of 79 · TokLib`, root episode 79 total 79, video playing, next count 0, href null; wheel at safe point -> URL unchanged, stayed true.
- Normal page wheel scroll: `/discover` scrollY `0 -> 420` (height 2824, viewport 800), `/drama/7716799289175790593` `0 -> 420` (height 3037), `/mylist` `0 -> 420` (height 1358).
- Errors: pageErrors 0, app-origin console errors 0; Cloudflare beacon CSP console errors 12 (unique one message), beacon failed requests 12; app `/s/v/` `net::ERR_ABORTED` 5 (superseded range requests during navigation/seek); speculation `503 cf-speculation-refused` for internal prefetch beside final 200; blocked write 1.

### Mobile context (390x844, touch)

- `/discover` 200 title `Discover · TokLib`, 20 cards. After hard reload: Cache Storage keys only `toklib-shell-v4-57f151d80a01`; cached `/static/app.js` 48,675 B sha `8d8c4eb0…`, `/static/app.css` 32,218 B sha `2111744d…`, fresh matching origin.
- Card tap -> `/drama/7716799289175790593`, title/heading `The Billionaire My Daughter Hired`, hero `▶ Continue · Episode 3` `/watch/7716808935906364690?t=0`, episode 1 link `/watch/7716808931527511314`, 79 episode elements.
- Hero tap -> watch episode 3, video src `/s/v/7716808935906364690`, playing 0.89 s readyState 4 error null, media 206 `bytes 0-7598201/7598202`.
- Opened episode 1 `/watch/7716808931527511314`: next anchor ep2 `/watch/7716808904495090951`, video playing, media 206 `bytes 0-6919270/6919271`.
- Deliberate touch swipe up at safe point (136.5, 379.8, target `VIDEO.watchvideo`) via real CDP touchStart/move/end -> URL `/watch/7716808904495090951`, episode 2, video `paused:false` 0.65 s readyState 4 error null, media 206 `bytes 0-7312895/7312896`.
- Second touch swipe up -> URL `/watch/7716808935906364690`, episode 3, video `paused:false` 0.63 s readyState 4 error null, media 206 `bytes 0-7598201/7598202`.
- Touch drag scrubber episode 3: value `9 -> 814`, video time `0.64 s -> 52.10 s`, URL unchanged.
- Touch swipe starting on `.watchbottom` (target `DIV.watchtime`, excluded): URL unchanged.
- Open Episodes sheet: note `Episode 3 · 79 episodes`; touch swipe inside `#episodeList` scrolled `scrollTop 0 -> 199` px (`scrollHeight 906`, `clientHeight 307`), URL unchanged; horizontal touch swipe on More dramas scrolled `scrollLeft 0 -> 166` px (`scrollWidth 625`, `clientWidth 361`), URL unchanged; sheet closed after.
- Next anchor `/watch/7716808935084264722` tapped -> episode 4, video playing 0.70 s readyState 4 error null, media 206 `bytes 0-9573647/9573648`.
- Last episode `/watch/7716809132522671368`: title `...Episode 79 of 79 · TokLib`, root episode 79 total 79, video playing, next count 0; touch swipe up -> URL unchanged, stayed true.
- Normal touch scroll: `/discover` scrollY `0 -> 345` (height 2945, viewport 844), `/drama/7716799289175790593` `0 -> 894` (height 2788), `/mylist` `0 -> 514` (height 1358).
- Errors: pageErrors 0, app-origin console errors 0; Cloudflare beacon CSP console errors 12, beacon failed 12; app `/s/v/` `net::ERR_ABORTED` 6 (superseded range requests during navigation/seek); speculation 503 refusals beside final 200; blocked write 1. Mobile `passed:true`.

## Cleanup and guardrails

- No env/WARP/profile/login-state/session/import/password/QR/npm changes; no Cloudflare/DNS/tunnel/Access/config changes; no static purge.
- Test writes blocked in all browser contexts (`POST /api/progress` blocked; no bookmark writes): DB read-only before tests (18:13 UTC) progress 32, bookmarks 0, tested video IDs ep1/ep2/ep3 rows 1/1/1 (pre-existing with updated_at 17:41–18:05 UTC), ep4/last 0/0. DB after tests (18:20 UTC) progress 33, bookmarks 0, integrity ok; tested video IDs still 1/1/1/0/0 unchanged. The +1 total is a different video `7720254825354546471` updated at 18:20:04 UTC during the test window, not produced by our flows (we only played IDs ep1/2/3/ep4/ep79), left untouched as external live activity.
- Final service check: active MainPID `3894988`, NRestarts `0`, ExecMainStatus `0`; binary `e9502027…1f37`, collect.js `3838eb14…fd9d`; login-state active; `/api/login/status` active/Signed in; backup `/root/toklib.bin.pre-watchgestures.20261217T1810Z.bak` root:root 0600 14,549,154 B.
- Temporary Playwright profiles/scripts/result/log and one-time code files removed from `/tmp/opencode`. OpenBot browser tab left signed in on public `/discover`; no test data left by D&CM.
