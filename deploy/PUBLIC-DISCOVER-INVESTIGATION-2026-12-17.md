# TokLib public Discover click investigation — 17 Dec 2026

Request: Tariq message `0b5f214b-edce-4802-8293-ec70d8a44bbb`. Operator: D&CM. Window: 13:45–14:12 UTC (15:45–16:12 SAST). Read-only on the service; one permitted targeted Cloudflare cache purge of two static URLs.

## Verdict

- **Current public site works** at `https://toklib.kuu.co.za`: clean and service-worker-warmed headless mobile Chromium (390x844) both navigate Discover cards -> `/drama/{id}` -> Play -> `/watch/{id}` -> video plays with HTTP 206 `video/mp4`, zero page errors. Tested again after purge.
- **Likely earlier cause: stale public static assets from before Stage 2.** Origin `app.js`/`app.css` are unversioned and sent with `Cache-Control: public, max-age=3600`; Cloudflare `cache_level` is `aggressive`, `edge_cache_ttl` 7200, and JNB had the current copies only from `last-modified 13:34:38 UTC` (age 1002 s at 13:51 UTC), 3 h 05 m after Stage 2 deployed (`10:29:19 UTC`). Any public visit in that window would have been served pre-Stage-2 cached assets unless edge had refreshed; no Cloudflare cache/access logs are readable with this token, so historical delivery is inferred, not proven.
- **Old assets are broken but did not produce a dead click in simulation.** Stage 1 cached assets (old `sw.js` `toklib-shell-v2`, old `app.js` 31,656 B, old `app.css` 10,273 B) on current Stage 2 HTML render Discover completely unstyled: layout viewport expands to 1560x3376 inside 390x844 visual viewport, poster images up to 1360 px wide; drama detail opens with a giant full-width cover. Tapping an actual anchor still navigated in every simulation. The exact "tap does nothing" symptom is therefore **not reproduced** on the current public site or with old assets injected; stale cache explains broken/wrong-looking pages and a plausible "looks unchanged" impression, not a proven JavaScript no-op.
- **Fixed/not fixed:** Public path is fresh and passing now. Purged only `https://toklib.kuu.co.za/static/app.js` and `https://toklib.kuu.co.za/static/app.css` at `14:09:22 UTC`; first requests returned `cf-cache-status: MISS`, then `HIT`, body hashes equal origin. A member device that still has old `toklib-shell-v2` / old HTTP-cached assets needs the pending Kael SW/static-caching fix or a reload/clear site data; the edge purge alone cannot clear a device cache.

## Public simulation of old (Stage 1) cached assets

Extracted from control-plane backup `/root/toklib.bin.pre-stage2.20261217T1029Z.bak` (sha256 `803f2da8…`), served locally via Playwright route interception, no live changes:

| Asset | Stage 1 old | Stage 2 live |
|---|---|---|
| `app.js` | 31,656 B, sha256 `dd35e6e687cc0374310576a5f7dd74a658b7d74296c55fa6989a3b2357f3f341` | 41,637 B, `b800967e85c318c10b5b7c6d67c67e906ee956ce6f73f1664d0acd53139c3490` |
| `app.css` | 10,273 B, `918b7508ec8c5c31d13802fb86a9f61447c135dec64c74c851064565b140528d` | 32,169 B, `0983bead3871e3cb37387f80556c7cfd2e4e29639ec18ed35e14252bb5282e27` |
| `sw.js` | 1,283 B `toklib-shell-v2`, `2f799adf41372bfe78c8c713b46bf95ccc6cea0003c0d65ef380f62d42a80250` | 1,283 B `toklib-shell-v3`, `f63e35dbb6a58b550ad0c8bf76ab2d3a0d33e4e006c22cb1e6e683ad3b3612a5` |

- Old SW cache (`toklib-shell-v2`) seeded with these old files on origin path, then loaded live public `/discover`: page unstyled, `bodyW` 2524, `scrollH` 21870/31582, giant poster; screenshots `/tmp/opencode/old-sw-stale-discover.png` and `/tmp/opencode/old-sw-stale-drama.png` during test (temp only). Even with old JS/CSS/SW, click on poster emitted `defaultPrevented=false` and navigated to `/drama/{id}`. With only old CSS or only old JS, clicking also navigated.
- Old SW v2 remained active in a re-opened seeded profile while real public network was available (update check not forced within session); with current SW v3 a fresh profile receives v3 and correct hashes.

## Current edge cache facts

- Zone `kuu.co.za` id `c04150d884213aa7b20c69d0ef635bfe`: `cache_level=aggressive`, `edge_cache_ttl=7200`, `browser_cache_ttl=0`, rocket_loader off, minify off, development_mode off. Cache ruleset version 4 has 8 rules, all for `/stremio/*`, `/play/*`, `/api/v1/*`, `/webhooks/*`, `/_token_*`; none for `toklib` or `/static`.
- Before purge (13:51 UTC): `GET /static/app.js` and `/static/app.css` public both `200`, `Cache-Control: public, max-age=3600`, `CF-Cache-Status: HIT`, `Age: 1002`, `Last-Modified: Thu, 17 Dec 2026 13:34:38 GMT`, bytes/hashes already equal origin Stage 2 (`b800967e…`, `0983bead…`). `sw.js` `200`, `Cache-Control: no-cache`, `CF-Cache-Status: EXPIRED`, hash `f63e35db…` equals origin. HTML `/discover` and `/drama/{id}` `CF-Cache-Status: DYNAMIC`, `Cache-Control: no-store`.
- Purge action: `POST https://api.cloudflare.com/client/v4/zones/c04150d884213aa7b20c69d0ef635bfe/purge_cache` with JSON exactly `{"files":["https://toklib.kuu.co.za/static/app.js","https://toklib.kuu.co.za/static/app.css"]}` at `14:09:22 UTC`; API returned `success:true`. No other URL, rule, DNS, tunnel, Access, WAF or config change. No service restart.
- After purge: first app.js request `MISS` 41,637 B sha `b800967e…`; first app.css request `MISS` 32,169 B sha `0983bead…`; subsequent both `HIT` with age 0–2 s and same hashes. At 14:11 UTC age 109/107 and hashes still equal origin.

## Public vs control-plane ORIGIN (authenticated, after purge)

Origin fetched from control-plane loopback `127.0.0.1:8787` over SSH local-forward; public with signed-in Cloudflare Access cookie. All body hashes identical:

| Path | Public | Origin | Public cache headers | Equal |
|---|---|---|---|---|
| `/discover` (first card `/drama/7716799289175790593`) | `200`, 16,843 B, sha `f729482621f8b59b…` | `200`, 16,843 B, same | `Cache-Control: no-store`, `CF-Cache-Status: DYNAMIC` | yes |
| `/static/app.js` | `200`, 41,637 B, sha `b800967e85c318c1…` | `200`, 41,637 B, same | `Cache-Control: public, max-age=3600`, `CF-Cache-Status: HIT`, `Age: 109` | yes |
| `/static/app.css` | `200`, 32,169 B, sha `0983bead3871e3cb…` | `200`, 32,169 B, same | `Cache-Control: public, max-age=3600`, `CF-Cache-Status: HIT`, `Age: 107` | yes |
| `/sw.js` | `200`, 1,283 B, sha `f63e35dbb6a58b55…` | `200`, 1,283 B, same | `Cache-Control: no-cache`, `CF-Cache-Status: EXPIRED` | yes |
| `/drama/7716799289175790593` | `200`, 21,865 B, sha `05147e39a7448005…` | `200`, 21,865 B, same | `Cache-Control: no-store`, `CF-Cache-Status: DYNAMIC` | yes |
| `/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F` | `302`, 49 B, `Location: /watch/7715280724953156885` | `302`, 49 B, same Location | `Cache-Control: no-store`, `CF-Cache-Status: DYNAMIC` | yes |

Timing public (curl): `/discover` 0.62 s, app.js 0.07 s, app.css 0.04 s, sw.js 0.56 s, drama 0.59 s, resolve 1.57 s. Origin: 1.03 / 1.74 / 1.37 / 1.24 / 1.67 / 1.91 s. No gzip/br difference in raw bodies (no Content-Encoding in curl without Accept-Encoding).

## Headless mobile Chromium 390x844 public tests

Access: signed in through the owner-only Access gate using a one-time email code sent to owner `mikaeelza@gmail.com` and read via Gmail MCP; no Access app/policy/service-token changes. Cloudflare Access signed-out `GET /` and subresources return `302` to `kuusan.cloudflareaccess.com` with Access cache-control. Login consumed the one-time code; no secret or cookie values recorded in this file.

Before purge (clean context and warmed persistent context both):
- `/discover` `200`, title Discover · TokLib, 20 `a.dramacard` anchors. Service worker registered `/sw.js`, state `activated`; Cache Storage `toklib-shell-v3` with `/static/app.js` 41,637 B `b800967e…` and `/static/app.css` 32,169 B `0983bead…` (no old assets).
- Pointer hit on first card: `STRONG.dramatitle` inside anchor; click event `defaultPrevented=false`; navigation requests to `/drama/{id}` fire; URL changes.
- Tapped card 1 `/drama/7716799289175790593` -> landed. Tapped card 2 `/drama/7713881830550082612` -> landed. Tapped card 3 `/drama/7717322520063857684` -> landed (all in same warmed context; clean context also tested cards 2/3 via re-opened `/discover`).
- `/drama/7716799289175790593`: Play link `a.bigplay` href `/watch/7716808931527511314` text `▶ Play · Episode 1`; tap hit `SPAN` inside anchor; click not prevented; landed `/watch/7716808931527511314`.
- Watch page: `#watchRoot` data-id `7716808931527511314`, data-episode `1`, data-total `79`, data-title `The Billionaire My Daughter Hired`; `watchVideo` src `/s/v/7716808931527511314`; controls playBtn/scrub/speed/mute/sheetMore present. Video auto-played: `paused:false`, `currentTime` 0.98 s clean / 1.28 s warm, `readyState:4`, `duration:65.79 s`, `error:null`; media response `GET /s/v/7716808931527511314` -> `206`, `Content-Type: video/mp4`, `Content-Range: bytes 0-6919270/6919271`, `Cache-Control: private, max-age=300`, `CF-Cache-Status: DYNAMIC`.
- Warmed persistent flow visited `/discover`, waited for SW, reloaded twice, visited `/`, returned `/discover`, all with same `toklib-shell-v3` cache hashes; card taps and video play (`currentTime:1.28 s`, media 206 same range) all passed.
- Console/page errors: `pageErrors=[]`; only console error/failed request is Cloudflare-injected `https://static.cloudflareinsights.com/beacon.min.js/vce701823e78c4301a35b7e07294d87301792088814092` blocked by the app's `script-src 'self'` CSP. The beacon does not execute and does not affect navigation. Cloudflare also emits internal speculation-prefetch `503` responses with `cf-speculation-refused: prefetch refused: not eligible` (`resourceType other`, `nav false`); final document response is `200`, not user-facing.
- No Access cookie redirect/path prefix/proxy rewrite on subresources: all app/static requests final `200` with local `Content-Type` and same-origin path.

After purge re-test (fresh clean context + fresh warmed persistent profile):
- Both scenarios passed with identical results: 20 cards, SW `toklib-shell-v3`, app.js 41,637 B `b800967e…`, app.css 32,169 B `0983bead…`; card taps 1/2/3 navigated; Play -> `/watch/7716808931527511314`; video played (`currentTime` 1.15 s clean / 1.47 s warm, `readyState:4`), media `206 video/mp4` range `bytes 0-6919270/6919271`; only Cloudflare-beacon CSP console error; zero page errors.
- Test write guard: page fetch override blocked POST `/api/progress` and `/api/bookmark` in browser (`blockedWritesInPage`: 2 progress posts per run; `apiWritesSeen` none reached network). Control-plane SQLite read-only check before and after all tests: progress rows 21 -> 21, bookmarks 0 -> 0, rows for tested video ids `7716808931527511314`/`7716808904495090951` = 0 -> 0. No test progress/bookmark rows left.

## Service and guardrails

- No service restart/config change: `systemctl is-active toklib` active, `MainPID=3741924`, `NRestarts=0`, active since 12:29:19 SAST; `/usr/local/bin/toklib` sha256 prefix `a1a8c7f4…`; `/api/login/status` active/Signed in. No env, profile, login-state, cookie, session-import, WARP/proxy, npm, DNS/tunnel or Access changes. No password/QR/login/import API call; only public Access one-time email login-code flow.
- Temp Playwright profiles/storage state containing Access cookies and all temporary files removed after evidence collection.
