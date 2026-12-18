# TokLib Pass 8 Stage 2 combined build deploy — 17 Dec 2026

Control-plane, SAST (+02:00) unless noted. Gate: Tariq message `c70fa417-5f2f-4be7-bde1-9820c30aa995`.

## Artifacts installed

| File | Owner:group mode | Size | sha256 |
|---|---|---|---|
| `/usr/local/bin/toklib` | root:root 0755 | 14,549,154 | `a1a8c7f48d9f185df759120b84249a37e78a567a339e5e92e373feffd9aed8b4` |
| `/opt/toklib/collector/collect.js` | root:root 0644 | 62,247 | `3838eb1403261c44e3526138ca5f7393792dd5c35017c541ee46aa580422fd9d` |

Backups root:root 0600 (prior backups retained):

- `/root/toklib.bin.pre-stage2.20261217T1029Z.bak` — `803f2da89401fe1c5018410ef4732db565445d84aac3ffe6e883c8a756055387` (Pass 8 episodes-retry binary)
- `/root/toklib.collect.js.pre-stage2.20261217T1029Z.bak` — `917e827aeac919c0ee828be82bf1c60513ee35de905494c474322deb616e5ed1`

No npm install, env, WARP/proxy, profile, login-state, session-import changes; no password/QR/login/import calls.

## Service and state (restart 12:29:19 SAST / 10:29:19 UTC)

- Service `active`, MainPID 3741924, NRestarts 0, ExecMainStatus 0, active since 12:29:19 SAST.
- `/var/lib/toklib/login-state.json`: `toklib:toklib` 0600, 18 bytes, `{"state":"active"}`.
- `/api/login/status`: `{"enabled":true,"label":"Signed in","notice":"","state":"active"}`. Home HTTP 200 shows `Signed in`.

## Journal since restart (12:29:10–12:36:22 SAST)

- Old PID 3725163 `toklib stopped`; systemd stop/start normal; new PID 3741924 `listening on 127.0.0.1:8787 (proxy=true, yt-dlp=true, collector=true)`; `home feed warm: 4 slides`.
- 10:29:32 `feed batch: items=10 dropped=1 personal=true` / `feed reserve: batches=11 items=53`.
- 10:31:29 `feed batch: items=9 dropped=1 personal=true` / `feed reserve: batches=11 items=53`.
- 10:33:30 `feed batch: items=11 dropped=3 personal=true` / `feed reserve: batches=11 items=53`.
- 10:35:30 `feed batch: items=6 dropped=2 personal=true` / `feed reserve: batches=11 items=53`.
- One optional creator-probe line at 10:32:18: `browser profile collector failed for @skybridgetv_ca_01: collector profile: no items returned (TikTok page HTTP 200 loaded without video data; often a temporary rate limit, try again shortly)`.
- Keyword scan: `session expired`=0, `expired`=0, `session_reset`=0, `keeping login state active`=0, `session import`=0, `personal feed failed`=0, `error`=0, `warning`=0, `panic`=0, `fatal`=0.

## Live read-only proof (HTTP status | curl time_total | bytes)

- **Discover default** `GET /discover`: `200 | 7.083s | 16,845` — 20 unique drama cards (`/drama/` links), tabs Popular/New/Ranking/Categories present, HOT badges 20, NEW badges 2, no warning/error text.
- **Ranking** `GET /discover?tab=ranking`: `200 | 3.477s | 17,945` — 20 ranked rows with rank numbers 1..20, 20 unique drama links; no warning text.
- **Categories** `GET /discover?tab=categories`: `200 | 2.669s | 7,934` — 60 category chips (Fantasy, Cultivation, Celebrity, Workplace, Werewolf, ...), category index only (0 drama cards).
- **Search "love"** `GET /discover?q=love`: `200 | 3.638s | 2,076` — 0 results; page notice `No dramas came back for that search. Try another title.` (TikTok returned empty; not an HTTP error).
- **Search title** `GET /discover?q=My+GOD+Only+Says+Yes`: `200 | 4.040s | 3,481` — 2 cards both titled `My GOD Only Says Yes`, `/drama/7715233405928641556` and `/drama/7715742769625519110`.
- **Drama detail** `GET /drama/7715233405928641556`: `200 | 6.774s | 29,829` — title `My GOD Only Says Yes`, 116 episode entries `data-episode` 1..116 (0 locked), `More like this` 12 real cards, Play link `Play · Episode 1` -> `/watch/7715280724953156885` (after test-progress cleanup; see Cleanup).
- **Cover proxy** `GET /s/d/7715233405928641556`: `200`, `Content-Type: image/jpeg`, `Content-Length: 215,579`, `Cache-Control: private, max-age=300`.
- **Resolve redirects** `GET /resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F` no `-L`: `302 Found`, `Location: /watch/7715280724953156885`. `GET /resolve?url=7715280724953156885&t=42000`: `302`, `Location: /watch/7715280724953156885?t=42000`.
- **Watch Ep1** `GET /watch/7715280724953156885`: `200 | 0.018s | 22,580` — `id="watchRoot"`, `watchVideo` src `/s/v/7715280724953156885`, `watchScrub`, `watchSpeed`, `watchMute`, `watchPlayBtn`, episodes/share/mylist/Next controls, `id="endCard"`; `#episodeList` 116 links/entries with current Ep1; `#sheetMore` "More dramas" 8 cards (/drama/ links, titles: Collected All Soul Fragments; Five Heirs; The Pearl of Pelican Key; The Baby Came Knocking: CEO Daddy, You're Mine; Trapped in the Compound; Thor's Forgotten Brother; Reformed Nanny , Rich Employer; The Clan's Beloved Sleep Nanny), same 8 as `endCard`. Range bytes=0-1023 on `/s/v/7715280724953156885`: `206`, `video/mp4`, `Content-Range: bytes 0-1023/37801654`.
- **Episodes API** `GET /api/episodes/7715280724953156885`: `200 | 0.0037s | 73,248` — `ok:true`, `series.total=116`, 116 ordered parts labeled Episode 1..116, paid_count 0. `parts[1].video.id` = `7715280736512773397`.
- **Resolve Ep2** `GET /resolve?url=7715280736512773397` no `-L`: `302 Found`, `Location: /watch/7715280736512773397`. `GET /watch/7715280736512773397`: `200 | 0.0057s | 22,579` — `watchRoot` data-episode 2, video src `/s/v/7715280736512773397`, note `Episode 2 / 116`, current Ep2 in sheet, sheetMore present. Range bytes=0-1023 on `/s/v/7715280736512773397`: `206`, `video/mp4`, `Content-Range: bytes 0-1023/15226551`.
- **Regression member** `GET /resolve?url=7711316667040681236`: `302 Found`, `Location: /watch/7711316667040681236`. `GET /watch/7711316667040681236`: `200 | 17.659s | 15,067` — `watchRoot`, video src `/s/v/7711316667040681236`, no errors. Range bytes=0-1023: `206`, `video/mp4`, `Content-Range: bytes 0-1023/16817897`.
- **Paid guard** live `My GOD Only Says Yes` has 0 paid episodes among 116; no live paid item to probe. Synthetic tests cover locked watch page (no video/watchVideo/`/s/v/` route).
- **Extra creator probe** `GET /resolve?url=%40skybridgetv_ca_01`: `200 | 4.644s | 2,833` but feed error page text `TikTok did not return this creator's videos right now (it sometimes rate-limits profile requests). Try again in a minute.` Corresponding journal line 10:32:18 noted above. No change to video/drama path.
- **Extra series probe** `GET /series/s_e598556caa`: `200 | 0.0099s | 168,955`, 116 slides, no errors.
- **My List** `GET /mylist`: `200 | 0.0014s | 5,525` — title `My List`, Continue watching present (12 rows shown), Saved dramas 0 (no `Nothing saved yet` because continue rows exist). `/api/library`: continue 17 rows, bookmarks 0. No test bookmarks/saves created.
- **Headless mobile 390x844** (SSH localhost forward): `/resolve` short link responded `302` -> landed `/watch/7715280724953156885`; controls present; video played (`paused:false`, `currentTime:1.88s`, `readyState:4`; media `206 video/mp4`, range `bytes 0-37801653/37801654`). Speed click -> `1.25x` and `playbackRate 1.25`; mute click -> `Unmute`/`muted:true`; scrubber input 100 -> `currentTime 27.52s`. Episodes sheet: 116 numbered link buttons 1..116, 0 paid, current Ep1 `aria-current="true"` href `/watch/7715280724953156885`, note `Episode 1 · 116 episodes`, More dramas 8 real cards with `/drama/` hrefs. Closed sheet; Next (`/watch/7715280736512773397`) opened Episode 2 watch page (`data-episode 2`, video src `/s/v/7715280736512773397`) which played (`paused:false`, `currentTime:1.50s`; media `206 video/mp4`, range `bytes 0-15226550/15226551`); Ep2 sheet current Ep2 `aria-current="true"`, 8 More dramas cards. 0 console errors, 0 page errors.

## Cleanup and test-data note

- Staged files `/home/ubuntu/toklib-linux-arm64.stage2`, `/home/ubuntu/collect.js.stage2` and `/tmp/toklib-stage2-*` removed.
- The Stage 1/2 headless UI checks had created two live progress rows for this drama (video ids `7715280724953156885` and `7715280736512773397`); the Stage 2 run updated the Ep1 row via a keepalive progress POST that bypassed the Playwright route stub. Both exact rows were backed up root-only to `/root/toklib.progress-stage2-test-backup-20261217T1036Z.json` (0600, 588 B) and deleted as user `toklib` from `/var/lib/toklib/toklib.db` (rowcount 2; progress rows 19 -> 17; `PRAGMA integrity_check` = ok; other progress rows untouched; bookmarks 0). Re-read `/drama/7715233405928641556` after cleanup confirms `Play · Episode 1` -> `/watch/7715280724953156885` and 0 current ep card. Rollback for deleted test rows is the JSON backup under `/root`.
- Service left active on the Stage 2 artifacts; not restarted again.
