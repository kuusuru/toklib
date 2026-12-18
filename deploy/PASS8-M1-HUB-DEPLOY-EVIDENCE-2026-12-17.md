# TokLib M1 drama-first hub deploy - 17 Dec 2026

Gate: Tariq message `731ef5e1-1bc7-4578-acf6-757cc889e2cd` (M1 drama-first pivot, arm64 binary + collect.js). Operator: D&CM. Deploy 18:53 UTC (20:53 SAST); origin checks 18:54-19:12 UTC; public checks 18:55-19:10 UTC.

## Result

- **Deployed and live:** `/usr/local/bin/toklib` sha256 `9afe10e2637b0ead7500f29d5a0556ac903c163cd5082c93d577628c5faefcce` (14,942,370 B, root:root 0755). `collect.js` sha256 `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf` (63,383 B, root:root 0644).
- **Service:** active MainPID `3910108`, NRestarts `0`, ExecMainStatus `0`, active since `2026-12-17 20:53:51 SAST`. `login-state.json` `toklib:toklib` 0600 `{"state":"active"}`; `/api/login/status` active/Signed in. Journal since restart: normal stop/start, listening, `home feed warm: 9 slides`, feed batch `personal=true`, reserve; 0 expired/reset/session_reset/error/panic/fatal matches.
- **Origin checks: PASS.**
  - `/` 200, 1,202 B, hub shell references `/static/hub/hub.css?v=e9768fc14d9a` and `/static/hub/hub.js?v=f0e9df44c58b`; both 200 with `Cache-Control: no-cache` + ETag.
  - `/static/hub/hub.css?v=e9768fc14d9a`: 20,191 B, sha256 `e9768fc14d9abc969bfa5baa721d4ece906b425191e51e0a03455be4787a9347`.
  - `/static/hub/hub.js?v=f0e9df44c58b`: 286,941 B, sha256 `f0e9df44c58bc21792a1e207f88074c373f002fc58a682a05e5f3e4f29d49354`.
  - `/sw.js`: 2,277 B, `const CACHE = 'toklib-shell-v4-4598bb79c7ff'`, 0 `__SW_VERSION__`, `cache: 'reload'`, `cache: 'no-cache'`, `ignoreSearch: true` present.
  - `/api/home` 200: hero 5, hot 12, new 12, categories 60, themes 6. Catalog at 19:11 UTC: total **855**, limited_free **855**, hot **126**, new **216**, ranked **100**, paid_filtered **0**, pages `{theme: 21, category: 34, search: 0}`, categories_count 60, source_counts `categories 680`, `theme:10 160`, `theme:7 100`, `theme:9 159`, refreshing false, incomplete list still names theme:10, theme:9 and many category ids. (An earlier check at 18:55 caught the sync mid-run: total 122; it has since completed to 855.)
  - `/api/catalog?limit=5&offset=0` and `offset=5`: 200, `limit 5`, disjoint real ids, catalog total 855. (`page=` is not a parameter; it uses `limit`/`offset`.)
  - `/api/catalog/search?q=The Billionaire My Daughter Hired`: 200, `total 1`, item id `7716799289175790593`.
  - `/for-you` 200, 8,528 B, signed in. `/discover` 200 with 20 plain `dramacard` anchors. `/drama/7716799289175790593` 200, 21,937 B. `/watch/7716808931527511314` 200, 18,395 B, video `src="/s/v/7716808931527511314"`, Next `href="/watch/7716808904495090951"`; Range `0-1023` -> 206 `video/mp4`, `bytes 0-1023/6919271`. `/mylist` 200, 5,261 B.
  - `/static/app.js`: 48,675 B `8d8c4eb0...`, no-cache + ETag, If-None-Match -> 304. `/static/app.css`: 32,218 B `2111744d...`, no-cache + ETag, -> 304.
  - No template placeholder drama titles or ratings in hub HTML/JS (`Lorem`, `Placeholder`, `TODO`, `Example Drama`, `Title Here`, `{{`, `0.0` all 0; the single `placeholder` hit is the search input's `placeholder="Search dramas..."` attribute). Real TikTok titles only.
- **Public edge fresh, NO purge and no Cloudflare changes:** public vs origin equal at the same moment: `/` 1,202 B `80da165430ccd36de0059e466bddb3ccff72f375d41b4a5e76e35c849de0697e`, `/sw.js` 2,277 B `e29121d489ad697d7ad860c9183ee32bff85fda05639618e57d6d8d936d8e69a`, `/static/hub/hub.css` 20,191 B `e9768fc1...`, `/static/hub/hub.js` 286,941 B `f0e9df44...`, `/static/app.js` 48,675 B `8d8c4eb0...`. Public hub assets `CF-Cache-Status: MISS` with `no-cache` (served fresh, not edge-cached); app.js `REVALIDATED`; HTML `no-store` DYNAMIC.
- **Public browser tests (authenticated, Playwright + Chromium headless shell), mobile 390x844 touch and desktop 1280x800: PASS both.**
  - Hard reload `/`: hub renders 86 drama links (73 unique), 13 sections, 12 headings (`FEATURED`, `WHAT'S HOT`, `CATEGORIES`, `NEW DRAMAS`, ...), hero `The Billionaire My Daughter Hired`, badge `Signed in`, title `Dramas - TokLib`, no placeholder text.
  - Search: opened the search sheet, typed the real title, got `/drama/7716799289175790593` with `79 EP - 51.1M views`, clicked it, landed on the drama page (`The Billionaire My Daughter Hired - TokLib`) on both contexts.
  - For You tab: `/for-you` loads the feed, `Signed in`, 11 feed cards, 0 errors.
  - Watch: `/watch/7716808931527511314` -> swipe (touch) / wheel (desktop) -> `/watch/7716808904495090951`, episode 2, video playing `readyState 4`, error null; media 206 `video/mp4` `bytes 0-7312895/7312896` (episode 1 also 206 `bytes 0-6919270/6919271`).
  - Cache Storage: only `toklib-shell-v4-4598bb79c7ff` on hard reload and normal reload in both contexts; no older v4/v3. Stored entries are the shell: `/static/app.css` 32,218 B `2111744d...`, `/static/app.js` 48,675 B `8d8c4eb0...` (plus `/`, manifest, icons in the live tab). Hub assets are served fresh from network and are not stored in Cache Storage; the SW `SHELL` list is shell-only by design.
  - Errors: pageErrors 0, app-origin console errors 0 in both contexts. Writes blocked by an init script: `POST /api/progress` blocked in each context. Edge beacon/speculation noise only (not counted as app errors).

## Backups and install

- `/root/toklib.bin.pre-m1hub.20261217T1853Z.bak`: root:root 0600, 14,549,154 B, sha256 `e950202720c051d5937e9c133c0ad13964eecd99f54e63350cdaf55536a01f37` (old live binary).
- `/root/toklib.collect.js.pre-m1hub.20261217T1853Z.bak`: root:root 0600, 62,247 B, sha256 `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d` (old live collect.js).
- Prior backups preserved. Only the two approved artifacts installed; no env/WARP/profile/login-state/session/import/password/QR/npm changes.

## Data and cleanup

- DB read-only after tests: progress 33, bookmarks 0, integrity ok; tested video rows ep1 and ep2 still 1 each with pre-test `updated_at` (17:41-17:42 UTC), unchanged. No test data written (writes were blocked in the page).
- Temporary Playwright profile, storage state, script, log, result and one-time code files removed from `/tmp/opencode`; staged `/tmp/toklib-m1` removed on the server.

## Residuals

- Catalog `incomplete` still lists theme:10, theme:9 and many category ids while `refreshing` is false; source counts are uneven (some categories 0, some 40). Reported as-is, not changed.
- Hub assets are not in Cache Storage (see above); no older v4/v3 cache exists.
- Edge beacon CSP noise and speculation 503s beside final 200s are pre-existing public-edge noise.
