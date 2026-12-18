# TokLib media edge-cache measurement - 18 Dec 2026

Asked by Tariq (message `f5e153ac-2ffe-475e-88bf-f911fcf9fe70`), retry of an earlier failed request. Read-only: no rule, DNS, tunnel or config change was made. Measured from the authenticated public site `https://toklib.kuu.co.za` with browser fetch (`cache: 'no-store'`) on episode `7716808931527511314` (`/s/v/7716808931527511314`). TTFB = time until response headers; total = headers plus full body.

Zone facts from Tariq (read-only): kuu.co.za has no Cache Rules (default ruleset, 0 rules), cache_level aggressive, edge_cache_ttl 7200, browser_cache_ttl 0; origin sends `Cache-Control: private, max-age=300` on `/s/v/{id}`.

## 1. Measurements

| Run | Status | cf-cache-status | Age | TTFB | Total | Bytes | Content-Range |
|---|---|---|---|---|---|---|---|
| Full GET 1 (no Range) | 200 | DYNAMIC | none | 699.5 ms | 7,487.5 ms | 6,919,271 | - |
| Full GET 2 | 200 | DYNAMIC | none | 496.9 ms | 4,890.4 ms | 6,919,271 | - |
| Range 0-1023, first | 206 | DYNAMIC | none | 497.5 ms | 498.0 ms | 1,024 | bytes 0-1023/6919271 |
| Range 0-1023, repeat | 206 | DYNAMIC | none | 495.3 ms | 496.0 ms | 1,024 | bytes 0-1023/6919271 |

- Every response is `DYNAMIC` with no `Age` header, so Cloudflare stored nothing at the edge, for the full object or for the range.
- Repeat TTFB does not drop: 495 ms for the repeat range vs 497 ms for the first, and 497 ms for the second full GET vs 700 ms for the first (network jitter, not caching).
- The ~0.5 s TTFB is edge-to-origin plus Access overhead; the origin's own media cache answers in ~0.1 ms once filled, so the edge is not saving the round trip.

## 2. Can 206 occupy the edge cache, can a rule cache `private`?

- **206 at the edge:** measured twice, both `DYNAMIC`, no `Age`. Cloudflare's documented behaviour is that partial (206) responses are not stored as cache objects; the edge stores full 200 objects and slices ranges from them. So a Range request cannot itself occupy the edge cache on Free.
- **`private` origin response:** today it is not cached (`DYNAMIC`). A Cache Rule can set "Cache eligibility: Eligible for cache" plus an Edge TTL override ("Ignore cache-control header and use this TTL"), which is the combination that would attempt to cache it. I did not create the rule (gated), so I cannot claim it works on Free: it is expected to work only for full 200 responses, and 206 stays uncached.
- **Rule JSON I would use (NOT created):**
```json
{
  "action": "set_cache_settings",
  "action_parameters": {
    "cache": true,
    "edge_ttl": { "mode": "override_origin", "default": 60 },
    "browser_ttl": { "mode": "respect_origin" }
  },
  "expression": "(http.host eq \"toklib.kuu.co.za\" and starts_with(http.request.uri.path, \"/s/v/\"))",
  "description": "TokLib media edge cache (TEST ONLY)",
  "enabled": true
}
```
Applied as the entrypoint rule of the `http_request_cache_settings` phase via `PUT /zones/{zone}/rulesets/phases/http_request_cache_settings/entrypoint`.
- **Purge / kill-switch plan if gated:**
  1. Disable the rule first (`enabled: false`, or remove it from the ruleset) so nothing new is cached.
  2. Purge by URL, not everything: `POST /zones/{zone}/purge_cache` with `{"files":["https://toklib.kuu.co.za/s/v/<id>"]}` for each media URL (purge-everything would also drop TokLib's static assets).
  3. Verify with a fresh request: `cf-cache-status` no longer `HIT` and no `Age` header.
  4. The vault `KUU_CO_ZA_CF_TOKEN` already supports cache purge on this zone, so the kill switch is executable.

## 3. Recommendation

**Drop edge caching for TokLib media.** Reasons:
- With no edge caching, repeat Range TTFB is 495 ms (vs 497 ms first): the edge gives no measurable benefit today, and the origin media cache already makes the server side ~0.1 ms.
- 206 responses, which is what the video player actually uses, are not cacheable at the edge, so a rule would only help clients that fetch whole files.
- `/s/v/` is Access-protected, entitled media marked `private`. Caching it at the shared edge risks one user's content being served to another, which is exactly why the origin marks it private. The safety risk outweighs a possible TTFB gain.
- If latency matters, the better lever is keeping the origin media cache (already live) and, if needed, tuning Access/edge proximity, not caching private video at the edge.
