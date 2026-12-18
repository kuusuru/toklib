# tg-s3 outbound Cloudflare Tunnel on mesh - 17 Dec 2026

Gate: Tariq message `bd01f21d-1340-400b-b6a8-fd372e4caab8`, with Mikaeel's approval relayed via Soren ("Yes lets do it. Start the process from Telegram."). Operator: D&CM. Scope: outbound-only tunnel for the tg-s3 processor proxy. No Telegram bot created and nothing sent to Mikaeel.

## Result

- **Tunnel:** `toklib-tgs3`, id `038f2312-db0a-4b47-aec0-37bde8bdf059`, status healthy with 6 registered QUIC connections (JNB edge: jnb01/jnb04/jnb06).
- **Hostname:** `tgs3.kuu.co.za` CNAME -> `038f2312-db0a-4b47-aec0-37bde8bdf059.cfargotunnel.com`, proxied. Public check returns `HTTP/2 302` to `https://kuusan.cloudflareaccess.com/cdn-cgi/access/login/tgs3.kuu.co.za...`, so DNS -> tunnel -> Access is wired end to end.
- **cloudflared:** version `2026.12.2` (built 2026-12-17), amd64 .deb pinned from the official GitHub release, sha256 `a260a36f2ca67f64f71c8cdfda0e1c7a5c8bc32c6da0bb186f4a3e4481a11ac9` (20,152,010 B), installed on mesh (100.82.6.28).
- **Service:** `cloudflared.service` active, MainPID `2501012`, NRestarts 0, ExecMainStatus 0, active since 22:58:03 SAST. Ingress config validated OK.
- **Ingress:** only `tgs3.kuu.co.za -> http://127.0.0.1:8799` plus a 404 fallback. Credentials `/etc/cloudflared/038f2312-db0a-4b47-aec0-37bde8bdf059.json` root:root 0600; config `/etc/cloudflared/config.yml` root:root 0644.
- **Access:** new app `tg-s3 processor` id `24210121-30cc-424b-a964-5908cab8bb08` on `tgs3.kuu.co.za`, self-hosted, 24h session, one `Owner only` allow policy for mikaeelaus@gmail.com, mikaeelza@gmail.com, mikaeel@a11.co.za. The TokLib Access app was not touched.

## Credential capability check (read-only first)

- `CLOUDFLARE_API_TOKEN` (vault): active, but reads no resources: `/accounts` and `/zones` return empty, direct `kuu.co.za` zone read returns 9109 Unauthorized. No scope could be confirmed with it.
- `KUU_CO_ZA_CF_TOKEN` (vault, used for this work): can read the zone `kuu.co.za` (account `d0dd036b153d5a6fd75646c67a131d28`), DNS records, tunnels, Access apps and Workers scripts (empty list). DNS:Edit and Tunnel:Edit are proven by the record and tunnel created. Access:Edit is proven by the app and policy created.
- D1: read denied (authentication error), so D1:Edit is not available. Workers Scripts:Edit was not attempted (no Worker change was requested and existing Workers must not be modified). Account Settings:Read is only partially shown (account id/name via zone); R2 is the blocker below.
- **R2:** read denied with this token, so R2 status and buckets cannot be verified. Creating or enabling R2 would need R2:Edit and a paid R2 plan with a payment method. **Stopped there (money gate, Mikaeel decides). No R2 resource was created or changed.**

## Listeners before/after (mesh)

Before: `100.82.6.28:22` (and IPv6 tailnet 22), tailnet-only services on `tailscale0` 55301/49821.

After: the same, plus cloudflared's own metrics listener `127.0.0.1:20241` (loopback). No listener on any public interface (non-loopback, non-tailnet check: NONE). No firewall, sshd or Tailscale changes.

## What remains

- The processor relay is not running yet, so the tunnel has no live origin: after Access login a request would return 502 until the single-file HTTP relay listens on `127.0.0.1:8799`. Tariq will give the exact port; the ingress currently targets 8799.
- D1/R2/Workers edit capability is not available with the current tokens; any of that work needs a broader token (and R2 a paid plan, which is a money decision).
