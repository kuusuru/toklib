# TokLib pivot + cache plan — 17 Dec 2026

## Decision
- Pivot to a TikTok drama application. Main `/` becomes a drama-first hub; existing feed moves to its own For You tab (`/for-you`).
- Template pick: **SnapReels** (React 19 / Tailwind / Radix web UI; native Android Kotlin Jetpack Compose source kept intact for later, no Android build). Dramora kept archived/reference only.
- Production stays Go + SQLite + existing signed-in Chromium collector on the same host and Cloudflare tunnel. Use SnapReels UI compiled to content-hashed static assets served by Go, mapped to Go APIs; do not run Next.js SSR, MongoDB, Firebase, payment/AI/coin/VIP/AdMob services on the VPS. Real TikTok data only; paid/locked media never streamed or cached; no invented titles/ratings/stats.

## Staged delivery (rough)
- M0 30 min: archive SnapReels base + Android tree intact + README/adaptation notes; strip inactive extras; map DramaNow preview sections.
- M1 ~3–4 h: first live drama-first home: real unpaid/unlocked catalog, featured hero, What's Hot ranked with real badges only, real categories/search, For You separate tab; keep `/discover`, `/drama/{id}`, `/watch/{id}`, `/mylist`, login state and watch swipe/scroll-next. Gate + deploy + public proof.
- M2 ~4–6 h: full SnapReels UI adaptation across Discover/Search/Category/For You/My List/Profile, mobile/PWA polish, tests, live proof.
- M3 ~4–5 h: hot local-disk LRU episode cache + Range/seek/single-flight/metrics; ~2–3 h extra for optional S3 BlobStore adapter + tests; can run parallel with M2.

## Cache numbers and design
- Host (control-plane): 171 GB free on `/`, 12 GB RAM (9.6 GB available), 2 vCPU; `/var/lib/toklib` 1.3 GB, `/opt/toklib` 307 MB.
- Observed episodes 6.9–37.8 MB, typical 15–38 MB. Local-disk cache cap default 20 GB (configurable; leaves >150 GB free) ≈ 525–1,300 episodes; at 20–30 MB average ≈ 6–9 full 116-episode dramas.
- Keyed by TikTok video id; paid/locked guard before lookup/fetch and never cached/served; single-flight downloads; atomic temp->final; Range 206/seek served from cache; first watch streams upstream and fills cache, repeat watch served from disk; record hit rate, first-watch vs repeat latency, bytes/evictions.
- Pluggable `BlobStore`: local disk first; optional S3-compatible (Cloudflare R2 free 10 GB/no egress, B2 free 10 GB, MinIO on own drive later) via config only; no new paid account or spend without Mikaeel's explicit approval.

## tg-s3 / relay host assessment (read-only)
- tg-s3 README: CF Worker + D1 S3 gateway; tiers CF CDN -> R2 (<=20 MB) -> Telegram; >20 MB needs optional VPS proxy + Local Bot API (~$4/mo paid) or gateway/Telegram chunk path; Telegram has no native HTTP Range, risk of flood-wait/ToS. Needs Telegram bot + Cloudflare Worker/D1/R2 credentials (new accounts; not created).
- zulu-guard (100.100.63.17): offline in Tailscale last seen 2d ago; tailnet :22 timed out; recorded public 129.151.173.219:22 refused. Ops record says key expired 13 Dec; no working access. 48 GB disk / 34 GB free from record, CPU/RAM unrecorded; public root SSH/no host firewall already on security backlog. Not usable now without Mikaeel Tailscale reauth/console action and approval.
- mesh (100.82.6.28): online over tailnet via DERP jnb 2 ms; SSH read-only with codex_key works. Ubuntu 24.04.2, 2 vCPU AMD EPYC 7J13, 952 MB RAM (715 MB available) + 2 GB swap, 48 GB disk / 38 GB free, Docker present with 0 containers, cloudflared absent. Outbound Telegram API HTTP 302 in 0.57 s; Cloudflare trace colo=JNB loc=ZA. Verdict: qualified free relay candidate for optional tg-s3 >20 MB test (38 GB transient disk ample; RAM tight so single-file/memory-capped; needs cloudflared install + CF tunnel/token approval, outbound-only no new ports; Oracle/free-tier egress allowance/ToS risk). No installs/firewall/ports/Tailscale/account changes made.
- Caching default: local-disk hot cache first; R2 optional; tg-s3 parked until Mikaeel supplies free credentials and it proves smooth (>20 MB Range, first-byte/seek latency, error/flood-wait rate).
