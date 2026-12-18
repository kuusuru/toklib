# TokLib Pass 7c (Stage 1) deploy + approved login-state recovery — 17 Dec 2026

Control-plane, all timestamps SAST (+02:00) unless noted. Deploy gate: Tariq message `af87472c-24b2-4a76-b8d1-c58bba096b59`; state-restore go: Tariq message `5f484b84-3043-4bd3-893d-ac25f621a309`.

## Artifacts installed

| File | Owner:group mode | sha256 |
|---|---|---|
| `/usr/local/bin/toklib` | root:root 0755 | `811653f4e46403be14b664eaef15427d0dacc37e8c4c4300e3b7f3a33871c865` |
| `/opt/toklib/collector/collect.js` | root:root 0644 | `725ca3f959829306e526a7cea3a79deeba5a103b7838843e8449ff603920af99` |

Only those two files were installed. No env, WARP/proxy, profile, session-import, npm or amd64 changes; no password/QR/login calls.

## Backups (root-only 0600)

| Backup | Content sha256 |
|---|---|
| `/root/toklib.bin.pre-pass7c.20261217T0921Z.bak` | `dd5c9ec43676da0c473fd04df7b323ff0334fbadea2f6c0b53080edf3c9acec0` (Pass 7b) |
| `/root/toklib.collect.js.pre-pass7c.20261217T0921Z.bak` | `84ce20f4248ee74e7a7484e482c3c9f6f07cf7c3933907c01b5d8da2d3178546` (Pass 7b) |
| `/root/toklib.login-state.pre-pass7c-restore.20261217T0925Z.bak` | `{"state":"expired"}` (19 bytes; flipped by shutdown race) |

## Shutdown race and approved state restore

- 11:21:52: backup and install of both files; `systemctl restart toklib` began stopping old MainPID 3700977.
- 11:22:31: old process logged `personal feed failed (personal feed: browserContext.cookies: Target page, context or browser has been closed); trying clean session reset` then `personal feed unavailable (login session expired); serving anonymous feed`, writing `{"state":"expired"}` to `/var/lib/toklib/login-state.json`.
- 11:22:42: Pass 7c process started with state expired (`Session expired — sign in again`). Deploy gate verification failed on login state.
- 11:24:53: approved recovery started: stopped service cleanly (inactive, no toklib/worker processes remaining). Backed up login-state to root-only file.
- 11:25:08: atomically wrote exactly `{"state":"active"}` (18 bytes) via temp file in same dir, chown `toklib:toklib`, chmod 0600, rename over `login-state.json`. Final owner/mode/content verified; temp absent.
- Cookies untouched (names/count only read before start): 39 rows, distinct names 38; `sessionid`, `sessionid_ss`, `sid_tt`, `uid_tt` present.
- 11:25:33: started toklib cleanly once. No further restart.

## Live verification after recovery

Service: `active`, MainPID 3718179, NRestarts 0, active since 11:25:33 SAST, ExecMainStatus 0. Login status: `{"enabled":true,"label":"Signed in","notice":"","state":"active"}`. Home HTTP 200 shows `Signed in`.

- **Ep1 short link** `https://vt.tiktok.com/ZSGHF3BKU/`: `/resolve` HTTP 200; `data-drama="7715233405928641556"`, `data-drama-title="My GOD Only Says Yes"`, `data-episode="1"`, `data-episode-total="116"`, `data-id="7715280724953156885"`, `data-label="Episode 1"`, `data-part="1"`, `data-play="/s/v/7715280724953156885"`; Episodes (`data-act="episodes"`) and Next (`data-act="next"`) controls, `episodeSheet` and `episodeList` present.
- **Ep1 Range** bytes=0-1023 on `/s/v/7715280724953156885`: HTTP 206, `video/mp4`, `Content-Range: bytes 0-1023/37801654`.
- **Episodes API** `/api/episodes/7715280724953156885`: final HTTP 200, `ok:true`, `series.total=116`, 116 parts ordered numbers 1..116 and labels Episode 1..Episode 116; Episode 1 present; paid_flag_count 0; noplay_count 0; all `has_play` true. First attempt at 11:26:18 returned HTTP 502 with journal `api episodes 7715280724953156885: signed-in drama episodes collector: page.evaluate: Execution context was destroyed, most likely because of a navigation`; immediate retry returned HTTP 200. Transient startup navigation conflict; no session loss.
- **Episode 2** id `7715280736512773397`: `/resolve?url=7715280736512773397` HTTP 200; `data-id="7715280736512773397"`, `data-label="Episode 2"`, `data-part="2"`, `data-episode="2"`, `data-episode-total="116"`, `data-play="/s/v/7715280736512773397"`. Range bytes=0-1023 on that route: HTTP 206, `video/mp4`, `Content-Range: bytes 0-1023/15226551`.
- **Regression member** `7711316667040681236`: `/resolve` HTTP 200, 1 slide, `data-id="7711316667040681236"`, `data-play="/s/v/7711316667040681236"`; Range bytes=0-1023: HTTP 206, `video/mp4`, `Content-Range: bytes 0-1023/16817897`.
- **Headless mobile UI** (412x915, Chromium headless shell): Episodes sheet opens with 116 buttons numbered 1..116, 116 enabled, 0 paid, note `116 episodes`, title `My GOD Only Says Yes`; current Episode 1 has `aria-current="true"` and aria-label `Episode 1, current`. Close sheet then Next navigates to `/resolve?url=7715280736512773397`, one slide Episode 2. Tap plays video: `.slide.playing` true, `currentTime` 2.95s, paused false, readyState 4; media responses HTTP 206 `video/mp4`; 0 console errors, 0 page errors.

## Journal since final restart (11:25:33)

- 11:25:33 started; listening `(proxy=true, yt-dlp=true, collector=true)`; `home feed warm: 12 slides`.
- 11:26:15 `feed batch: items=7 dropped=2 personal=true`; `feed reserve: batches=11 items=54`.
- 11:26:18 one transient episode-list collector error (see above); retry succeeded.
- 11:28:15 `feed batch: items=8 dropped=0 personal=true`; `feed reserve: batches=11 items=54`.
- No `session_reset`, `session expired`, `session import`, panic or fatal lines. No session re-import.

## Cleanup

Temporary staged files `/home/ubuntu/toklib-linux-arm64.pass7c`, `/home/ubuntu/collect.js.pass7c`, the state temp file and all `/tmp/toklib-pass7c-*` files removed. Backups above retained root-only 0600.

Service left running on Pass 7c; do not restart again before Kael's shutdown-race fix passes Tariq's gate.
