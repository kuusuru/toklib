# TokLib edge-cache expansion proposal - 18 Dec 2026

Follow-up from Tariq (message `11ffba37-3e84-40c6-a607-08cbfd292567`). Nothing was changed: no zone setting, rule, purge or DNS edit. This is the proposal for Mikaeel's expanded ask (posters/video, new header scheme from Kael).

## 0. Current state (read-only)

- Zone `kuu.co.za` plan **Free Website** (`free`). Settings: `cache_level aggressive`, `edge_cache_ttl 7200`, `browser_cache_ttl 0`, `always_online off`, `development_mode off`.
- Cache Rules entrypoint (`http_request_cache_settings`, zone ruleset `329ff1f404474d708624e8b8b7ffa4d1`) already has **8 Stremio addon rules**: `_token_*` bypass, `/stremio/p/` 300s, `/stremio/manifest.json` 300s, `/stremio/stream/` respect origin, `/stremio/u/` bypass, `/play/` bypass, `/api/v1/` bypass, `/webhooks/` bypass. **Any change must append, never replace this list.**
- `/s/v/{id}`: `DYNAMIC`, no `Age`, TTFB ~0.5 s first and repeat (measured earlier, still valid).

## 1. Smart Tiered Cache

- **Availability/state: not exposed.** `GET /zones/{id}/cache_tiered_cache`, `/arp/tiered_caching` and `/tiered_cache` all return `10404 No route for that URI` on this zone; the Free plan shows no Tiered Cache setting. I could not confirm availability, so I make no claim that it is on or off.
- **What it would change if it existed:** an upper-tier edge data center fetches from origin once and shares the result with nearby lower-tier edges. It improves cache hit ratio and cuts origin fetches for a spread-out audience.
- **Proposal: do not enable.** Under the Free-only constraint and with a single ZA origin plus mostly ZA audience, the gain is small, and Tiered Cache is tied to Argo-style routing (a paid add-on) on most plans. No zone change.

## 2. Proposed Cache Rules (once Kael's headers are live)

Design rules:
- **Bypass rules first**, then positives, then a catch-all bypass last.
- Positives mostly **respect origin TTL**, so Kael's headers stay the source of truth: long TTL for posters, immutable for versioned assets, `s-maxage`+SWR for public HTML/API.
- **Precedence must be confirmed at apply time**: I assume first matching rule wins (Cloudflare evaluates Cache Rules in order). Before enabling, a canary check on `/mylist` must show `DYNAMIC`; if it does not, stop and fix the order.
- Media `/s/v/*` is cached only when the origin itself marks the response public. The paid guard must be server-side: paid/locked media must send `no-store` (or `private`) and must never reach the edge cache. A URL rule cannot tell paid from unpaid.

```json
[
  {"description":"TokLib bypass: login", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and starts_with(http.request.uri.path, \"/api/login\"))",
   "action_parameters":{"cache":false}},
  {"description":"TokLib bypass: cache stats/admin", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and starts_with(http.request.uri.path, \"/api/cache\"))",
   "action_parameters":{"cache":false}},
  {"description":"TokLib bypass: session and account pages", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and (starts_with(http.request.uri.path, \"/mylist\") or starts_with(http.request.uri.path, \"/account\") or starts_with(http.request.uri.path, \"/settings\") or starts_with(http.request.uri.path, \"/admin\") or starts_with(http.request.uri.path, \"/login\") or starts_with(http.request.uri.path, \"/logout\") or starts_with(http.request.uri.path, \"/api/progress\") or starts_with(http.request.uri.path, \"/api/bookmarks\")))",
   "action_parameters":{"cache":false}},
  {"description":"TokLib posters /s/d: 30d edge and browser", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and http.request.method eq \"GET\" and starts_with(http.request.uri.path, \"/s/d/\"))",
   "action_parameters":{"cache":true, "edge_ttl":{"mode":"override_origin","default":2592000}, "browser_ttl":{"mode":"override_origin","default":2592000}}},
  {"description":"TokLib versioned static: 1y immutable", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and http.request.method eq \"GET\" and starts_with(http.request.uri.path, \"/static/\"))",
   "action_parameters":{"cache":true, "edge_ttl":{"mode":"override_origin","default":31536000}, "browser_ttl":{"mode":"override_origin","default":31536000}}},
  {"description":"TokLib media /s/v: respect origin paid guard", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and http.request.method eq \"GET\" and starts_with(http.request.uri.path, \"/s/v/\"))",
   "action_parameters":{"cache":true, "edge_ttl":{"mode":"respect_origin"}, "browser_ttl":{"mode":"respect_origin"}}},
  {"description":"TokLib public HTML/API: s-maxage + SWR from origin", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\" and http.request.method eq \"GET\" and (http.request.uri.path eq \"/\" or starts_with(http.request.uri.path, \"/discover\") or starts_with(http.request.uri.path, \"/drama/\") or starts_with(http.request.uri.path, \"/for-you\") or http.request.uri.path eq \"/api/home\" or starts_with(http.request.uri.path, \"/api/catalog\")))",
   "action_parameters":{"cache":true, "edge_ttl":{"mode":"respect_origin"}, "browser_ttl":{"mode":"respect_origin"}, "serve_stale":{"disable_stale_while_updating":false}}},
  {"description":"TokLib catch-all bypass", "enabled":true, "action":"set_cache_settings",
   "expression":"(http.host eq \"toklib.kuu.co.za\")",
   "action_parameters":{"cache":false}}
]
```

Notes on the JSON:
- `/api/episodes/*` is deliberately not in the allowlist; add it only if Kael confirms it is identity-free.
- The catch-all is last on the first-match-wins assumption. If precedence is last-match-wins, the catch-all must be removed and the positives made mutually exclusive instead.
- `browser_ttl respect_origin` keeps HTML/API at the origin's `max-age` (currently 0), so the SW keeps serving the shell as today.
- Range (206) responses are not stored by the edge; only full 200 objects can be cached and sliced.

### Must NEVER be cached
- Anything that varies by session or Access identity: `/mylist`, account state, `/api/login*`, `/api/cache*`, `/api/progress`, `/api/bookmarks`, login/logout, admin/settings.
- Paid or locked media, at any layer. The origin paid guard must set `no-store`; the edge rule must never override it with an edge-TTL override.
- Responses with `Set-Cookie` (Cloudflare skips these by default; keep it that way).
- `Vary: Cookie` alone is NOT a protection, because Cloudflare only honours `Vary: Accept-Encoding`. Route scoping is the protection.

## 3. Purge on catalog sync and kill switch

Purge plan:
1. Trigger: the collector's catalog sync completion (server-side) writes the changed drama ids. A small cron (or the sync hook) then calls the purge API with only the changed URLs: `/s/d/{id}`, `/drama/{id}`, and, if public HTML/API are cached, `/`, `/api/home`, `/api/catalog*`.
2. Purge by URL on Free (no cache tags on Free). Batch up to 30 URLs per call. If the changed set is large (first sync or a big refresh), purge everything once at an off-peak time; it only clears cache, not origin data.
3. Verify: request each purged URL, expect `cf-cache-status` `MISS`/`EXPIRED` and no stale `Age`; request again, expect `HIT` with a fresh `Age`.

Kill switch (in order):
1. Disable the TokLib rules (PATCH the entrypoint with the TokLib rules `enabled:false`, preserving the 8 Stremio rules). This needs Cache Rules edit permission, which is not yet proven for the vault token.
2. Purge the TokLib URLs (`POST /zones/{id}/purge_cache` with `{"files":[...]}`); purge everything only as a last resort. The vault token has proven purge capability on this zone.
3. Verify `cf-cache-status` is not `HIT` and `Age` is absent on `/`, `/s/v/*`, `/s/d/*`, `/static/*`; confirm `/mylist` and `/api/login*` stay `DYNAMIC`.

## 4. Measurement after Kael's build (to run when Tariq says)

Per route (`/s/d/*`, `/s/v/*`, `/static/*`, `/`, `/api/home`): cold (`MISS`/`DYNAMIC`) and warm (`HIT`) TTFB, `cf-cache-status`, `Age`, bytes; then a HIT-ratio sample over repeated requests and a comparison with the earlier `/s/v` numbers (DYNAMIC, ~0.5 s TTFB, no gain). No zone change before that.
