# TokLib Pass 8 Stage 1 episodes navigation-retry hardening deploy — 17 Dec 2026

Control-plane, SAST (+02:00). Gate: Tariq message `12751c80-9820-4435-9ad8-c2feeaf38ba8` (binary + collect.js on top of Pass 8 race-fix).

## Artifacts installed

| File | Owner:group mode | sha256 |
|---|---|---|
| `/usr/local/bin/toklib` | root:root 0755 | `803f2da89401fe1c5018410ef4732db565445d84aac3ffe6e883c8a756055387` |
| `/opt/toklib/collector/collect.js` | root:root 0644 | `917e827aeac919c0ee828be82bf1c60513ee35de905494c474322deb616e5ed1` |

Backups root:root 0600 (prior backups retained):

- `/root/toklib.bin.pre-episodes-retry.20261217T0939Z.bak` — `80c6a941c546447990605f54d4f010e094792de8c730c4fe2b0df41cb1a57b25` (race-fix binary)
- `/root/toklib.collect.js.pre-episodes-retry.20261217T0939Z.bak` — `725ca3f959829306e526a7cea3a79deeba5a103b7838843e8449ff603920af99`

No npm install, env, WARP/proxy, profile, login-state, session-import or other collect.js changes; no password/QR/login/import calls.

## Service and state after restart (11:39:34 SAST)

- Service `active`, MainPID 3725163, NRestarts 0, ExecMainStatus 0, active since 11:39:34 SAST.
- `/var/lib/toklib/login-state.json` remains `toklib:toklib` 0600, 18 bytes, `{"state":"active"}`.
- `/api/login/status` -> `{"enabled":true,"label":"Signed in","notice":"","state":"active"}`.
- Home HTTP 200 shows `Signed in` (no expired badge).

## FIRST call after restart: cold `/api/episodes/7715280724953156885`

Sent at 09:39:48 UTC (14 s after start), before any `/resolve` or UI call, no pre-warm.

- HTTP **200** on first attempt, `ok:true`, `series.total=116`, 116 parts, labels Episode 1..Episode 116 and numbers 1..116 ordered; Episode 1 present; paid_count 0, noplay_count 0, all `has_play` true.
- Ep2 id `7715280736512773397` label Episode 2 play `/s/v/7715280736512773397`; Ep116 label Episode 116.
- No 502; no navigation-destroyed error; no retry log line (the hardened path was not needed on this live call).

## Journal since restart (11:39:34–11:41:01 SAST)

- Old PID 3721524 `toklib stopped`; systemd stop/start normal; new PID 3725163 `listening on 127.0.0.1:8787 (proxy=true, yt-dlp=true, collector=true)`; `home feed warm: 6 slides`; 11:39:45 `feed batch: items=6 dropped=1 personal=true`, `feed reserve: batches=11 items=53`.
- Keyword scan over the full window after all API/UI tests: session expired=0, expired=0, session_reset=0, keeping login state active=0, session import=0, personal feed failed=0, error=0, retry=0, retrying=0, navigation=0, destroyed=0, panic=0, fatal=0.

## Live read-only proof

- **Ep1** `/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F`: HTTP 200, `data-drama="7715233405928641556"`, `data-drama-title="My GOD Only Says Yes"`, `data-episode="1"`, `data-episode-total="116"`, `data-id="7715280724953156885"`, `data-label="Episode 1"`, `data-part="1"`, `data-play="/s/v/7715280724953156885"`, Episodes+Next controls. Range bytes=0-1023: HTTP 206 `video/mp4`, `Content-Range: bytes 0-1023/37801654`.
- **Ep2** `7715280736512773397` `/resolve`: HTTP 200, 1 slide, `data-id="7715280736512773397"`, `data-label="Episode 2"`, `data-part="2"`, `data-episode="2"`, `data-episode-total="116"`, `data-play="/s/v/7715280736512773397"`. Range bytes=0-1023: HTTP 206 `video/mp4`, `Content-Range: bytes 0-1023/15226551`.
- **Regression** member `7711316667040681236`: `/resolve` HTTP 200, 1 slide, `data-id="7711316667040681236"`, `data-play="/s/v/7711316667040681236"`. Range bytes=0-1023: HTTP 206 `video/mp4`, `Content-Range: bytes 0-1023/16817897`.
- **Headless mobile UI** (412x915 via localhost-only SSH forward): Episodes sheet lists 116 buttons numbered 1..116, 116 enabled, 0 paid, note `116 episodes`, title `My GOD Only Says Yes`; current Ep1 has `aria-current="true"` and aria-label `Episode 1, current`. Close sheet then Next opens `/resolve?url=7715280736512773397` with 1 Episode 2 slide; tap plays video (`.slide.playing` true, currentTime 2.46s, paused false, readyState 4), media HTTP 206 `video/mp4`; 0 console errors, 0 page errors.

## Cleanup

Staged files `/home/ubuntu/toklib-linux-arm64.episodes-retry`, `/home/ubuntu/collect.js.episodes-retry` and `/tmp/toklib-retry-*` removed. Backups retained root-only 0600. Service left active on the new artifacts.
