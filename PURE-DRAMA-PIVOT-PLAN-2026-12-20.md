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
