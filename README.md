# vabobd chat

WhatsApp-style 1:1 messenger PWA (v1). Monorepo with a pnpm workspace.

| App | Stack | Description |
|---|---|---|
| `apps/web` | Next.js 14 (Vercel, `chat.vabobd.top`) | PWA frontend. Minimal scaffold for now; the full chat UI is the next step. |
| `apps/backend` | Go (home server via Cloudflare Tunnel, `chat-connection.vabobd.top`) | REST API + WebSocket realtime + media worker. **This is the implemented part.** |

Shared infra: Supabase Postgres (source of truth), Cloudflare R2
(images), Redis (internal only, realtime coordination), Brevo (email).

## Quick start

```bash
# Frontend
pnpm install
pnpm dev          # @vabobd/web on http://localhost:3000

# Backend (from repo root; needs .env — see apps/backend/.env.example)
docker compose up --build
```

## Redeploy (backend)

Backend image is built and pushed to GHCR (`ghcr.io/samthe-dev/vabobd-chat-backend:latest`)
by CI on every push to `main`. On the home server, two redeploy paths:

```bash
# Pull the fresh image from GHCR (default path)
./scripts/redeploy.sh pull

# Build locally from apps/backend (no CI dependency)
./scripts/redeploy.sh build
```

Both recreate the `vabobd-chat-go` container and wait for its healthcheck.
Plain `docker compose up -d` does **not** pull a newer image (default
`pull_policy: missing`), so use the script — or `docker compose pull` first.

## Docs

- Requirements (locked, source of truth): `~/workspace/user/files/REQUIREMENTS.md`
  (also summarised in `apps/backend/README.md`)
- Decisions, defaults and known gaps: `docs/decisions.md`
- Recovery runbook: `docs/runbook.md`
