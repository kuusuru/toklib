# TokLib M3 bounded local-disk media cache deploy - 17 Dec 2026

Gate: Tariq message `26b6de2b-7f5a-4c4a-8c53-54e2d5298df1` (M3 media cache, binary-only). Operator: D&CM. Deploy 21:22 UTC (23:22 SAST); origin checks 21:23-21:30 UTC; public mobile check 21:28-21:29 UTC.

## Result

- **Deployed and live:** `/usr/local/bin/toklib` sha256 `a95bb0282fd652d323823653297452f3a27506a932f5e7df40953efbb548fddd` (15,073,442 B, root:root 0755). `collect.js` untouched, still `d877e6e06b3dc454daf24455d1dad3ed31065d41b8ed030dbdca414e2f7771bf`.
- **Backup:** `/root/toklib.bin.pre-mediacache.20261217T2122Z.bak`, root:root 0600, sha256 `9afe10e2637b0ead7500f29d5a0556ac903c163cd5082c93d577628c5faefcce` (previous live binary). Prior backups preserved.
- **Service:** active MainPID `3961583`, NRestarts `0`, ExecMainStatus `0`, active since `2026-12-17 23:22:53 SAST`. `login-state.json` `{"state":"active"}`; `/api/login/status` active/Signed in. Journal since restart: normal stop/start, listening, `home feed warm: 3 slides`; 0 expired/reset/session_reset/error/panic/fatal and no "media cache disabled" line.
- **Cache dir:** `/var/lib/toklib/media-cache`, `toklib:toklib` 0755 (created; no env var set, other env values untouched). `/api/cache/stats` 200: `enabled: true`, `capacity_bytes: 21474836480` (20 GiB), `dir: /var/lib/toklib/media-cache`.

## Origin checks

- Range `0-1023` on `/s/v/7716808931527511314`: first 206, 1,024 B, `Content-Range: bytes 0-1023/6919271`, `video/mp4`, 23.7 ms.
- Repeat after the fill: 206 with the same Content-Range, 0.86-2.2 ms; `hits` rose 0 -> 1 -> 2 -> 3, `misses` stayed 5, `fills 1`, `used_bytes 6919271`, `entries 1`, `repeat_watch_avg_ms` ~0.1 ms, `fill_failures 0`, `evictions 0`. Mid-file range `3000000-3001023` also 206 from cache (`hits` 3).
- Suffix range `bytes=-1024`: 206, 1,024 B, `Content-Range: bytes 6918247-6919270/6919271`.
- Range starting at the end `bytes=6919271-`: **416**, 0 B, `Content-Range: bytes */6919271`.
- HEAD: 200, `Content-Length: 6919271`, `Content-Type: video/mp4`, `Accept-Ranges: bytes`.
- Invalid id `/s/v/1` Range 0-1023: 404, and `used_bytes` unchanged (16,416,685 before and after).
- Pages 200: `/` 1,202 B, `/discover` 16,879 B, `/for-you` 13,008 B, `/drama/7716799289175790593` 21,939 B, `/watch/7716808931527511314` 18,395 B (Next anchor `/watch/7716808904495090951`), `/mylist` 5,178 B.

## Public mobile check (390x844 touch, authenticated)

- Hub `/`: 86 drama links (72 unique), 13 sections, hero `The Billionaire My Daughter Hired`, badge `Signed in`.
- For You: `/for-you`, signed in, 11 feed cards.
- Watch: episode 1 playing, swipe up -> `/watch/7716808904495090951` episode 2 playing `readyState 4`, media 206 `video/mp4` `bytes 0-7312895/7312896`, Next anchor to episode 3.
- Repeat playback of episode 2: `readyState 4` in 2,469 ms with 1 media request; cache `hits` rose 6 -> 7 (served from cache).
- Cache Storage: only `toklib-shell-v4-4598bb79c7ff` (no older v4/v3).
- 0 page errors, 0 app-origin console errors; `POST /api/progress` blocked by the test harness.

## Disk

- `/var/lib/toklib/media-cache`: 16,417,176 B (~15.7 MiB) after the tests, against the 20 GiB cap, 4 entries. Host root filesystem 23G used, 171G free (12%).

## Residuals

- No paid/locked episode id is exposed by the live catalog: 40 limited-free dramas sampled through `/api/episodes` all reported paid 0 (paid/locked content is filtered before catalog insert). The 404 control therefore used an invalid id; the paid/locked 404 path could not be exercised with a real id.
- `home feed warm: 3 slides` after restart (vs 9 earlier); the feed then served normally, no error.
- Temporary Playwright profile, storage state, script, log, result and OTP files removed from `/tmp/opencode`.
