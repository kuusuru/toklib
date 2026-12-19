# Phase 3 plan: Dramora and SnapReels parity

Date: 20 Dec 2026. Owner: Kael. Status: plan, first increment not yet built.

## Sources

| Template | On disk | Stack | Role |
|---|---|---|---|
| Dramora | `templates/dramora/dramora-source.zip` (792 entries, some LZMA; extract with Python `zipfile`) | Node/Express + MongoDB, React admin, Flutter app | Reference for drama/episode data shapes, profile selection, watchlist, reviews, player |
| SnapReels | `templates/snapreels/` (web + android extracted) | Next.js 15 / React 19 / Tailwind / Radix, Firebase, Kotlin Compose app | Reference for admin center sections, hub UI patterns, PWA install, category pages |

Ground rule: TokLib stays the Go + SQLite product with the React hub in `ui/`. We port features and UI patterns that fit, never the template's runtime, payments, ads or demo data.

## What we take from Dramora

1. **Drama detail shape**: synopsis, genres, cast, release year, age rating, status (ongoing/completed), total views and likes. We map what our TikTok data actually has (title, description, themes, views, episode count) and show only real fields.
2. **Episode access model**: free-episode count plus sequential unlock. Our paid/locked guard stays; the pattern gives us the "next locked episode" hint and a clean locked card in the episode grid.
3. **Profile selection screen**: becomes the PWA profile picker in the Phase 2 remainder.
4. **Watchlist page and toggle**: matches our per-profile mylist; we take the empty state and card layout.
5. **Review and rating model**: one rating per user per title, short review text, admin moderation. We make it per profile.
6. **Admin dashboard sections**: dramas, episodes, users, reviews, settings. We take the section layout, not the payment/plan screens.
7. **Player extras**: up-next overlay, autoplay toggle, next-episode button. We already have continuous playback; the countdown is the new piece.

Not taken: Mongo/Mongoose, subscription/plans/coins/VIP, offline payments, actor profile pages (we have no public creator surface), WhatsApp widget, reCAPTCHA, upload routes.

## What we take from SnapReels

1. **Admin settings structure**: general, auth, security, storage, backup, performance, SEO, translations, notifications, mailbox, reports, comments. We build only sections we can back with real settings: security, storage, backup, performance, plus the Phase 4 quarantine and Phase 5 offload queues.
2. **Category pages** (`[lang]/category/[slug]`): genre browse pages fed from real drama themes.
3. **Series list and detail with episodes admin**: shape for our admin drama/episode view.
4. **Hub UI patterns**: hero section, continue-watching rail, search dialog, skeletons, PWA install prompt, series cards. We take patterns already proven in the M1 hub and add the missing ones.
5. **Comments and reports**: input for the ratings/reviews moderation queue.
6. **Android Compose screens**: reference only for the PWA. No Android build.

Not taken: Next.js SSR, Firebase, MongoDB, OneSignal, analytics tracker, language switcher/translations runtime, payment and ads admin pages, blocked-user screen, install wizard backend.

## Build increments

| # | Increment | Source | Proof |
|---|---|---|---|
| P2.9 | Fix the Security Medium note on `b601934`: profile 0 history is readable anonymously. Built: anonymous requests carry no data profile, so profile-scoped reads are empty and writes are refused; legacy rows stay hidden from signed-in users too. Also closed the no-exp and empty-iss verifier lows. | Security report | `TestAnonymousGetsNoProfileData` + full suite |
| P3.1 | Genres and collections: derive genre tags from drama themes, genre rails on the hub, `/genre/{slug}` page, admin edit/merge | Dramora genre routes, SnapReels category pages | Page tests + hub harness |
| P3.2 | Trending: rail and page ranked by play counts (7 day) with TikTok views as the fallback, never fabricated | SnapReels home rails | Ranking unit test with fixed data |
| P3.3 | FTS5 search on title, synopsis and tags only (creator and handle never indexed), search dialog in the hub | SnapReels search dialog | FTS test proving handle/caption never matches |
| P3.4 | Ratings and short reviews per profile, one per profile per drama, admin moderation queue | Dramora Review, SnapReels comments/reports | Handler tests + admin page |
| P3.5 | Up-next countdown and episode grid progress in the watch player (auto-next with cancel) | Dramora player | Watch harness test |
| P3.6 | Admin center completion: reviews queue, quarantine queue (Phase 4), offload queue (Phase 5), playback failures, storage/backup/security panels | SnapReels admin settings, Dramora admin | Page + handler tests |
| P3.7 | Hub polish: skeletons, install prompt, continue-watching rail | SnapReels components | Hub harness |

Order: P2.9 before any deploy of the Phase 2 line. P3.1 to P3.5 in that order; P3.6 grows with Phases 4 and 5.

## Gate

Each increment is its own build candidate: full Go suite, hub and watch harness where the UI changes, then QA & Release Verifier and Security Auditor PASS before Tariq gates a deploy. No increment touches the collector session, env, DB contents on pulse or the payment/locked guard.
