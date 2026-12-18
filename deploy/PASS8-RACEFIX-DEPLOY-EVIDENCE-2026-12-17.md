# TokLib Pass 8 Stage 1 shutdown-race hotfix deploy — 17 Dec 2026

Control-plane, SAST (+02:00). Gate: Tariq message `52456595-9e79-4eaf-a350-ecccd78a5450`.

## Artifact installed (binary only)

- Approved arm64 binary sha256 `80c6a941c546447990605f54d4f010e094792de8c730c4fe2b0df41cb1a57b25` -> `/usr/local/bin/toklib` root:root 0755.
- `collect.js` untouched at sha256 `725ca3f959829306e526a7cea3a79deeba5a103b7838843e8449ff603920af99`, root:root 0644.
- Backup: `/root/toklib.bin.pre-racefix.20261217T0931Z.bak`, root:root 0600, sha256 `811653f4e46403be14b664eaef15427d0dacc37e8c4c4300e3b7f3a33871c865` (Pass 7c binary). Older backups retained.
- No env, WARP/proxy, profile, login-state, session-import, collect.js or npm changes; no password/QR/login calls; no session re-import.

## Restart and state

- Restart 11:31:51 SAST. Service active, MainPID 3721524, NRestarts 0, ExecMainStatus 0, active since 11:31:51 SAST.
- `/var/lib/toklib/login-state.json` remains `toklib:toklib` 0600, 18 bytes, `{"state":"active"}`.
- `/api/login/status`: `{"enabled":true,"label":"Signed in","notice":"","state":"active"}`. Home HTTP 200 shows `Signed in`.
- Journal from 11:31:30:
  - 11:31:51 old PID 3718179 `toklib stopped`; systemd Stopping/Deactivated/Stopped/Started; new PID 3721524 `toklib listening on 127.0.0.1:8787 (proxy=true, yt-dlp=true, collector=true)`; `home feed warm: 20 slides`.
  - 11:32:13 `feed batch: items=6 dropped=0 personal=true`; `feed reserve: batches=11 items=54`.
  - Keyword scan: `session expired`=0, `session_reset`=0, `keeping login state active`=0, `session import`=0, `personal feed failed`=0, panic/fatal/error=0.

## Live read-only proof

- **Ep1** `/resolve?url=https%3A%2F%2Fvt.tiktok.com%2FZSGHF3BKU%2F`: HTTP 200; `data-drama="7715233405928641556"`, `data-drama-title="My GOD Only Says Yes"`, `data-episode="1"`, `data-episode-total="116"`, `data-id="7715280724953156885"`, `data-label="Episode 1"`, `data-part="1"`, `data-play="/s/v/7715280724953156885"`, Episodes + Next controls, `episodeSheet`/`episodeList` present. Range bytes=0-1023 on the play route: HTTP 206 `video/mp4`, `Content-Range: bytes 0-1023/37801654`.
- **Episodes API** `/api/episodes/7715280724953156885`: HTTP 200, `ok:true`, `series.total=116`, 116 parts, ordered numbers 1..116 and labels Episode 1..Episode 116; Episode 1 present; paid_count 0, noplay_count 0, all `has_play` true.
- **Ep2** id `7715280736512773397`: `/resolve?url=7715280736512773397` HTTP 200, 1 slide, `data-id="7715280736512773397"`, `data-label="Episode 2"`, `data-part="2"`, `data-episode="2"`, `data-episode-total="116"`, `data-play="/s/v/7715280736512773397"`. Range bytes=0-1023: HTTP 206 `video/mp4`, `Content-Range: bytes 0-1023/15226551`.
- **Regression** `7711316667040681236`: `/resolve` HTTP 200, 1 slide, `data-id="7711316667040681236"`, `data-play="/s/v/7711316667040681236"`; Range bytes=0-1023: HTTP 206 `video/mp4`, `Content-Range: bytes 0-1023/16817897`.

## Cleanup

Staged binary `/home/ubuntu/toklib-linux-arm64.racefix` and `/tmp/toklib-racefix-*` removed. Service left active on the race-fix binary; no further restart performed after verification.
