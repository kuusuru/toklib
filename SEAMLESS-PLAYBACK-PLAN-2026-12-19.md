# TokLib — continuous episode playback plan

19 Dec 2026 · Read-only review of `toklib/src` (Go app, `web/app.js`, `web/app.css`, `web/pages.html.tmpl`, `media_cache.go`, `range.go`, `prebuf.go`, `media.go`, `server*.go`, `cold_prefetch.go`). No code changed. Nothing deployed.

**Ask:** moving from episode to episode should feel like the episode never cut off — a constant loop through the drama.

---

## 1. Diagnosis: what causes the visible cut today

Three client-side steps and one server-side stall stack on top of each other at every episode boundary.

**D1 — the swap fades the same `<video>` to black, then re-seeds it with a poster (largest visible gap).**
Auto-advance is already in place: `createWatchAutoAdvance` (`web/app.js:1221`) catches `ended` and calls `schedule(() => nav(href), 250)` (`app.js:1293`) — a 250 ms wait before anything starts. `nav` is `watchSwap.swap(href, {autoplay:true})` (`app.js:1747`). `createWatchSwap.apply` then mirrors the next page's `src` and `poster` onto the **same live `<video>`** (`mirrorAttrs(video, freshVideo, ['src','poster'])`, `app.js:1348`). Setting `src` throws away the decoded last frame, paints the poster (a cover image, `pages.html.tmpl:323`) or black, and restarts metadata + first-frame decode. On top of that `fade()` adds `.fading` (`app.js:1369`), and `.watchvideo.fading { opacity: 0 }` with `transition: opacity .18s` (`web/app.css:307–308`) fades to the black stage background. So the viewer sees: last frame → fade to black → cover/poster → first frame. That is the "cut".

**D2 — a cold next episode is withheld by the server until the whole file has downloaded.**
Browsers request the whole file as an open range (`Range: bytes=0-`; live capture in `STATE.md` shows `/s/v/…` answering `206 … 0-7312895/7312896`). On a media-cache miss `MediaCache.Serve` → `serveFill` (`media_cache.go:514`) resolves `bytes=0-` via `ResolveRange` (`range.go:73`, `Open`) to `end = total-1`, then calls `f.waitFor(ctx, end+1)` (`media_cache.go:574`) — i.e. it waits until **every byte of the file** is written before sending headers. `fillReader` could stream bytes as they arrive, but the 206 branch does not use it until that wait passes. The RAM prebuffer cannot rescue this: `prebufRange` (`prebuf.go`) only answers when `end < len(e.data)`, and the prebuffer holds at most 1 MiB (`TOKLIB_PREBUF_BYTES`, `config.go:140`), so every `bytes=0-` misses it. Result: a next episode that is not already on disk shows nothing until a full 7–37 MB download completes. This also hits the first watch of any episode, not only swaps.

**D3 — the warm-up that exists is thin and has to be redone at swap time.**
`createWatchNextPreload` (`app.js:1472`) fires once per page load, only at 15 % progress (`app.js:1473`), and sends a 2-byte `Range` GET to start the fill plus a fetch of the next `/watch/{id}` HTML. The prefetched HTML is discarded (only its status is recorded) and cannot be reused from HTTP cache because rendered pages are `Cache-Control: no-store` (`server.go:146`, `render`). So `swap()` issues a second full `/watch/{next}` request (`app.js:1387`), and the server re-renders it (`handleWatchPage`, `server_stage2.go:528`) before `src` is set. Nothing warms episode N+2; the warm-up is reset after each swap (`watchPreload.reset()` in `onSwap`) and aborted on `pagehide`.

**D4 — seams on arrival.** After every natural advance `pendingTip()` shows the "Moved to episode N" pill with a Replay button (`createWatchAutoAdvance.showTip`, `app.js:1238–1290`) for 2.6 s. The scrub preview keeps the **previous episode's** media: `pvVideo.src` is set once at init (`app.js:1848`) and never updated in `onSwap`. The swap spinner appears after 300 ms (`createWatchSwap.SPINNER_MS`).

**D5 — the hub does not continue where the player left off.** `saveProgress()` writes `position_ms = duration` on `ended` (`app.js:1702–1706`, called from `ended` at `app.js:1757`). `handleAPILibrary` (`server.go:601–633`) builds Continue watching from raw `ProgressList` rows with no finished test, so the card for a just-finished drama links to the *finished* episode with `?t=<full duration>`. On that page `handleWatchPage` only runs `resumePositionMs` when `StartMs == 0` (`server_stage2.go:564`), so the explicit `t` is honoured: the player seeks to `duration − 0.25 s` (`app.js:1719`), plays a quarter second, and auto-advances. The shelf shows a full progress bar and a full-duration time label instead of "Episode N+1".

**D6 — bandwidth contention at the boundary.** `handleMedia` calls `StartDramaColdPrefetch(v.DramaID)` on the first media byte of any episode (`media.go:161`, `cold_prefetch.go`), queueing all 116 episodes for upload to tg-s3 with 2 workers. That runs while the viewer is waiting for the fill of the current/next episode, and warm fills share the 4-slot fill semaphore (`TOKLIB_MEDIA_CACHE_FILLS`, `config.go:146`; `MediaCache.beginFill`), so a playback miss can fall through to uncached passthrough when slots are taken by warm-ups.

---

## 2. Seamless-playback design

**Target:** the last decoded frame of episode N stays on screen until episode N+1's first frame is decoded and playing; the flip happens between two real frames. No fade to black, no poster, no toast. Audio switches once. This is a true episode boundary, so the visual change is unavoidable; everything around it should be invisible.

### 2.1 Client: two `<video>` elements, one visible

**Markup** (`web/pages.html.tmpl` watch template): keep `#watchVideo` as the active element and add a sibling standby `#watchVideoB` with the same `.watchvideo` class, `muted playsinline webkit-playsinline preload="auto"`, positioned over the stage. Both sit inside `#watchStage`; visibility is controlled by a class (`opacity: 1/0`), not `display`, so both keep their decoded frames. Exactly one has `src` once a flip settles.

**State:** `active` / `standby` element references plus a small state machine per standby: `idle → fetching → loading → ready → promoted | failed | aborted`. Only one standby exists, so there is never more than two decoders.

**Warm (the standby):**
1. Trigger on the active element's `timeupdate` when `next` exists and is a free `/watch/{id}` (same test as today: `root.querySelector('a[data-act="next"][href]')`; paid/locked next and last episode have no href, so they are never warmed and no `/s/v/` request is ever made for a paid id).
2. Start when progress ≥ 0.10 **or** remaining ≤ 15 s, whichever comes first, and not before the first `playing` event of the active episode (do not spend data on a page the viewer has not started). Skip when `navigator.connection.saveData` or `effectiveType` is `slow-2g`/`2g`.
3. Fetch the next page HTML (from the in-memory page cache below, else network). Read its `#watchRoot video` `src`; if absent (paid/error page) go to `failed`. Set standby `src`, `poster` removed, `playbackRate = active.playbackRate`, `muted = true` (autoplay policy), call `load()`.
4. `ready` = `readyState >= HAVE_FUTURE_DATA (3)`, not `canplaythrough`. With the D2 server fix the first bytes arrive immediately, so readiness comes in a few hundred milliseconds instead of after a whole-file download. Deadline 12 s.

**Promote (natural end or manual jump):**
1. Natural end remains triggered only by `ended` on the active element (keeps the existing seek-guard rule in `createWatchAutoAdvance.handleEnded`; no new trigger, so no double-advance). Manual paths — Next/Prev rail, swipe/scroll gesture, Episodes sheet, end-card play — and `popstate` call the same `go(href)`.
2. If standby is `ready` for that href: `standby.currentTime = 0` (a saved partial position for the next episode is intentionally not resumed during a binge), `standby.play()`. On `playing` or the first `requestVideoFrameCallback`: add `.active` to standby and remove from active (140 ms opacity crossfade; instant under `prefers-reduced-motion`), call `standby.muted = activeMuted`. Then `active.pause()`, remove its `src`, `active.load()` to release the decoder, swap roles.
3. If the standby is not ready for that href (manual jump to a different episode, or warm not finished): keep the existing path — spinner after 300 ms, fetch page, load standby, promote on `playing`; fall back to today's `watchSwap` if standby errors or misses the 12 s deadline.
4. Update URL and DOM **at the flip**, not before: `history.pushState`, mirror `data-id`, `data-episode`, `data-start-ms`, `data-duration`, `data-caption`, `data-handle`, `data-prev-href`, title texts, `.watchrail`, `#episodeList`, `#endCard` (same list as `apply` today, `app.js:1349–1365`). Attach `timeupdate`/`pause`/`ended` handlers to both elements and ignore events whose target is not the current active element.
5. Immediately start warming episode N+2 into the element that just became standby. The chain never stops: one playing, one ready.

**Progress saving:** one `saveProgress(el)` that takes the active element. Before the flip, save the ending episode with `position_ms = duration_ms` (as today). After the flip the first `timeupdate` of the new active episode saves its own id from 0. `visibilitychange` and `pagehide` save the active element only. The pause-flash guard (`.pauseflash`) must treat "standby playing / promoting" like `watchSwap.isBusy()` so the flip never flashes a pause icon.

**Fallback and failure:** standby `error`, missing `src`, `play()` rejection, or deadline → mark `failed`, release standby, let the existing unavailable panel (`createWatchUnavailable`) and Retry/Next behaviour handle the active episode. If `play()` rejects because autoplay is blocked, show the play control on the standby instead of silently stalling. If the viewer pauses/leaves during warm, abort the page fetch but let the server-side fill finish (it is useful to the next visit).

**End of drama:** no free next → no warm. `ended` shows the existing end card with "You finished this episode" and Up-next suggestions. Optional, default off: an "Autoplay next drama" setting that starts episode 1 of the first suggestion after a 10 s visible countdown with a Cancel button.

**Settings:** `Autoplay next episode` (default on = today's behaviour), playback speed, mute state, rail collapsed state in `localStorage` (speed and mute are currently per-page-load variables in `initWatch`, so they reset on a hard reload).

**Page prefetch cache:** a small in-memory `Map<href, {html, at}>` (TTL ~60 s, max ~4 entries) holding the HTML fetched by the preload; `swap`/warm read it instead of hitting `/watch/{id}` again (removes D3's serial re-render). On a miss it fetches as today. Progress data inside cached HTML can be stale; only `src`, the series rail/episode list and end-card markup are taken from it, and the URL state is still driven by the fresh result when available.

### 2.2 Server: let a cold episode start playing before the fill ends

In `MediaCache.serveFill` (`media_cache.go:514–589`), do not wait for `end+1` when the requested range reaches EOF:
- `bytes=0-` (open range from 0): answer **200 OK** with `Content-Length: total`, `Accept-Ranges: bytes`, `Cache-Control` from `videoCacheControl(200)`, and stream `io.Copy(w, newFillReader(ctx, store, f, 0, -1))`. `fillReader.Read` (`media_cache.go:726`) already returns written bytes as they appear and blocks on the fill's notify channel otherwise. Wait only for `total` (headers) and the first byte, not the last.
- Open range with `start > 0` (`bytes=X-`): answer 206 with `Content-Range: bytes X-(total-1)/total`, `Content-Length: total-X`, then the same streaming reader from `X`.
- Bounded ranges and suffix ranges keep the current `waitFor(end+1)` path: they are small (probes, `bytes=0-1023`, seek-gap requests) and the existing tests in `media_cache_test.go` pin them.
- `prebufRange` stays as-is; it is a 1 MiB RAM shortcut for small bounded ranges, not the episode path.

This turns the first-frame delay on a cold episode from "full download time" into "time to first bytes + decoder start", and the dual-video standby then absorbs even that.

### 2.3 Server: keep the pipe clear at the boundary

- **Reserve fill slots.** `beginFill` uses one shared `sem` (4 slots). Warm fills from the 2-byte probe and the standby must not cause a real playback request to skip the cache. Give warm/probe fills a separate budget (e.g. playback fills keep 3 of 4 guaranteed; warm fills only start when at least one free slot remains), and dedupe per id as today.
- **Separate priority for whole-drama cold upload.** `StartDramaColdPrefetch` (`media.go:161`) should be deferred until the current playback fill has committed (or ~20 s of playback), and paused while a playback fill is waiting on upstream bytes, so the 116-episode tg-s3 upload is not competing with the stream the viewer is watching.
- **Optional server-side warm on watch render.** `handleWatchPage` already knows `v.NextHref`; it can enqueue a low-priority warm for that id so the fill starts before the browser has even parsed the page. Do this only with the reserved-slot rule above.

### 2.4 Acceptance criteria

1. **Frame continuity:** on a same-origin test harness with a fresh (evicted) cache, stepping ep 1 → ep 2 → ep 3 shows zero painted frames that are neither the last frame of the ending episode nor a frame of the next episode: no `.fading` opacity-0 interval, no poster image, no black stage. Check with a Playwright screenshot stream or `requestVideoFrameCallback` timestamps on both elements.
2. **Timing:** ep N `ended` timestamp → ep N+1 first presented frame ≤ 150 ms on localhost/desktop and ≤ 400 ms with a throttled 10 Mbps / 80 ms profile, cold cache. Record today's number first with the same harness as the baseline.
3. **Cold-start fix measured separately:** `curl -r 0- /s/v/{cold-id}` returns response headers and first body bytes in < 200 ms while the fill is still running, and the response body is byte-identical to the committed file.
4. **Chain:** after ep N promotes, the standby is already loading N+1… i.e. N+2 is warm before ep N+1 reaches 50 %. After a manual sheet jump to ep 40, ep 41 warms next; ep 39 warms after Prev.
5. **No regressions on guarded paths:** paid/locked next never warmed (zero `/s/v/{paid}` requests); last episode shows end card and "You finished this episode", no warm; natural-end vs paused-then-dragged-to-end guard still blocks auto-advance in both synthetic scenarios (`watch_autoadv_node_test.js`); speed (up to 3x), mute and rail collapsed state carry across the flip; `prefers-reduced-motion` flips instantly.
6. **State:** URL, title, episode number, rail highlight, episode-sheet list and end card all update at the flip; browser Back returns to ep N in place via `popstate`; one hard reload on ep N+1 starts playback and warms N+2.
7. **Progress:** ep N row = duration; ep N+1 row starts at 0 and advances; hub Continue watching shows ep N+1 (not the finished ep N).
8. **Failure:** aborting `/s/v/{next}` or the page fetch in Playwright gives the existing spinner → unavailable panel/end-card path, no silent dead player, no audio from the standby.
9. **Resources:** after a flip only one element has `src`; two `<video>` elements exist, not more.
10. **Gates:** full `go test ./...`, new node synthetic scenarios for the standby state machine, Firefox live harness (`src/watch_ff_live_test.go` pattern) at 390×844 and 1280×800; then QA and Security read-only PASS lines before Tariq deploys.

### 2.5 Risks

| Risk | Why | Mitigation |
|---|---|---|
| iOS Safari / low-end Android decoder or autoplay limits on a second inline video | Standby is a second decoder; `play()` can be refused or the element evicted | Standby starts `muted`; on `play()` rejection or readyState never reaching 3 within 12 s, fall back to today's single-element swap. Verify on real iOS before calling it done. |
| Double audio or a click at the flip | Both elements audible for a frame | Standby muted until `playing`; active is `ended` (silent) before standby starts; unmute in the same frame as the opacity flip. |
| Delicate natural-end rule breaks | `handleEnded`'s seek guard depends on `pause`/`seeked` ordering (Firefox fires `pause` before `ended`) | Keep `ended` as the only natural trigger and keep the existing rule verbatim; only replace the `nav` target with `promote`. No timeupdate-based auto-advance. |
| Data cost of warming an episode the viewer never reaches | A full next episode is fetched at 10 % progress | That is already true today via the 2-byte fill trigger; the standby adds only HTML + readiness wait. Skip warm on `saveData`/2g. Future option: stop warm at `HAVE_FUTURE_DATA` rather than full buffer. |
| Cache churn under 20 GiB LRU (`blobstore.go`) | Warming next plus whole-drama cold upload can evict older blobs | Warm is at most one episode ahead per viewer; fills dedupe per id; note eviction counts in `/api/cache/stats`. |
| Warm fill starves a playback fill | Shared 4-slot semaphore | Reserved playback capacity in `beginFill` (§2.3). |
| Stale cached HTML | Cached page HTML carries old progress/rail | Short TTL, read only `src`/list markup, URL state from fresh data; progress is client-side. |
| Scrub preview, PiP, fullscreen | Second video element interacts with `requestPictureInPicture` / fullscreen (Firefox fix in `watch_firefox_test.go`) | Preview follows the active element only; PiP policy unchanged (controlslist, no disablepictureinpicture); re-run the Firefox rail/PiP proof. |
| Range/streaming change regresses seeking | 200-instead-of-206 on open ranges is legal (open range is satisfiable by 200 with full length) | Keep 206 for all bounded/suffix ranges; byte-equality and Range invariant tests (`range_test`/`media_cache_test.go`); verify seek, resume, `Range: bytes=X-`, `bytes=-N`, 416. |

---

## 3. Proposed improvements

Priority: P1 = core of the seamless loop, P2 = clear payoff / small cost, P3 = later or optional. Effort S/M/L. "Risk" is implementation risk.

| # | Item | Area | Why it matters (grounded) | Effort | Risk | Priority |
|---|---|---|---|---|---|---|
| 1 | Stream open-ended ranges from the growing fill in `serveFill`; stop `waitFor(end+1)` for `bytes=0-` / `bytes=X-` | Infrastructure | D2: cold next episode currently sends no bytes until the whole file is downloaded | S | Medium | P1 |
| 2 | Dual-video standby with frame-true flip; one shared `go(href)` path for natural end, manual jumps and `popstate` | Functionality | D1: `src` reset on the same element is the visible cut; there is no way to keep the last frame while the next decodes | L | Medium-High | P1 |
| 3 | Remove the fade-to-black, poster flash and "Moved to episode N" toast on natural advance | Design | D1/D4: `.watchvideo.fading` (180 ms opacity→0), mirrored cover poster and the 2.6 s Replay pill are a visible seam on every episode | S | Low | P1 |
| 4 | Chain the warm-up one episode ahead (start at 10 % or 15 s remaining, ready at `HAVE_FUTURE_DATA`, warm N+2 after flip, skip save-data/2g) | Functionality / Infrastructure | D3: warm only fires once at 15 %, nothing is ready before the next boundary | M | Medium | P1 |
| 5 | Continue watching points at the next unfinished episode; finished rows leave the shelf; `?t=` passes through `resumePositionMs` | Functionality | D5: shelf link lands on the finished episode at `duration − 0.25 s`, shows a full-time label, and immediately auto-advances | M | Low | P1 |
| 6 | Re-point `pvVideo.src` on every swap and set preview from the active element | Functionality | `app.js:1848`: scrub preview shows the previous episode's frames after an advance | S | Low | P2 |
| 7 | In-memory HTML cache for prefetched watch pages; `swap`/warm reuse it instead of refetching no-store HTML | Functionality / Infrastructure | D3: every swap pays a second `/watch/{next}` round trip and full server render | S | Low | P2 |
| 8 | Persist speed, mute, autoplay and rail state in `localStorage` | Design | `speedIdx`/`muted` are per-load; settings silently reset on reload | S | Low | P2 |
| 9 | "Autoplay next episode" toggle in the player/sheet (default on) | Design / Functionality | Auto-advance is unconditional today; a viewer who wants to stop at the end has to fight it | S | Low | P2 |
| 10 | Reserve playback fill slots so warm/probe fills cannot push a real media miss to uncached passthrough | Infrastructure | Shared 4-slot `sem` in `MediaCache`; warm-ups grow with dual-video | S | Medium | P2 |
| 11 | Start whole-drama tg-s3 upload after current playback fill commits (or ~20 s in), pause while a playback fill waits on upstream | Infrastructure | `media.go:161`: 116 episodes queued through 2 workers at the moment the viewer starts episode 1 | S | Low-Medium | P2 |
| 12 | Gap-aware Next and series repair: label missing episode numbers in the sheet/rail ("Episode N missing from TikTok") and offer a backfill retry, instead of silently jumping | Functionality | Recorded in `STATE.md` pass 3: series lists skip parts (e.g. Part 21) and can miss Part 1; a gap breaks the chain mid-drama | M | Medium | P2 |
| 13 | Completion state: mark a drama finished, remove it from Continue, and surface "Start Episode 1 of the next drama" | Functionality / Design | End-of-drama today is a static end card; the shelf keeps finished rows (D5) | M | Low | P2 |
| 14 | Scroll the current episode into view when the Episodes sheet opens on the watch page | Design | Sheet `openSheet` (`app.js:1898`) only sets text; with 116 episodes the current episode is off-screen (home rows already call `scrollIntoView`, `app.js:702`) | S | Low | P2 |
| 15 | Server-side next-episode warm when `handleWatchPage` renders a free `NextHref` | Infrastructure | Starts the hot fill before the browser parses the page; reaches viewers who open a watch page and wait | S | Medium | P3 |
| 16 | Keep two episodes warm where bandwidth allows (N+1 ready, N+2 filling) with a visible buffer hint on slow links | Infrastructure / Design | Keeps the loop going through a flaky minute without user-visible stalls | M | Medium | P3 |
| 17 | Cross-drama auto-roll after the finale: 10 s countdown on the end card → episode 1 of the first suggestion, with Cancel | New idea | Extends "constant loop" past the last episode; needs the autoplay-next setting and clear countdown | M | Low-Medium | P3 |
| 18 | Media Session metadata + next/previous track actions | New idea / Design | Lock-screen and headset Next/Prev keep the loop going without unlocking the phone | S | Low | P3 |
| 19 | End-card countdown ring ("Up next · Episode N in 5 s") replacing the post-flip toast | Design | Gives the loop a quiet visual rhythm without interrupting the picture | S | Low | P3 |

---

## 4. The first five

Do these in order; 1–5 are the P1 rows and together deliver the requested feel.

1. **Stream open-ended ranges from the growing fill (#1).** Every other improvement assumes a cold episode starts quickly; it is small, server-only, and testable with `curl -r 0-` against a cold id. Do it first so the client work is measured on a fast path.
2. **Dual-video standby with a frame-true flip (#2).** The actual "episode never cut off" fix: keep the last frame of N on screen until N+1's first frame is playing, then flip. It also has to become the single path for manual jumps and Back, so it is the largest piece and the one the node/Firefox harnesses must cover.
3. **Remove the fade-to-black, poster flash and "Moved to episode N" toast (#3).** Without this the dual-video flip still ends on black or a cover image and is followed by a pill saying it happened. Small, low-risk, and it finishes the visual work of #2.
4. **Chain the warm-up one episode ahead (#4).** #2 only feels instant when the standby is already at `HAVE_FUTURE_DATA` at `ended`; that needs the earlier trigger, the readiness threshold, the N+2 chain and the save-data skip.
5. **Fix Continue watching to point at the next unfinished episode (#5).** The loop has to be unbroken on the hub too: today the card after a finished episode opens that same episode at `duration − 0.25 s` and relies on an accidental quarter-second auto-advance. This closes the loop between sessions.

After these five: #6 (stale scrub preview) and #10 (fill slot reservation) are the cheapest follow-ups and should ride the same build if they fit.
