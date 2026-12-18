# Deploying TokLib Pass 3 (warm collector, prefetch, QR login)

Pass 3 changes what the VPS needs: a warm Node collector worker + Chromium (long-lived), direct CDN
media (no phone proxy on the media path when CDN allows), a persistent profile directory for the
optional QR login, and ~1 GB RAM headroom for the browser tree.

## 1. Binaries (built on sentinel 16 Dec 2026 11:20 SAST)

- `bin/toklib-linux-arm64` sha256 `f84c499bba8206d8e6f654a506844142d258b128f72d2dc28e036fde44531eb3`
- `bin/toklib-linux-amd64` sha256 `5745cf3c5f4207d064cd4e3b7acaef4aa189bf20609466c2e5d7c313380b823e`

Copy the matching binary to `/usr/local/bin/toklib` and refresh `/opt/toklib/collector/`:

```bash
sudo install -m 0755 toklib-linux-amd64 /usr/local/bin/toklib
sudo mkdir -p /opt/toklib/collector
sudo cp src/collector/collect.js src/collector/package.json /opt/toklib/collector/
cd /opt/toklib/collector && sudo npm install --omit=dev
```

Node 20+ and Chromium are installed as before (`deploy/COLLECTOR.md` earlier steps / README). If the
old one-shot install worked, only the new `collect.js` and binary need replacing.

## 2. Environment (`/etc/toklib/toklib.env`)

```
TOKLIB_ADDR=127.0.0.1:8787
TOKLIB_DATA_DIR=/var/lib/toklib
UPSTREAM_PROXY=http://100.119.252.106:59338

TOKLIB_COLLECTOR=/opt/toklib/collector/collect.js
TOKLIB_CHROME=/usr/bin/chromium
TOKLIB_COLLECTOR_WORKER=1
TOKLIB_COLLECTOR_WORKERS=3
TOKLIB_PROFILE_PAGES=3
TOKLIB_FEED_TTL=3m
TOKLIB_FEED_BUFFER_ITEMS=50
TOKLIB_FEED_MAX_ITEMS=30
TOKLIB_COLLECT_TIMEOUT=75s
TOKLIB_PROFILE_DIR=/var/lib/toklib/chrome-profile
TOKLIB_MEDIA_DIRECT=1
TOKLIB_PREBUF_BYTES=1048576
TOKLIB_PREBUF_ENTRIES=4
# TOKLIB_NO_SANDBOX=1   only if Chromium refuses to start in the sandbox
```

- **`TOKLIB_PROFILE_DIR` is now required for `/login`.** Create/own it as the service user; the app
  enforces `0700`. Empty disables login (the rest still works anonymously). Its stale-state problem is
  fixed: an empty item list / auth expiry triggers a clean reset (auth cookies kept, guest cookies and
  `tiktok.com` storage wiped) and anonymous fallback with a "Session expired — re-scan QR" badge.
- `TOKLIB_MEDIA_DIRECT=1` (default) fetches CDN media directly from the VPS and falls back to the phone
  proxy on 401/403/410. This removes the ~15 s first-byte stall measured on the phone proxy path.
- systemd: `WorkingDirectory=/opt/toklib`; the service needs about **1 GB free RAM per warm
  Node/Chromium worker** (default pool is 3: worker 0 keeps login/session, 2 collect feed batches in
  parallel; ~3 GB free RAM on a 12 GB host). CPU is light at idle. `TOKLIB_COLLECTOR_WORKERS=2` cuts
  memory at the cost of one feed collector; `1` uses only the session worker.
- Keep `TOKLIB_ADDR=127.0.0.1:8787`; publish only through the Cloudflare Tunnel with Access. `/login`
  must stay behind that Access gate. No public origin port.

## 3. Live checks through the tunnel (or on the VPS)

```bash
curl -sS -m 5 -o /dev/null -w 'home ttfb=%{time_starttransfer}s code=%{http_code}\n' https://<tunnel-host>/
curl -sS -m 90 "https://<tunnel-host>/api/feed?exclude=<seen ids>" | head -c 200
# cold video: use the first data-id from /, should be 206 in well under 1 s:
curl -sS -m 20 -H 'Range: bytes=0-1023' -D - -o /dev/null "https://<tunnel-host>/s/v/<id>"
# drama queue starting at Part 1:
curl -sS -m 90 "https://<tunnel-host>/resolve?url=%40ch1n3s3drama" | grep -o '/series/s_[a-f0-9]*' | sort -u
# login page + QR (do not scan on the VPS; Mikaeel scans from his phone once /login is reachable):
curl -sS -m 70 -o /tmp/qr.png -w 'qr=%{http_code} bytes=%{size_download}\n' https://<tunnel-host>/login/qr.png
```

On the VPS itself, `python3 harness/verify_feed.py /usr/local/bin/toklib` runs the 21-check Pass 3
audit (warm home <500 ms, instant prefetched batch, cold video <1 s, RAM swipe <100 ms, Part-1 queue,
QR PNG, zero third-party shell URLs) and writes `benchmarks/feed-verify.json`. Pass the same env.
`python3 harness/verify_live.py /usr/local/bin/toklib` is the 26-check core audit.

## 4. Login scan (Mikaeel only)

After the tunnel deploys, open `https://<tunnel-host>/login` (through Access), scan the QR with the
TikTok app, confirm. `/login` polls `/api/login/status`; on success the badge changes to Signed in and
the home `/` feed switches to the logged-in For You feed. Auth cookies stay in the server profile.
If TikTok expires it, the home page shows "Session expired — re-scan QR" and serves the anonymous feed.

Known TikTok behaviour: profile pages can be rate-limited temporarily after ~10 rapid browser loads
from one IP (empty 200 body or 403); more pages per load are bounded (`TOKLIB_PROFILE_PAGES`, deep
backfill max 4). Feed scrolling kept working through the throttle. TokLib caches creators for 10 min
and surfaces a try-again note; it does not bypass the limit.

## 5. Pass 7 — copied browser session + login-gated drama links (17 Dec 2026)

Build artifacts:

- `bin/toklib-linux-arm64` sha256 `0bed07b10a796a63a2ec0f40e839b980c91105897e6d8c3b8e7ee730a42b78e1`
- `bin/toklib-linux-amd64` sha256 `c4b42f17076d37c80a2d1043e7f3c59d1379a9c2d68373bf71bdb2b94efec62c`
- `src/collector/collect.js` sha256 `84ce20f4248ee74e7a7484e482c3c9f6f07cf7c3933907c01b5d8da2d3178546`

No env change and no `npm install` needed. After the production gate is approved:

1. Back up `/usr/local/bin/toklib` and `/opt/toklib/collector/collect.js`, then install the arm64 binary
   and refreshed `collect.js` (same paths as section 1; keep mode 0755 / service ownership).
2. Put the browser session export (Playwright cookie JSON taken from the signed-in OpenBot server
   browser; never paste it into chat or a shared file) at the profile drop path, owned by the service
   user and mode 0600:
   `sudo install -o toklib -g toklib -m 600 <session-export.json> /var/lib/toklib/chrome-profile/session-import.json`
3. Restart `toklib` cleanly. On startup Go hands the cookies to worker 0 (`session_import`), which
   writes them into the persistent Chromium profile, deletes the drop file, and marks
   `login-state.json` as `active`. Journal shows `session import: copied browser session loaded;
   login=active`. A missing file is ignored on later restarts (the profile stays signed in); a bad
   file is logged without cookie values and kept for inspection.
4. Verify read-only on control-plane:
   - `curl -sS http://127.0.0.1:8787/api/login/status` → `"state":"active"` (`Signed in`).
   - `curl -sS -m 90 'http://127.0.0.1:8787/resolve?url=https%3A%2F%2Fwww.tiktok.com%2F%40fantasticdrama111%2Fvideo%2F7711316667040681236'`
     → HTTP 200 with one slide (`data-id="7711316667040681236"`, `data-play="/s/v/7711316667040681236"`).
   - `curl -sS -m 30 -H 'Range: bytes=0-1023' -D - -o /dev/null http://127.0.0.1:8787/s/v/7711316667040681236`
     → `206`, `Content-Type: video/mp4`, `Content-Range: bytes 0-1023/16817897`.
   - `ls /var/lib/toklib/chrome-profile/session-import.json` → absent (consumed and removed).
   - Do not trigger `/api/login/password` or `/login/qr.png`; the copied session is already signed in.
5. Session notes: worker 0 owns the signed-in profile; the single-video resolver loads the video page
   in that context (`collect.js` mode `video`, `useSession: true`) only when `login_state=active`.
   Logged-out requests never use the session; paid/locked items still map as paid and never stream.
   Verified locally on sentinel and through a temp profile on control-plane via WARP (session import
   logged in; drama item returned with 2 bitrate variants); production service was not modified by
   the build/QA pass.

## 6. Pass 7b hotfix — single-video isAd drama link (17 Dec 2026)

Build artifacts (binary-only change; `collect.js` is unchanged):

- `bin/toklib-linux-arm64` sha256 `dd5c9ec43676da0c473fd04df7b323ff0334fbadea2f6c0b53080edf3c9acec0`
- `bin/toklib-linux-amd64` sha256 `d5477b9cba15403b8043824c551a468ecd9518981e98823997e3198b10701d11`
- `src/collector/collect.js` sha256 `84ce20f4248ee74e7a7484e482c3c9f6f07cf7c3933907c01b5d8da2d3178546` (unchanged)

Reason: the signed-in `mode=video` collector returns the real drama episode `itemStruct`, but
TikTok sets `isAd:true` on it despite `dramaInfo` + playable `playAddr`/`downloadAddr`, so Go dropped
it. The fix allows that lone `isAd` signal only in collector `mode=video` for an item with
non-empty `dramaInfo` and an HTTP `playAddr` or `downloadAddr`; feed/profile ad dropping is
untouched, other ad/live flags still drop, and paid/locked items map as Paid with no play route or
video media row. No env, npm, WARP/proxy, config or session-import changes.

After Tariq approves the production gate:

1. Back up `/usr/local/bin/toklib` on control-plane (`install -m 0600` or `cp -p` to a root-only
   backup). Do not touch `/opt/toklib/collector/collect.js`, `/etc/toklib/toklib.env` or the profile.
2. Install only the approved arm64 binary at `/usr/local/bin/toklib` with mode 0755, restart
   `toklib` cleanly, and confirm the installed sha256 equals
   `dd5c9ec43676da0c473fd04df7b323ff0334fbadea2f6c0b53080edf3c9acec0`.
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` → `active`; installed `/usr/local/bin/toklib` sha256 matches.
   - `curl -sS http://127.0.0.1:8787/api/login/status` → `"state":"active"` (`Signed in`), with no
     re-import and no password/QR call.
   - `curl -sS -m 90 'http://127.0.0.1:8787/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F'`
     → HTTP 200 with one slide for `data-id="7715280724953156885"` and local play route
     `data-play="/s/v/7715280724953156885"`.
   - `curl -sS -m 30 -H 'Range: bytes=0-1023' -D - -o /dev/null http://127.0.0.1:8787/s/v/7715280724953156885`
     → HTTP 206 with `Content-Type: video/mp4`.
   - Confirm no password/QR endpoint was called and env/collect.js/WARP are unchanged.
4. If verification fails, restore the backed-up binary, restart cleanly and report; no alternate
   login or session re-import.

## 7. Pass 8 Stage 1 — drama episode selector (17 Dec 2026)

Build artifacts (collect.js changed, deploy both files):

- `bin/toklib-linux-arm64` sha256 `811653f4e46403be14b664eaef15427d0dacc37e8c4c4300e3b7f3a33871c865`
- `bin/toklib-linux-amd64` sha256 `48aed670b6923baf34ad19f7e1b925a9e7e7c2ce92554dfced7af2f0298b998d`
- `src/collector/collect.js` sha256 `725ca3f959829306e526a7cea3a79deeba5a103b7838843e8449ff603920af99`

What changed: signed-in collector `mode=episodes` calls TikTok's real
`/api/drama/episode/item_list/` (pages of 29 via page-context fetch with the persistent session)
and builds the ordered 116-episode `DramaSeries`; `GET /api/episodes/{videoId}` caches series,
episode videos and media rows; drama pages show `Episodes` and `Next` controls with a mobile bottom
sheet (current highlighted, paid/locked disabled and skipped, Retry on partial/error). No env,
npm, WARP/proxy, profile/session or password/QR change. Stage 2 (recommendations/detail/discover)
is not in this artifact.

After Tariq approves the production gate:

1. On control-plane back up `/usr/local/bin/toklib` and `/opt/toklib/collector/collect.js` to
   root-only files. Do not touch `/etc/toklib/toklib.env`, WARP/proxy or the browser profile.
2. Install the arm64 binary at `/usr/local/bin/toklib` (0755) and the new `collect.js` at
   `/opt/toklib/collector/collect.js` (0644, preserving live ownership), then restart `toklib`
   cleanly. Confirm installed hashes match the three artifacts above.
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` → `active`; both installed hashes match.
   - `curl -sS http://127.0.0.1:8787/api/login/status` → `"state":"active"` (`Signed in`), with no
     re-import and no password/QR call.
   - `curl -sS -m 90 'http://127.0.0.1:8787/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F'`
     → HTTP 200 with `data-id="7715280724953156885"`, `data-play="/s/v/7715280724953156885"`,
     `data-label="Episode 1"`, `data-part="1"`, `data-act="episodes"`, `data-act="next"` and the
     `episodeSheet` / `episodeList` elements.
   - `curl -sS -m 30 -H 'Range: bytes=0-1023' -D - -o /dev/null http://127.0.0.1:8787/s/v/7715280724953156885`
     → HTTP 206 `video/mp4`.
   - `curl -sS -m 90 http://127.0.0.1:8787/api/episodes/7715280724953156885` → HTTP 200, `ok:true`,
     `series.total == 116`, `series.parts` length 116, labels `Episode 1` … `Episode 116`, ordered
     1..116, `paid_parts` matching any `video.paid:true` entries. Paid/locked entries must have
     `video.play:""` and `video.has_play:false`; no paid part may have a `/s/v/` media row.
   - Read the episode-2 id from `series.parts[1].video.id` in that response, then
     `curl -sS -m 30 'http://127.0.0.1:8787/resolve?url=<episode-2-id>'` → HTTP 200 with that
     `data-id`, `data-label="Episode 2"`, `data-play="/s/v/<episode-2-id>"`, and Range `bytes=0-1023`
     on that play route → HTTP 206 `video/mp4`.
   - In a mobile browser, tap `Episodes`: the sheet lists all 116 numbered episodes with the
     current episode highlighted; paid/locked items (if any in the returned list) are disabled and
     marked `Paid`; `Next` opens episode 2.
4. If verification fails, restore both backups, restart cleanly and report; do not trigger
   password/QR or re-import the session.

## 8. Pass 8 Stage 1 login-state hotfix (17 Dec 2026)

Build artifacts (collect.js unchanged — binary-only deploy):

- `bin/toklib-linux-arm64` sha256 `80c6a941c546447990605f54d4f010e094792de8c730c4fe2b0df41cb1a57b25`
- `bin/toklib-linux-amd64` sha256 `a7dc8eb4b11411ff53665d413adad9ce4091013428bc908235d8ae26a21a01f4`
- `/opt/toklib/collector/collect.js` stays sha256 `725ca3f959829306e526a7cea3a79deeba5a103b7838843e8449ff603920af99` (already installed with Stage 1; verify, do not replace)
- `web/app.js` stays sha256 `dd35e6e687cc0374310576a5f7dd74a658b7d74296c55fa6989a3b2357f3f341`

What changed: `CollectFeedSession`/`collectSessionFeed` now treat only the worker's explicit
`code:"session_expired"` as an expired login. Browser-closed, worker-exit, empty-feed and
context-canceled/deadline errors keep the login state active, never persist `expired` to
`login-state.json`, never call `session_reset` against a dying worker, and return the error so
`collectFeedOnce` serves the anonymous feed for that request only. Genuine `session_expired` still
tries one clean reset and expires when unusable. No change to Stage 1 episode selector, playback,
collect.js, env, WARP/proxy, npm or profile/session data.

After Tariq approves the production gate (D&CM restores login state from the existing signed-in
profile first; no password/QR/re-import):

1. On control-plane confirm the restored `login-state.json` is `{"state":"active"}` and back up
   `/usr/local/bin/toklib` to a root-only file. Do not touch `/etc/toklib/toklib.env`, WARP/proxy,
   the browser profile or `collect.js`.
2. Install the arm64 binary at `/usr/local/bin/toklib` (0755), then restart `toklib` cleanly.
   Confirm installed binary hash `80c6a941…7b25` and collect.js hash `725ca3f9…0af99` (0644).
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` → `active`; installed binary + collect.js hashes match.
   - `curl -sS http://127.0.0.1:8787/api/login/status` → `"state":"active"` (`Signed in`);
     `login-state.json` still `{"state":"active"}` after restart; journal shows no `expired`
     transition and no `personal feed failed (...) trying clean session reset` line.
   - `curl -sS -m 90 'http://127.0.0.1:8787/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F'`
     → HTTP 200 with `data-id="7715280724953156885"`, `data-play="/s/v/7715280724953156885"`,
     `data-label="Episode 1"`, `data-act="episodes"` / `"next"`.
   - Range `bytes=0-1023` on `/s/v/7715280724953156885` → HTTP 206 `video/mp4`.
   - `GET /api/episodes/7715280724953156885` → HTTP 200, `ok:true`, `series.total == 116`, 116
     ordered parts labeled `Episode 1` … `Episode 116`; paid parts (none in the live capture for
     this drama) have `video.play:""` and `video.has_play:false`.
   - Read episode 2 id from `series.parts[1].video.id`; `/resolve?url=<id>` → HTTP 200 Episode 2,
     its play route Range `bytes=0-1023` → HTTP 206 `video/mp4`.
4. If verification fails, restore the backed-up binary, restart cleanly and report; no password/QR
   call and no session re-import.

## 9. Pass 8 Stage 1 episodes navigation-race hardening (17 Dec 2026)

Build artifacts (collect.js changed — deploy both files):

- `bin/toklib-linux-arm64` sha256 `803f2da89401fe1c5018410ef4732db565445d84aac3ffe6e883c8a756055387`
- `bin/toklib-linux-amd64` sha256 `f4825a8fa3228bbe7d789f1d1e24e6d0a05c61bc3d0daf8335d8956587c3071b`
- `src/collector/collect.js` sha256 `917e827aeac919c0ee828be82bf1c60513ee35de905494c474322deb616e5ed1`
- `web/app.js` unchanged sha256 `dd35e6e687cc0374310576a5f7dd74a658b7d74296c55fa6989a3b2357f3f341`

What changed: `captureEpisodes` retries the episode-list `page.evaluate` once after a 350 ms
re-wait if TikTok's home page replaces its document during the fetch (`Execution context was
destroyed`, `Cannot find context`, navigation/frame detached). A failed evaluate returns nothing,
so a retry starts from the first cursor and never merges a partial list twice; the signed-in
context/cookies stay intact. `CollectDramaEpisodes` retries the worker call once after 300 ms only
for that exact navigation-race error string; browser-closed/target-closed/HTTP/rate-limit errors
and `code:"session_expired"` are never retried. No login-state, env, WARP/proxy, npm, password/QR
or session-import change.

After Tariq approves the production gate:

1. On control-plane back up `/usr/local/bin/toklib` and `/opt/toklib/collector/collect.js` to
   root-only files. Do not touch `/etc/toklib/toklib.env`, WARP/proxy or the browser profile.
2. Install the arm64 binary at `/usr/local/bin/toklib` (0755) and the new `collect.js` at
   `/opt/toklib/collector/collect.js` (0644, preserving live ownership), then restart `toklib`
   cleanly. Confirm installed hashes match the three artifacts above.
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` → `active`; installed binary + collect.js hashes match.
   - `curl -sS http://127.0.0.1:8787/api/login/status` → `"state":"active"` (`Signed in`);
     journal shows no expired/reset lines.
   - First call after restart:
     `curl -sS -m 90 http://127.0.0.1:8787/api/episodes/7715280724953156885` → HTTP 200 on the
     first attempt, `ok:true`, `series.total == 116`, 116 ordered parts labeled `Episode 1` …
     `Episode 116`, no 502. (Any navigation-race log line should say retrying once and recovery
     should be transparent in the same response.)
   - `curl -sS -m 90 'http://127.0.0.1:8787/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F'`
     → HTTP 200 Episode 1 `data-id="7715280724953156885"`, `data-play="/s/v/7715280724953156885"`,
     `data-act="episodes"` / `"next"`.
   - Range `bytes=0-1023` on `/s/v/7715280724953156885` → HTTP 206 `video/mp4`; episode 2 id from
     `series.parts[1].video.id` resolves and streams Range 206.
4. If verification fails, restore both backed-up files, restart cleanly and report; no password/QR
   call and no session re-import.

## 10. Pass 8 Stage 2 — Discover, drama detail, dark player, My List (17 Dec 2026)

Build artifacts (final watch-gesture build 17 Dec 20:02 SAST; collect.js unchanged and already
matches live `3838eb14…fd9d` — binary-only swap):

- `bin/toklib-linux-arm64` sha256 `e950202720c051d5937e9c133c0ad13964eecd99f54e63350cdaf55536a01f37`
- `bin/toklib-linux-amd64` sha256 `10ffefc7ae90ab2c7fa15244565e25c1bd7ace416acb3049253729a610c2f68b`
- `src/collector/collect.js` sha256 `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d`

What changed: signed-in collector worker `mode=dramas` (`captureDramas`) fetches real TikTok
`/api/drama/theme/drama_list/` (themeType 10 Popular, 9 New, 7 Ranking, optional tagIDList),
`/api/drama/filter/category_list/`, `/api/drama/detail/`, `/api/drama/recommend/drama_list/`
(dramaID + authorUID) and `/api/search/general/full/` (filtered to unique dramas with dramaInfo),
returning only compact allowlisted fields and session cookies kept server-side for cover proxy.
New pages: `/discover` (real Popular/New/Ranking/Categories lists + search), `/drama/{id}` (real
detail, 116-episode grid with paid locked/skipped, Play/Continue, My List, Share, creator, real
More like this), `/watch/{id}` (dark portrait player with real back/creator/Share/My List/Episodes
sheet/Next-or-locked/scrubber/speed/mute/play-pause, progress save+resume, end-of-video Up next +
real recommended dramas) and `/mylist` (saved dramas, creators/queues, continue watching). Service
worker cache bumped `toklib-shell-v3`. Unexposed ratings/year/seasons/download/coins omitted. No
password/QR/env/session/login-state/WARP/proxy changes.

Gate fixes (17 Dec 12:25): `GET /resolve?url=<single video link>` now returns `302 Found` with
`Location: /watch/{videoID}` (preserving `?t=<ms>` when valid) instead of the old feed slide.
Paid/locked video links go to the same `/watch/{videoID}` locked page, which renders no `<video>`,
no `watchVideo` and no `/s/v/` route. `/resolve?url=@handle`, playlist links and `/series/{id}` keep
the feed flow unchanged. The watch Episodes sheet (`#episodeSheet`) now has a "More dramas" section
(`#sheetMore`) below the scrollable 116-episode grid, using the same real recommend/drama_list
`.Suggestions` as the end card (cover `/s/d/{id}` if present, title, EP label, link `/drama/{id}`);
omitted when suggestions are empty. The sheet stays capped at 72dvh and the episode grid remains
scrollable to episode 116.

Cache/PWA hardening (17 Dec 15:52 SAST): embedded assets (`app.js`, `app.css`, `sw.js`, manifest,
icons) are served with `Cache-Control: no-cache` and a content SHA-256 `ETag` (`If-None-Match` →
`304 Not Modified`). Every HTML page references content-versioned
`/static/app.css?v=57f151d80a01` and `/static/app.js?v=57f151d80a01` (12 hex chars of a SHA-256
over all embedded web files). `/sw.js` injects that hash into
`const CACHE = 'toklib-shell-v4-57f151d80a01'`; install fetches each shell URL with
`cache: 'reload'` (bypasses HTTP cache), activate deletes older caches and claims clients, static
requests are network-first with `cache: 'no-cache'` and update the cache, and offline falls back
to cached assets ignoring `?v=` queries. `/s/` and `/api/` remain direct-to-server passthrough;
navigation stays network-first with cached offline fallback. `/discover` cards are plain
`<a class="dramacard" href="/drama/{id}">` anchors with no inline JS/overlay; `.discwrap` is a
relative z-index:1 layer. New binary hashes reflect these web assets plus the 12:25 gate fixes.

Watch swipe/scroll next episode (17 Dec 20:02 SAST): on `/watch/{id}` for a drama episode only,
a deliberate finger-up swipe (touch) or scroll-down wheel (desktop) triggers the existing Next
control, so free next `/watch/{id}` navigation, player controls/autoplay and the paid/locked stop
stay in one code path. Thresholds: arming 500 ms after load; swipe 64 px with 1.5× vertical
dominance (touchmove consumed only after 12 px vertical intent on the player); wheel 80 px
accumulated, gesture gap 220 ms. Excluded start/target elements: `#watchScrub`, `.watchbottom`,
`.watchrail`, `.watchtop`, `#watchPlayBtn`, `.wctl`, `.railbtn`, `#episodeSheet`,
`#episodeBackdrop`, `#sheetMore`, `#endCard`, `.endcard`, buttons/links/inputs/
`role=button`/contenteditable. Gestures are ignored while the Episodes sheet or end card is open
(so sheet and More dramas scroll normally), while an advance is in flight (single advance per
gesture; locked Next cooldown 450 ms) and at the last episode (no Next control, no wrap). No
previous-episode swipe added: `/api/episodes/{videoId}` returns the full ordered `series.parts`
(next and previous both derivable), but the request was next only. No animations added; existing
`prefers-reduced-motion` CSS applies and no hover-only gating. Tests: `src/watch_gesture_test.go`
runs `src/watch_gesture_node_test.js` (8 synthetic scenarios: arming, thresholds, diagonal jitter,
scrubber/control exclusions, open sheet/More dramas exclusion, one-advance-per-fast-flick/load,
last-episode no-wrap, paid/locked reuse of Next with no paid media) plus the served markup/next
contract test; full Go suite **62/62 PASS**, `node --check web/app.js web/sw.js collector/collect.js`
OK, cache/SW/ETag tests pass. Local Playwright (temp harness removed): mobile 390×844 swipe
ep1→2→3 with media Range 206, scrubber/control swipe no change, open sheet scroll 310 px + More
dramas no change, ep116 no wrap; desktop wheel ep1→2→3 Range 206, scrubber/control no change,
open sheet scroll 300 px, ep116 no wrap; normal scroll `/discover` 0→625, `/drama/...` 0→656,
`/mylist` 0→678 (mobile) and `/discover` 500 (desktop wheel); paid ep2 synthetic page: swipe on
ep1 stayed ep1, opened sheet with `Episode 2 is paid/locked and skipped.`, zero `/s/v/` ep2
requests; zero console/page errors. Current cache version `toklib-shell-v4-57f151d80a01`; asset
links `?v=57f151d80a01`; `web/app.js` sha256
`8d8c4eb0a29695db192c0e26d555bd5c5a578db464557755d9384eb03ad40b00`.

After Tariq approves the production gate:

1. On control-plane back up `/usr/local/bin/toklib` (root-only backup; optionally back up
   `/opt/toklib/collector/collect.js` too) before touching anything. Do not touch
   `/etc/toklib/toklib.env`, WARP/proxy or the browser profile.
2. Install the arm64 binary `e9502027…1f37` at `/usr/local/bin/toklib` (0755), binary-only swap:
   live `collect.js` already matches `3838eb14…fd9d`, so only reinstall it if the hash differs.
   Restart `toklib` cleanly. Confirm installed binary hash `e9502027…1f37` and collect.js hash
   `3838eb14…fd9d`.
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` → `active`; `/api/login/status` → `"state":"active"` (`Signed in`);
     journal has no expired/reset lines.
   - Cache/PWA headers: `curl -sS -D - -o /dev/null http://127.0.0.1:8787/static/app.js` → HTTP 200
     with `Cache-Control: no-cache` and `ETag: "<64 hex>"`; repeat with
     `-H 'If-None-Match: <that ETag>'` → HTTP `304`. Same for `/static/app.css`.
     `curl -sS http://127.0.0.1:8787/sw.js` → `const CACHE = 'toklib-shell-v4-57f151d80a01';`,
     no `__SW_VERSION__`, contains `cache: 'reload'`, `cache: 'no-cache'`, `ignoreSearch: true`;
     `Service-Worker-Allowed: /`.
     `curl -sS http://127.0.0.1:8787/discover` → HTML references
     `/static/app.css?v=57f151d80a01` and `/static/app.js?v=57f151d80a01`, cards are plain
     `<a class="dramacard" href="/drama/...">` anchors. On the public URL (authenticated browser):
     hard-reload `/discover`, confirm only cache `toklib-shell-v4-57f151d80a01` in Application →
     Cache Storage (new v4 cache replaces old v4), tap a drama card lands on `/drama/{id}`, and
     with JavaScript disabled the same plain card link still navigates.
   - Watch gesture: `curl -sS -m 30 http://127.0.0.1:8787/watch/7715280724953156885 | grep -o 'href="/watch/[0-9]*" data-act="next"'`
     → existing Next anchor to episode 2. In an authenticated browser on `/watch/7715280724953156885`:
     wait 0.6 s, swipe up on the video area (mobile) or wheel down 120 px over the video (desktop)
     → URL becomes the episode 2 `/watch/{id}` from the Next anchor and its video plays Range 206;
     repeat for episode 2 → 3. Swipe on scrubber/speed/mute/bottom controls or with Episodes sheet
     open scrolling the grid/More dramas → URL unchanged. Last episode page has no Next control;
     swipe/wheel stays on same URL. `/discover`, `/drama/{id}` and `/mylist` still scroll normally.
   - `curl -sS -m 90 http://127.0.0.1:8787/discover` → HTTP 200 with real TikTok drama rows
     (Popular; payload contains `drama` cards, `/drama/` links, HOT/NEW badges when returned) and
     no worker error. `curl -sS 'http://127.0.0.1:8787/discover?tab=ranking'` → HTTP 200 with
     rank numbers; `?tab=categories` → real categories; `?q=My+GOD+Only+Says+Yes` → HTTP 200 with
     a `/drama/7715233405928641556` result.
   - `curl -sS -m 90 http://127.0.0.1:8787/drama/7715233405928641556` → HTTP 200, title
     `My GOD Only Says Yes`, real description/tags/views, episode links, 116 episode grid items
     (`data-episode="116"`), `More like this` recommendations (29 fetched, 12 rendered), and
     `Play · Episode 1` linking `/watch/7715280724953156885`.
   - `curl -sS -m 30 -D - -o /dev/null http://127.0.0.1:8787/s/d/7715233405928641556` → HTTP 200
     `image/jpeg` (or 302/206 as proxied; content body non-empty).
   - `curl -sS -m 30 http://127.0.0.1:8787/watch/7715280724953156885` → HTTP 200 with
     `id="watchRoot"`, `id="watchVideo"`, `src="/s/v/7715280724953156885"`, scrubber/speed/mute/
     episodes/share/mylist controls, `id="endCard"` with real recommended dramas, and inside
     `id="episodeSheet"`: `id="episodeList"` with 116 `data-episode` entries plus
     `id="sheetMore"` "More dramas" cards linking `/drama/{id}` (same real recommendations; section
     absent only if TikTok returns none).
     `curl -sS -m 30 -H 'Range: bytes=0-1023' -D - -o /dev/null http://127.0.0.1:8787/s/v/7715280724953156885`
     → HTTP 206 `video/mp4`.
   - Stage 1 regression + exact new redirect URLs:
     `curl -sS -m 90 -D - -o /dev/null 'http://127.0.0.1:8787/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F'`
     → HTTP `302 Found`, `Location: /watch/7715280724953156885`; following it gives HTTP 200 watch
     player (not the old feed slide). `curl -sS -D - -o /dev/null 'http://127.0.0.1:8787/resolve?url=7715280724953156885&t=42000'`
     → `302`, `Location: /watch/7715280724953156885?t=42000` (start offset preserved). A paid/locked
     video link goes `302` to `/watch/{videoID}` locked copy (no `<video>`, `watchVideo` or `/s/v/`
     route; live "My GOD Only Says Yes" has no paid episodes among its 116, so this guard is proven
     by synthetic tests). First `/api/episodes/7715280724953156885` → HTTP 200 (after restart)
     `series.total == 116` ordered parts; ep2 from `parts[1].video.id` resolves (now via `302` →
     `/watch/{id}`) and Range 206. Creator/series `/resolve` pages remain HTTP 200 feeds.
   - `curl -sS http://127.0.0.1:8787/mylist` → HTTP 200; after tapping My List on a drama it appears
     in `Saved dramas` and `/api/library` has `kind:"drama"` bookmark; player progress appears under
     `Continue watching`.
4. If verification fails, restore both backed-up files, restart cleanly and report; no password/QR
   call and no session re-import.

## 11. Drama-first pivot M1 — hub home, SQLite catalog, For You tab (17 Dec 2026)

Build artifacts (final M1 build 17 Dec 20:46 SAST; binary **and** collect.js changed):

- `bin/toklib-linux-arm64` sha256 `9afe10e2637b0ead7500f29d5a0556ac903c163cd5082c93d577628c5faefcce`
- `bin/toklib-linux-amd64` sha256 `9f809f235fe440a26675b557542d4b8cdc33d63302f90b1e08ee3d377efe926a`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf`

What changed: the main `/` page is now a drama hub (Go `index` shell + React 19/Tailwind/Radix
island `#toklib-root`, compiled from `ui/` into embedded `src/web/hub/hub.js` + `hub.css`). The old
feed moved to `/for-you`. Discover, drama detail, watch player (including swipe/scroll-next) and My
List are unchanged. The hub reads `/api/home` (hero, ranked What's Hot, categories, new dramas,
theme shelves, login state, catalog coverage), searches with `/api/catalog/search` and pages with
`/api/catalog`. Real TikTok drama listings are deduped by dramaID in SQLite `drama_catalog`
(`catalog_store.go`) by `catalog.go`: a bounded quick seed (Popular/New/Ranking) runs on the first
signed-in hub request when empty, then a full background sync paginates every real category listing.
Explicit paid/locked drama flags are filtered out; `isLimitedFree` is kept as a real TikTok badge
because those dramas can still expose free episodes, and episode-level paid guards still block
paid media. Coverage (total, ranked, hot, new, limited free, paid filtered, pages, source counts,
categories, themes list count, incomplete pages, last error) is persisted and shown on the hub.

Live catalog count is computed on the signed-in server and shown in the hub "Live catalog" panel
and `/api/catalog`; it is not knowable from the offline build sandbox. Report the live figure after
deploy.

After Tariq approves the production gate:

1. On control-plane back up `/usr/local/bin/toklib` and `/opt/toklib/collector/collect.js` to
   root-only files. Do not touch `/etc/toklib/toklib.env`, WARP/proxy or the browser profile.
2. Install the arm64 binary at `/usr/local/bin/toklib` (0755) and `collect.js` at
   `/opt/toklib/collector/collect.js` (0644, preserving live ownership), then restart `toklib`
   cleanly. Confirm installed hashes `9afe10e2…fcce` and `d877e6e0…71bf`.
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` → `active`; `/api/login/status` → `"state":"active"` (`Signed in`);
     journal has no expired/reset lines.
   - Cache/headers: `/static/app.js` and `/static/app.css` → `Cache-Control: no-cache` + ETag,
     `If-None-Match` → 304; `/sw.js` → `const CACHE = 'toklib-shell-v4-4598bb79c7ff';`, no
     `__SW_VERSION__`, `cache: 'reload'`, `cache: 'no-cache'`, `ignoreSearch: true`.
     `/` HTML → `/static/hub/hub.css?v=e9768fc14d9a` and `/static/hub/hub.js?v=f0e9df44c58b`
     plus versioned `/static/app.css?v=4598bb79c7ff` / `app.js?v=4598bb79c7ff`; hub assets serve
     no-cache + ETag and 304 on `If-None-Match`.
   - `curl -sS -m 120 http://127.0.0.1:8787/api/home` → `ok:true`, `logged_in:true`, non-empty
     `hero`/`hot`/`categories` and a `catalog` object with real `total`, `paid_filtered`, `pages`,
     `source_counts`. Record the live count/coverage in the deploy report. If `catalog.total` is 0
     right after restart, wait for the quick seed (first signed-in request) and repeat; a
     `POST /api/catalog/sync` (or `?full=1`) can force one refresh.
   - `curl -sS 'http://127.0.0.1:8787/api/catalog/search?q=Love&limit=5'` → `ok:true` with real
     rows/`total`/`has_more` and no invented titles; `curl -sS 'http://127.0.0.1:8787/api/catalog?limit=5'`
     → paginated real rows.
   - `/for-you` → HTTP 200 feed slides (old For You behavior); `/discover`, `/drama/{id}`,
     `/watch/{id}`, `/mylist` unchanged; watch Next/swipe/wheel still advances and Range → 206.
   - On the public URL (authenticated browser): `/` shows the hub with real covers/titles and no
     SnapReels template drama; search returns real catalog rows; a card opens `/drama/{id}`; For You
     opens the feed; Cache Storage has only `toklib-shell-v4-4598bb79c7ff`.
4. If verification fails, restore both backed-up files, restart cleanly and report; no password/QR
   call and no session re-import.

## 12. M3 local-disk hot media cache (17 Dec 2026)

Build artifacts (final M3 build 17 Dec 23:11 SAST; **binary-only** change, collect.js unchanged):

- `bin/toklib-linux-arm64` sha256 `a95bb0282fd652d323823653297452f3a27506a932f5e7df40953efbb548fddd`
- `bin/toklib-linux-amd64` sha256 `ee23bd1ea996e95f5949f7b6ceb63132711bec4cde883653d23c09c1ecd1ed0a`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (unchanged)

What changed: `src/blobstore.go` adds the pluggable `BlobStore` boundary and `LocalDiskStore`, a
bounded LRU of media files in one directory with a JSON meta sidecar. `src/media_cache.go` adds
`MediaCache`: single-flight fills per video id, range serving from a growing fill, metrics and the
read-only/purge endpoints. `src/media.go` routes `/s/v/{id}` through it after the paid guard. No
web/UI asset changed, so the shell cache version stays `toklib-shell-v4-4598bb79c7ff` and asset
URLs stay `?v=4598bb79c7ff`.

Behavior:
- Paid/locked ids are rejected from cached `video:` metadata before cache lookup or upstream fetch,
  and never get a cache file or upstream request. Episode-level paid guards are unchanged.
- A cache hit is served via `http.ServeContent`: 200, 206 with `Content-Range`, start/mid/end,
  suffix and open-ended ranges, HEAD, 416 with `bytes */total`, and `video/*` content type.
- On a miss, one fill per id performs a single upstream full GET. Concurrent ranges join it and read
  bytes already written through an independent descriptor. The fill commits only after a complete
  HTTP 200 whose byte count matches the advertised length, via temp file -> atomic rename. Any
  error, short body or write failure aborts and removes the temp file. Nothing partial is visible.
- LRU eviction keeps total bytes at or below the cap. The index is rebuilt from files on restart;
  stale `.tmp-*` files and orphan metadata are removed.
- If the cache directory cannot be created, the app logs `media cache disabled` and keeps the old
  passthrough behavior.

Config defaults (`.env.example` documents them):

```
TOKLIB_MEDIA_CACHE=1
TOKLIB_MEDIA_CACHE_DIR=/var/lib/toklib/media-cache
TOKLIB_MEDIA_CACHE_BYTES=20G     # plain bytes or K/M/G/T
TOKLIB_MEDIA_CACHE_FILLS=4
TOKLIB_MEDIA_CACHE_FILL_TIMEOUT=10m
```

`/var/lib/toklib` is already the service's writable StateDirectory, so no unit change is needed.
An S3-compatible store can be added later by implementing `BlobStore` and selecting it by config;
there is no cloud SDK dependency and no network call in tests.

After Tariq approves the production gate:

1. On control-plane back up `/usr/local/bin/toklib` to a root-only file. Do not touch
   `/etc/toklib/toklib.env`, WARP/proxy or the browser profile.
2. Install the arm64 binary at `/usr/local/bin/toklib` (0755) and restart `toklib` cleanly. Confirm
   installed hash `a95bb028…fddd`; collect.js stays `d877e6e0…71bf`.
3. Verify read-only on control-plane:
   - `systemctl is-active toklib` -> `active`; `/api/login/status` -> `"state":"active"` (`Signed in`);
     journal has no expired/reset lines and no `media cache disabled` line.
   - `curl -sS http://127.0.0.1:8787/api/cache/stats` -> `cache.enabled:true`, `capacity_bytes`
     20 GiB (or configured), `entries`/`used_bytes` real values.
   - Watch one episode: first `/s/v/{id}` Range -> 206; after playback
     `curl -sS -H 'Range: bytes=0-1023' -D - -o /dev/null http://127.0.0.1:8787/s/v/{id}` -> 206
     `Content-Range: bytes 0-1023/<total>`; repeat and confirm `hits`/`repeat_watch_count` rise and
     `used_bytes` grows by the episode size. `curl -sS -D - -o /dev/null -H 'Range: bytes=-100' ...`
     -> 206 last 100 bytes; `-H 'Range: bytes=<total>-'` -> 416 `bytes */<total>`; HEAD -> 206 headers.
   - A paid episode link/id still returns 404 and `used_bytes` does not change.
   - M1 hub `/`, `/for-you`, `/discover`, `/drama/{id}`, `/watch/{id}` (swipe/wheel Next) and
     `/mylist` still work.
   - Manual purge is available but not required: `curl -sS -X POST -H 'Content-Type: application/json'
     -d '{"confirm":true}' http://127.0.0.1:8787/api/cache/purge` (only on a deliberate cleanup).
4. If verification fails, restore the backed-up binary, restart cleanly and report; no password/QR
   call and no session re-import.

## 13. Firefox watch PiP fix, edge headers, snappiness and tg-s3 cold tier (18 Dec 2026)

Build artifacts (combined build 18 Dec 00:59 SAST):

- `bin/toklib-linux-arm64` sha256 `d09a2ac96c4d87a529e819fa478e40f750558c9c914865a853fae4eeb7096230`
- `bin/toklib-linux-amd64` sha256 `019800d322304c4405d7347499f702151ba915d63c1816f0368395ff890c2e2e`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (unchanged)
- shell/cache version `toklib-shell-v4-c8a22d0619c7`

Changes:
- Watch player (Firefox): `controlslist="nopictureinpicture"` on `#watchVideo`; `.watchstage`
  reserves a 4.35rem right lane; `.watchrail` is `z-index:24; isolation:isolate;
  pointer-events:none` with rail controls `pointer-events:auto`. `disablepictureinpicture` was
  not shipped because Firefox 157 rejects `requestPictureInPicture` with `InvalidStateError`
  when set, removing PiP instead of keeping it in the video context menu. Verified in Firefox
  157.0 at 390x844, 1280x800, 1440x900 and 1920x1080 (rail hit tests, Next navigation without
  PiP, every rail button clickable at 390 and 1280).
- Edge headers: versioned static assets immutable; images public with strong ETag/304; video
  200 public CDN policy but 206 private; paid media 404 no-store; `/` shell s-maxage=60+SWR;
  `/discover`, `/drama`, `/watch`, `/mylist`, `/for-you`, `/api/home` no-store; `/api/catalog*`
  s-maxage=30+SWR with `Cache-Tag: toklib-catalog`.
- Snappiness: next-episode warmup at ~15% watched (2-byte Range + next HTML, aborted on
  pagehide, free `/watch/{id}` Next only) and hover/touch/focus page prefetch (45 s dedupe,
  max 3, save-data/2g skip, never `/s/` media, `?noprefetch=1` switch). Firefox measured
  click-to-loadeddata p50 563 -> 244 ms and link-navigation wall p50 274 -> 201 / p95 449 -> 274
  ms; TTFB was 0-1 ms both modes on localhost, so re-measure it at the edge and drop link
  prefetch if it shows no gain there.
- tg-s3 cold tier: `src/s3_blobstore.go` (SigV4, Range GET/HEAD/PUT/DELETE/List, no SDK) and
  `MediaCache.EnableCold` (cold read + promote, async bounded upload). Env:
  `TOKLIB_TG_S3_ENDPOINT`, `TOKLIB_TG_S3_BUCKET`, `TOKLIB_TG_S3_REGION`,
  `TOKLIB_TG_S3_PREFIX`, `TOKLIB_TG_S3_ACCESS_KEY_FILE`, `TOKLIB_TG_S3_SECRET_KEY_FILE`.
  Credential files are root-only and read at runtime; nothing is logged. The media cache
  directory stays fully configurable, and no host path is hardcoded in the Telegram-tier code.

Deploy after Tariq's gate:

1. Back up `/usr/local/bin/toklib` root-only. Do not touch the TikTok session, env, WARP or the
   browser profile. Place the media cache directory on the app host Tariq specifies (Mikaeel's
   rule: not the Dokploy control-plane host; mesh is OUT — 952 MB total RAM vs TokLib's 1.4 GB
   peak; Tariq's verified target: pulse.aoneone.com, pending Mikaeel's confirm) and set
   `TOKLIB_MEDIA_CACHE_DIR` accordingly. No host path is hardcoded in the code.
2. Install the arm64 binary (0755) and restart `toklib` cleanly. collect.js is unchanged.
3. Verify: service active, login active/Signed in, no expired/reset lines; `/sw.js` cache
   `toklib-shell-v4-c8a22d0619c7`; `/static/app.js?v=c8a22d0619c7` immutable and unversioned
   no-cache+ETag; `/` shell public s-maxage=60; `/discover` and `/api/home` no-store;
   `/api/catalog` s-maxage=30 with `Cache-Tag`; `/s/d/{id}` public + ETag/304; `/s/v/{id}` Range
   206 private; full GET 200 public; paid id 404 no-store.
4. Firefox watch check: rail hit points, Next navigates without PiP, PiP still enabled.
5. tg-s3 live proof (D&CM/Tariq, after credentials are on the host): set the six TG S3 env values,
   restart, watch one real episode, confirm it appears in the Telegram group/D1, purge or evict
   it locally (`POST /api/cache/purge {"confirm":true}` or wait for LRU), replay through the
   public URL in Firefox, confirm Range 206 and byte-correct playback, measure first-byte/seek
   p50/p95, and confirm the group object count grew. A paid/locked id must still 404. Kael cannot
   run this part without deploy access and credentials.

## 14. Previous-episode gestures + auto-advance (18 Dec 2026, same build as section 13)

Final artifacts for the combined 18 Dec build (supersedes the section 13 hashes):

- `bin/toklib-linux-arm64` sha256 `d09a2ac96c4d87a529e819fa478e40f750558c9c914865a853fae4eeb7096230`
- `bin/toklib-linux-amd64` sha256 `019800d322304c4405d7347499f702151ba915d63c1816f0368395ff890c2e2e`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (unchanged)
- shell/cache version `toklib-shell-v4-c8a22d0619c7`

Changes beyond section 13:
- Watch player goes both ways: `handleWatch` computes `PrevHref` from the ordered series list
  (immediately preceding numbered part only; never skips paid/locked, never wraps) and the rail
  gains a Prev anchor; the gesture engine triggers Prev on wheel up / swipe down and Next on
  wheel down / swipe up with one shared consumed flag per gesture. Episode 1 scroll up stays.
- Auto-advance on natural `ended`: free next -> navigate + transient tooltip "Moved to episode
  N" (aria-live polite, 2.6 s auto-dismiss, ↺ Replay) shown on the arrived page; paid/locked
  next and the last episode keep the end card. Guard: not mid-seek and (playing at end or the
  end-pause had no later seek).
- Live proof (Firefox 157.0, harness `src/watch_ff_live_test.go`, `FF_LIVE_HARNESS=1`): 14/14
  checks pass at 1280x800 and 390x844.
- Tests: full Go suite 95/95; `src/watch_autoadv_node_test.js` 4 scenarios; gesture suite 10
  scenarios; `node --check` clean on all web/collector scripts.

Deploy verification additions (on top of section 13 step 3):
- `/watch/{ep2id}` renders `data-act="prev"` pointing at episode 1; `/watch/{ep1id}` has no
  prev anchor; `/watch/{last}` has no next anchor and shows "You finished this episode".
- Firefox: scroll up on episode 2 loads episode 1 with Range 206; episode ended with a free
  next shows the tooltip then navigates; paid next keeps the end card.

## 15. In-place episode swap + tg-s3 live proof (18 Dec 2026, same build as section 14)

Final artifacts for the combined 18 Dec build (supersedes the section 14 hashes):

- `bin/toklib-linux-arm64` sha256 `d09a2ac96c4d87a529e819fa478e40f750558c9c914865a853fae4eeb7096230`
- `bin/toklib-linux-amd64` sha256 `019800d322304c4405d7347499f702151ba915d63c1816f0368395ff890c2e2e`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (unchanged)
- shell/cache version `toklib-shell-v4-c8a22d0619c7`

Changes beyond section 14:
- Seamless episode swap: one player DOM and one `<video>`; the target watch page is fetched and
  mirrored in place (src/poster, titles, rail, end card, episode list), the URL is pushState'd,
  and a 180 ms opacity crossfade runs unless `prefers-reduced-motion`. Back/Forward restore via
  popstate; deep links load directly; a spinner appears only past 300 ms; one delegated click
  handler covers prev/next/rail/sheet/end-card so swapped-in markup needs no re-binding.
- tg-s3 Telegram tier live-proven against https://tg-s3.kuu.co.za bucket `toklib-test`: mid-file
  Range 206 reads return correct bytes, D1 object accounting before=0 after=0, cold sequential
  64 KiB Range p50 918 ms / p95 1.17 s, 4 concurrent Range reads correct. Paid guard runs before
  any S3 lookup in every tier.
- Config decision (Tariq): MediaCacheDir stays `/var/lib/toklib/media-cache`, local disk only, no
  new knob; mesh stays out (952 MiB RAM vs the app's ~1.1-1.4 GB).

Deploy verification additions (on top of section 14 step 3):
- `/watch/{id}` renders `id="watchRoot"` with `data-id`, `data-episode`, and `id="episodeList"`.
- Firefox: clicking Next/Prev or an episode in the sheet swaps the video in place (same document,
  URL changes via pushState); Back returns to the prior episode; the spinner stays hidden on a
  warm swap.
- tg-s3: with the credential files set, `go test -run TestS3Live .` passes and logs D1 before/after.
## 16. Watch-page visual fixes: pause flash, rail SVG icons, centred video (18 Dec 2026)

Final artifacts for the visual-fix build (supersedes the section 15 hashes; same code line as
sections 13-15 plus these three fixes, requested by Mikaeel via Soren on the live d09a2ac9 build):

- `bin/toklib-linux-arm64` sha256 `d5af42456d6a6377d9bcf7c03bd7da8991975f6d9924a4e0e0e36a4fab8c6e65`
- `bin/toklib-linux-amd64` sha256 `e380073d5030df6747af9c4efcb8e8bd31acfd69edf33cf91f31e0d36ac690ff`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (unchanged)
- shell/cache version `toklib-shell-v4-83f33540398c`

Changes beyond section 15 (watch player only; Telegram tier and edge cache untouched):
- **Pause indicator transient + monochrome:** the centre `▶`/`⏸` text glyphs fell back to the
  system emoji font in Firefox and painted as blue iOS-style icons, stuck at the centre during
  playback. Replaced with inline monochrome SVG (play triangle / pause bars). On pause a
  `#watchPauseFlash` overlay flashes the pause glyph and fades out (~620 ms, opacity-only,
  reduced-motion safe); the play circle itself is now hidden while playing and reappears as the
  play triangle when paused. The flash is skipped on natural end (end card / auto-advance owns
  that moment) and during an episode swap (the src change fires a spurious pause; guarded by
  `watchSwap.isBusy()`).
- **Rail Prev/Next icons:** `⏮`/`⏭` emoji replaced with inline SVG skip-back/skip-forward icons
  in the same `.railico` circle as the rest of the rail (monochrome, currentColor).
- **Video centred:** removed the 4.35rem `padding-right` rail lane from `.watchstage` (it pushed
  the video off-centre with a black bar and offset the play button). The video element now fills
  and centres the full stage; the rail floats over it as before (z-index 24, isolation).
- End-card "Next episode" play glyph also swapped to inline SVG.
- Tests: full Go suite PASS incl. extended `src/watch_firefox_test.go` (stage rule, pause flash,
  rail SVG, no emoji glyphs). Firefox 157.0 live proof 18/18 at 1280x800 and 390x844
  (`/tmp/opencode/ff-visual.js`): padding 0, video rect = viewport, rail SVGs white, play circle
  hidden while playing, pause flash shows then fades, play triangle visible when paused. The
  section 13-15 live suite still passes 14/14.
## 17. Player polish: tooltip redesign, collapsible rail, hide-all fullscreen, rate carry (18 Dec 2026)

Final artifacts for the player-polish build (supersedes the section 16 hashes; requested by
Mikaeel via Soren on the live d5af4245 build):

- `bin/toklib-linux-arm64` sha256 `ef5cbfc2297340e06a82bd6ab868a374bd30bf0835ae92b845bbd816d07596be`
- `bin/toklib-linux-amd64` sha256 `a70068f1f807554eea3186b39bb7e814b5d99ed64e4f2435548cfb00512e0cfb`
- `src/collector/collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (unchanged)
- shell/cache version `toklib-shell-v4-565ec24bc616`

Changes beyond section 16 (watch player only):
- **Episode tooltip redesign:** one line (`white-space: nowrap`), tighter padding, rail-style
  pill and monochrome tokens, positioned at `bottom: calc(7rem + safe-area)` clear of the scrub
  bar and time row, fades out like the pause flash (`.fade` opacity transition then hidden),
  Replay is a compact inline SVG icon + label button.
- **Collapsible control rail:** chevron `.railhandle` on the rail edge; tap or iOS-style edge
  drag collapses the rail off-screen (`.watchrail.collapsed`) leaving the `#watchRailTab` edge
  arrow to bring it back; collapsed state persists for the session (`toklib:railcollapsed`).
  Drag only counts after pointerdown (a hover move must not toggle).
- **Hide-all-buttons + fullscreen:** `#watchFullscreen` in the bottom row hides the rail and
  bottom bar (`.watchroot.uihidden`) and enters fullscreen on the watch root; tap or hover
  reveals again; the rail edge tab stays as the bring-back affordance; exiting fullscreen reveals.
- **Playback-rate carry:** `applySpeed()` re-applies the user's rate and label after every
  swap; a `ratechange` guard re-applies on any drift, so 2x survives swap and auto-advance.
- Tests: full Go suite PASS incl. extended `src/watch_firefox_test.go` and
  `src/watch_autoadv_node_test.js` (fade class + dismiss). Firefox 157.0 live proof 20/20 at
  1280x800 and 390x844 (`/tmp/opencode/ff-polish.js`): tooltip one line + clear of scrub + fade,
  rail collapse/persist/bring-back, fullscreen hide/reveal, 2x carry across swap. Regression:
  18/18 visual (section 16) and 14/14 gesture/swap (sections 13-15) still pass.
## 18. Fullscreen glyph fix for WebKit/Safari + QA-first rule (18 Dec 2026)

Bug from Mikaeel's phone screenshot (iOS Safari, 375pt-wide iPhone at 2x): the hide/fullscreen
button rendered as an empty pill between Mute and Drama. Cause: `#watchFullscreen` carries only
an inline SVG glyph and no engine-neutral size — every other icon has an explicit CSS rule
(`.railico svg`, `.playcircle svg`, …) but `.wctl svg` had none, so WebKit collapsed it while
other engines fell back to their own defaults.

Fix: `.wctl svg { width: 1.05rem; height: 1.05rem; display: block; }` plus intrinsic
`width="17" height="17"` attributes on the glyph, and a pin in `src/watch_firefox_test.go`.

Artifacts: `bin/toklib-linux-arm64` sha256 `96b58bad0e0c1d6e1e525d497c866d83da6c3dd5f4d0ccaf74bbad1d8c93d73a`,
`bin/toklib-linux-amd64` sha256 `d15c4d6c97138b54b3db213f12f18a0df013730ee2f57475696a45d687799115`,
shell/cache version `toklib-shell-v4-306c466e700d`. collect.js unchanged.

Proof: WebKit (Safari engine, playwright webkit v2370) glyph checks 8/8 at 375x667, 390x844 and
430x932 (`/tmp/opencode/ff-glyph.js`, screenshot `/tmp/opencode/glyph-375.png` shows the icon);
Firefox regression 20/20 polish, 18/18 visual, 14/14 live; full Go suite PASS.

Standing rule from Mikaeel (18 Dec, via Soren): every build goes to QA & Release Verifier
(agent-d86910c1-4efd-4152-b88b-245242ec65e9) for a read-only PASS/FAIL before the gate report
goes to Tariq. This build follows the rule.
## 19. Speed ladder to 3x (18 Dec 2026)

Mikaeel via Soren: the speed multiplier must go beyond 2x. The ladder in both the home feed
and the watch page is now `[1, 1.25, 1.5, 2, 3]`; the label shows 3x and the rate carry
(applySpeed + ratechange guard) keeps 3x across swap and auto-advance. Pinned by
`TestWatchSpeedLadderReaches3x` in `src/watch_firefox_test.go`.

Artifacts: `bin/toklib-linux-arm64` sha256 `f7bf02ffa67b1ad3eb6c7cd8cff447015c304aaefa7254a6a1009ee58f44bcdf`,
`bin/toklib-linux-amd64` sha256 `7422e4b205b713b580cd804d4f734992ee4f30efa6bad7eb0726123c7ecc5042`,
shell/cache version `toklib-shell-v4-8c4314931b53`. collect.js unchanged.

Proof: `/tmp/opencode/ff-speed.js` 6/6 (3x reachable + labelled, carries across swap, wraps
back to 1x, at 1280x800 and 390x844); Firefox regression 20/20 polish, 18/18 visual, 14/14
live; full Go suite PASS.
## 20. Whole-drama cold upload on drama start (18 Dec 2026)

Mikaeel via Soren: the Telegram cold tier must fill with the whole drama, not only the
episode someone watched, so the next viewer reads it warm instead of paying the cold miss.

Logic: when an episode of a drama begins playback (its media request reaches
`handleMedia`), the server schedules every episode of that drama for upload to tg-s3 in
the background. Implemented in `src/cold_prefetch.go` as `dramaColdPrefetch`, wired from
`NewService` when the cold tier is enabled:

- **Trigger:** once per drama per process (`started` map). Later episodes are no-ops.
  Episodes come from the same `DramaSeriesByID` list the watch page renders.
- **Bounded queue:** default 256 jobs, 2 workers (`TOKLIB_COLD_PREFETCH_QUEUE`,
  `TOKLIB_COLD_PREFETCH_WORKERS`). A full queue never blocks playback: the job is dropped,
  counted (`Dropped`) and logged, so nothing disappears silently.
- **Idempotent:** a HEAD (`Stat`) against the bucket before every PUT; an existing object is
  skipped, never re-uploaded or overwritten.
- **No hot-cache pollution:** each episode streams upstream -> temp file -> cold PUT
  (`PutObject`), so the local media cache is never filled or evicted by background uploads.
- **Paid/locked:** the serve guard is untouched (paid media is rejected before any cache
  lookup). Uploading is allowed, but a paid episode has no play URL, so its fetch fails and
  is counted (`Failed`), never retried in a loop.
- **Promote path unchanged:** a cold read still copies the object back into the local cache.

Artifacts: `bin/toklib-linux-arm64` sha256 `8861c11a42a9ec8325310f64c4bea66edec382c2919cdee882601254003a6842`,
`bin/toklib-linux-amd64` sha256 `175691fa4cb4063504606c92277b506486947ffbc7eefef8b47284881529df55`,
shell/cache version `toklib-shell-v4-8c4314931b53` (unchanged; Go-only change). collect.js unchanged.

Proof (`src/cold_prefetch_test.go`, `go test -run TestDramaColdPrefetch`): against the
in-process S3 fake with the stage2 drama (116 episodes, ep2 paid) - watch ep1, the bucket
grows to 115 objects (every episode but the paid one), drops 0, then local is purged and a
never-watched ep5 serves `206` Range from the cold tier with the exact upstream bytes
(`coldHits=1`) and is promoted back into the local cache. Pre-existing objects are skipped
without overwrite, and a blocked worker with a 1-slot queue reports drops. Full Go suite PASS.

Live tg-s3 note: the real bucket (`tgs3.kuu.co.za` behind Cloudflare Access) needs the
root-only S3 key files that live on pulse, so the real-bucket run of the same test is done
on pulse by Tariq/D&CM; the logic proof above uses the same S3 protocol against the fake.

## 21. Resume, watch-later pre-warm, player shortcuts, cold-upload hardening (18 Dec 2026, Kael)

Built as one candidate on top of `880466f`.

- **Resume (per episode + last drama).** `Store.ProgressPut` already saved a position per
  episode; a direct `/watch/{id}` open with no `?t=` now fills `StartMs` from that row
  (`Store.ProgressGet`), via `resumePositionMs`: resumes only past 3 s and not within 2 s /
  the last 5% of the episode, so a finished episode restarts. The hub home (`ui/`, rebuilt)
  adds a **Continue watching** row fed by `/api/library`, newest first, each card linking to
  `/watch/{id}?t=<ms>`; the drama page's existing "Continue · Episode N" is unchanged.
- **Watch later pre-warm.** Saving a drama (`POST /api/bookmark`, `kind=drama`) calls
  `Service.StartDramaColdPrefetch` - the same enqueue-on-start path the player uses - so the
  saved drama's episodes go to the cold tier without being watched. Once per drama per
  process, no serve-path change.
- **Shortcuts.** Watch player `createWatchShortcuts`: Space toggles play, Left/Right (and
  Down/Up) seek 5 s, double tap likes (heart burst; liked ids persist on-device in
  `localStorage.toklib:liked`, no TikTok write). On touch a single tap's play toggle is
  deferred by the 260 ms double-tap window so a double tap likes without pausing; desktop
  clicks toggle immediately. Swipe-to-next is the existing gesture factory, unchanged.
- **Cold-upload hardening (the three Low notes in
  `Shared/qa/toklib-880466f-20261218/SECURITY.md`).** Upload errors are logged through
  `redactURLs` (a signed CDN URL is a credential); `process` checks `Video.Paid` explicitly
  and counts it as `Locked`; a transient bucket HEAD error is retried once and then uploads
  anyway instead of silently skipping, because an overwrite is harmless while a skip stays
  cold for the session.

Proof: full Go suite PASS (`go test ./...`, 26 s) incl. `TestResumePositionMs`,
`TestProgressGetRoundTrip`, `TestBookmarkDramaPreWarmsColdTier`, `TestRedactURLs`,
`TestDramaColdPrefetch*`; `node watch_shortcuts_node_test.js` 8/8; `node
watch_gesture_node_test.js` 10/10; `gofmt`/`go vet` clean; hub rebuilt (`node build.mjs`,
manifest js `62f1a27566dd`, css `8ca85b1b5bfc`).

Artifacts: `bin/toklib-linux-arm64` sha256 `db790be92121c69d38e833529b158be0905a298265dd374074b84abac3f80e3c`,
`bin/toklib-linux-amd64` sha256 `223970834120f2044924a0fa6ef01c0a1ced9a7edc7b37bc8c5d228abe0ee595`,
shell/cache version `toklib-shell-v4-eb0bb3e3de49`. collect.js unchanged.

## 22. Episode progress lines, scrub preview, next-drama confirm, reviewer fixes (18 Dec 2026, Kael)

Second build of the day, on top of `2894acd`.

- **Episode progress lines.** `EpisodeView` gains `PositionMs`/`WatchedPct`, filled by
  `applyEpisodeProgress` from saved progress rows; the watch episode sheet draws a thin
  `--p:<pct>%` bar under each episode number.
- **Scrub preview.** Dragging the watch scrubber shows a small frame thumbnail (a muted
  second `<video>` seeks, drawn to a canvas) plus the target time; it hides on release.
  Same-origin media, so the canvas is not tainted.
- **Next-drama confirm.** When an episode ends with no next episode but with suggestions,
  the end card shows "Up next drama" with **Play next drama** and **Not now**. Play goes to
  `/drama/{id}?play=1`, which the server redirects to the drama's Continue or first free
  episode. Nothing autoplays without that tap.
- **Reviewer-note fixes.** Desktop double-click now likes (matching the comment). Resume
  falls back to the saved duration and refuses implausible positions when the duration is
  unknown. The paid check now runs after metadata resolution inside `upload`, so a paid
  episode is never fetched even when nothing was cached. A bucket HEAD error is retried
  twice with backoff before the (identical-byte) upload. Pre-warm starts are capped at
  `maxStartsPerMinute = 6`, so an unauthenticated bookmark save cannot fan out into
  unlimited background uploads. Page-level resume is now tested end to end.

Proof: full Go suite PASS (`go test ./...`, 26 s) incl. `TestWatchPageResumesPageLevel`,
`TestEpisodeProgressLines`, `TestDramaPagePlayGoesToPlayer`, `TestColdPrefetchStartRateLimit`
and the extended `TestResumePositionMs` table; `node watch_shortcuts_node_test.js` 8/8;
`watch_gesture_node_test.js` 10/10; `node --check` clean; gofmt/vet clean.

Artifacts: `bin/toklib-linux-arm64` sha256 `104b50abb3a490b31ab4403029456b795ed960764f6af6582e3c0e23fc82410f`,
`bin/toklib-linux-amd64` sha256 `bc22dc2eb9caa3562b510ec6b4fdcf6aa21c5280e7fee7bc86e5f3bee5239876`,
shell/cache version `toklib-shell-v4-190f9e94e5e9`. collect.js unchanged, hub unchanged.

## 23. Hub fixes: Continue titles, first-seen dates, newest-first (18 Dec 2026, Kael)

Committed by Soren as `343bada` after an interrupted turn; artifacts rebuilt here.

- Continue Watching cards show the drama title plus "Ep N" from `/api/library`
  (`ContinueItem` carries the title from the cached series); the @handle and the duplicate
  EP line are gone.
- Every hub card shows "First seen <date>" because TikTok's allowlisted drama metadata has no
  release date; the drama page hero shows the same labelled date from the catalog row.
- The New dramas section is ordered newest first (`CatalogNew ... ORDER BY first_seen DESC`).

Proof: `hub_browser_test.js` at 1280x800 and 390x844 (title + Ep 80, no @handle, no duplicate
EP80, first New card is the newest, "First seen" visible, no page errors); full Go suite PASS
(26.9 s) incl. `TestCatalogNewNewestFirst`, `TestHomeDramaFirstSeenLabel`,
`TestLibraryContinueCarriesDramaTitle`, `TestDramaPageShowsFirstSeen`; shortcuts 8/8,
gestures 10/10; gofmt/vet clean.

Artifacts: `bin/toklib-linux-arm64` sha256 `5accc739b07da023b8cfdf02a4e81f13df02f09bafed2b6c0ca302d0c24dd686`,
`bin/toklib-linux-amd64` sha256 `d1ba499d51ba11712f2dda7e83777f2f11ace10db60c6e6aae167dc10fa8343e`,
shell/cache version `toklib-shell-v4-e62903a7a075`; hub js `508243a406ed`, css `5419974a49dc`.

## 24. Publish-time dates + quality tier (18 Dec 2026, Kael)

On top of `343bada`/`806c169`.

- **Publish time.** A drama's date now uses TikTok's own publish time, learned from the
  earliest episode `create_time` and stored as `drama_catalog.release_at` (`learnSeriesRelease`
  on every series cache). Hub cards and the drama hero show "Released <date>"; first seen is
  only a labelled fallback ("First seen <date>"). New dramas orders by
  `CASE WHEN release_at>0 THEN release_at ELSE first_seen END DESC`.
- **Quality tier.** `src/quality.go`: metadata score from source resolution, likes-per-view
  and episode count, plus sampled-frame visual score (ffmpeg frames, Laplacian variance and
  exposure) and a voice-style heuristic (pitch stability: TTS is machine-flat, voiceover
  drifts). One signal alone can never rate high. The hub shows an HQ badge and a High quality
  filter; the tier is computed per card from metadata and any cached series, no media fetch.
- TikTok's WAF blocks unsigned page fetches, so calibration against
  `vt.tiktok.com/ZSGxp97Ad` (resolves to @oceandrama_id_01 video 7719654364373159175) is
  pending the signed-in collector session; the thresholds are unit-tested.

Proof: full Go suite PASS (32.6 s) incl. `TestLearnSeriesRelease`, `TestHomeDramaDateLabel`,
`TestCatalogNewNewestFirst` (publish time beats first seen), `TestScoreQualityTiers`,
`TestVisualScoreSharpBeatsFlat`, `TestVoiceStyleHeuristic`, `TestSampleQualityOnRealFiles`
(ffmpeg-generated sharp/blurred/tone clips); hub browser test at 1280x800 and 390x844 all
checks pass (Continue title + Ep 80, no @handle, no duplicate EP line, Released label,
first-seen fallback, newest first, HQ badge, High quality filter keeps only HQ); shortcuts
8/8, gestures 10/10; gofmt/vet clean.

Artifacts: `bin/toklib-linux-arm64` sha256 `f10ec36374874488fc46eeacbe1c91bae1f25ea6d3e0f5d8de90db5669166f34`,
`bin/toklib-linux-amd64` sha256 `1afc893e5c17881cf806e9d2947426df868b7ff936fc425673b28742004ddb66`,
shell/cache version `toklib-shell-v4-9f47f9638818`; hub js `cf9718fed507`, css `3a24fcc6d6d9`.
