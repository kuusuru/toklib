# TokLib pure-drama pivot plan

Brief from the member, relayed by Soren, 20 Dec 2026. Phase 1 starts now; later phases wait on inputs.

## Product direction

TokLib becomes a pure drama app. The TikTok feed is a collector input, not a user surface.
Creator/account data stays in the admin backend only.

## Phases

| Phase | Scope | Input needed | State |
|---|---|---|---|
| 1 | Remove For You and the TikTok account surface from the user app; creator handles admin-only; tests + harness proof; ship through QA and Security, Tariq gates | none | **starting now** |
| 2 | Clerk auth for real users, per-user profiles, multi-profile architecture, full admin center | Clerk keys (requested by the member via Soren) | blocked |
| 3 | Merge the CodeCanyon drama app codebase plus Dramora and SnapReels feature sets (templates already in `templates/`) | member sends the CodeCanyon code | blocked |
| 4 | HQ classifier worker scans every pulled drama before it is added, not lazily | plan from Phase 3 data shapes | later |
| 5 | Eager Telegram cold-tier offload for popular dramas; scale under concurrent viewers | Tariq's infra plan | later |

## Phase 1 deliverable

The app with:
- no For You page in the user-facing app (`/for-you` route gone; the TikTok feed and its handles live only on the token-gated admin page);
- no visible TikTok account surface: no sign-in badge, no account panel, no logout, no "signed in" copy on user pages; login/QR/password endpoints move under `/admin/*` behind an admin gate;
- no creator name or `@handle` on any user-facing page (hub, drama, watch, discover, mylist, series, resolve); the admin view keeps them and the database is unchanged;
- the paid/locked guard and the unavailable panel unchanged;
- tests updated, hub and watch harness proof, full suite green;
- shipped as its own build through QA and Security; Tariq gates the deploy.

### Admin gate (Phase 1, replaced by Clerk in Phase 2)

- `TOKLIB_ADMIN_TOKEN` set: admin routes need the token (cookie set from `?token=` once, constant-time compare).
- Token unset: admin routes answer only on direct loopback (no `CF-Connecting-IP`/`X-Forwarded-For`), never through the tunnel.
- Anything else gets a plain 404.

## Acceptance for Phase 1

1. `curl /for-you` -> 404; no `/for-you` link in any served page or hub bundle.
2. No served user page contains `@handle`, `data-handle`, `Signed in`, `/login` or the account panel; `grep` proof over hub, drama, watch, discover, mylist, series, resolve.
3. `/login`, `/api/login/status`, `/api/login/password`, `/login/qr.png` -> 404; the same functions answer under `/admin/*` only with the gate.
4. Hub and watch live harnesses pass; full Go suite and node suites pass.
5. QA & Release Verifier functional PASS and Security Auditor PASS attached before Tariq's gate.

## NEON second-opinion additions (folded in 20 Dec 2026)

The Gemini web UI plan is saved at `NEON-PLAN-2026-12-20.md`. It is extra spec, not a replacement. Mapped onto the phases:

- **Phase 1 (done in `96596a3`):** For You removed; creator/account surfaces admin-only; `/api/home` carries no login or author fields; the collector session has no public trigger page.
- **Phase 2 (unblocked: Clerk keys in the vault):**
  - Clerk JWT middleware in Go: verify iss/aud/signature against a cached JWKS, map `sub` to `users.clerk_id`.
  - Tables `users(id, clerk_id, role, created_at)` and `profiles(id, user_id, name, avatar, is_kids, created_at)`; progress, watchlist and playback events scoped by `profile_id`; `X-Profile-Id` validated server-side against the signed-in user's profiles.
  - Public vs admin DTO split: no `creator_handle`, `creator_id`, `source_url`, `tiktok_item_id` or origin in public `/api/*`; only `/api/admin/*` returns them.
  - Admin role check for `/admin` and `/api/admin/*`; admin center skeleton (collector status, quarantine queue, users/profiles).
  - SQLite: WAL, `busy_timeout=5000` and a single writer connection are already on (`store.go`), kept as is.
- **Phase 3 (waits on CodeCanyon code):** Dramora/SnapReels parity list from NEON §Phase 4 (genres, trending, FTS5 search on title/synopsis/tags only, per-profile watchlist, ratings, up-next countdown, episode grid progress).
- **Phase 4:** pre-publish HQ gate: drama status `ingested -> scanning -> published | quarantined`, hub shows only published, ffprobe checks (vertical, >=720p, audio, bitrate floor), admin override. MP4 metadata scrub (`-map_metadata -1 -c copy`) at ingest.
- **Phase 5:** Telegram offload priority by `play_count_7d`, featured, episode order; local `telegram-bot-api --local`; viewers never fall back to a live TikTok URL. Tariq plans the infra side.

## Standing product rule (set 20 Dec 2026 by Mikaeel)

Viewers never log in to TikTok. They create TokLib accounts (Clerk) and watch dramas imported by the background TikTok worker. A paid/VIP model may later layer onto these Clerk accounts and profiles; payments are not built yet, and the user/profile model stays clean for it. No public surface names TikTok as a viewer login or viewing origin.
