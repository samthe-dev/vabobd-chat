# vabobd chat

WhatsApp-style 1:1 messenger PWA (v1). Monorepo with a pnpm workspace.

| App | Stack | Description |
|---|---|---|
| `apps/web` | Next.js 14 (Vercel, `chat.vabobd.top`) | PWA frontend. Minimal scaffold for now; the full chat UI is the next step. |
| `apps/backend` | Go (home server via Cloudflare Tunnel, `chat-connection.vabobd.top`) | REST API + WebSocket realtime + media worker. **This is the implemented part.** |

Shared infra: Neon Postgres (Singapore, source of truth), Cloudflare R2
(images), Redis (internal only, realtime coordination), Brevo (email).

## Quick start

```bash
# Frontend
pnpm install
pnpm dev          # @vabobd/web on http://localhost:3000

# Backend (from repo root; needs .env — see apps/backend/.env.example)
docker compose up --build
```

## Docs

- Requirements (locked, source of truth): `~/workspace/user/files/REQUIREMENTS.md`
  (also summarised in `apps/backend/README.md`)
- Decisions, defaults and known gaps: `docs/decisions.md`
- Recovery runbook: `docs/runbook.md`
