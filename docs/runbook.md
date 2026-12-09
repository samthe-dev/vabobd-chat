# Runbook — vabobd chat backend (home server)

## Deploy (first time)

1. On the home server (Linux Mint), clone `samthe-dev/vabobd-chat`.
2. Copy `apps/backend/.env.example` to `.env` at the repo root and fill
   in: `DATABASE_URL` (Supabase, session-pooler URL — see
   `apps/backend/.env.example`),
   `REDIS_PASSWORD`, `JWT_SECRET`, `R2_*`, `BREVO_API_KEY`,
   `VAPID_PUBLIC_KEY` / `VAPID_PRIVATE_KEY`, `TUNNEL_TOKEN`.
3. Set up the named Cloudflare Tunnel once:
   `cloudflared tunnel create vabobd-chat`, route
   `chat-connection.vabobd.top` to `http://127.0.0.1:8567`, and put the
   token in `.env` as `TUNNEL_TOKEN` (or run cloudflared separately).
   Never use a quick/random tunnel.
4. `docker compose up -d --build`
5. Check: `curl http://127.0.0.1:8567/healthz` and
   `curl http://127.0.0.1:8567/readyz` (both should be 200).
6. Brevo: set up SPF, DKIM and DMARC for `vabobd.top` before launch
   and check the plan's daily send limit (§13).
7. R2: add a lifecycle rule deleting abandoned `staging/` objects
   after 24h (§8).

## Health / monitoring

- `GET /healthz` — liveness. `GET /readyz` — Postgres + Redis checks.
- Point an external uptime monitor at `https://chat-connection.vabobd.top/healthz`.
- Logs are structured JSON (`slog`); every request carries
  `X-Request-ID`. Message bodies, passwords, tokens, tickets and
  emails are never logged.

## Recovery (home server is a single point of failure)

- **Power / ISP outage**: the chat is down until the server is back.
  `restart: unless-stopped` brings the stack up automatically on boot.
  Verify with the health endpoints after any outage.
- **Container crash**: `docker compose ps`, `docker compose logs
  vabobd-chat-go`, then `docker compose up -d` (restart policy
  normally handles this).
- **Postgres (Supabase) down**: `/readyz` returns 503; the server refuses
  to serve. Supabase handles Postgres backups — check the plan's retention.
- **Redis down**: `/readyz` returns 503. Redis holds only expirable /
  reconstructible state (tickets, presence, rate limits, caches,
  idempotency keys); restart Redis and the service recovers. No Redis
  persistence is required.
- **R2 / Brevo down**: media uploads and email verification degrade
  (503 / log-only mailer); chat itself keeps working.
- **Rollback**: `git checkout <previous commit>` + `docker compose up -d --build`.
  Migrations are forward-only; never edit an applied migration.

## Secrets

Secrets live only in `.env` / environment — never in git, never in
logs, never in the repo. Rotate `JWT_SECRET` only with a maintenance
window (it invalidates all access tokens; refresh rotation re-issues).
