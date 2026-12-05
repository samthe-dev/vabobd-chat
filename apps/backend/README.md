# vabobd chat — backend (Go)

WhatsApp-style 1:1 messenger backend: REST API + WebSocket realtime,
media pipeline (Cloudflare R2 + libvips), Web Push. Implements
`~/workspace/user/files/REQUIREMENTS.md` v1, slices 0–12.

## Layout

```
cmd/server/          entrypoint: wiring, graceful shutdown
internal/config/     env config
internal/store/      Postgres layer + forward-only SQL migrations
internal/auth/       Argon2id, JWT access tokens, username rules
internal/chat/       send / sync-replay / receipts / delete rules
internal/ws/         ticket auth, hub (Redis pub/sub fan-out), handler
internal/httpapi/    REST routes + middleware (CORS, auth, rate limits)
internal/media/      image validation + libvips processing + worker pool
internal/s3/         SigV4 presign + signed R2 requests (no AWS SDK)
internal/push/       Web Push (VAPID), async queue, no message text
internal/ratelimit/  Redis fixed-window limiter (+ memory fallback)
internal/mailer/     Brevo client; log-only stub when no API key
internal/integration/ end-to-end tests (real Postgres + Redis)
```

## Run locally

```bash
cp .env.example .env   # fill in DATABASE_URL, JWT_SECRET, REDIS_PASSWORD
# from the repo root:
docker compose up --build
# or without docker (needs Go 1.23+, Postgres, Redis):
go run ./cmd/server
```

Health: `GET /healthz`, readiness: `GET /readyz` (checks Postgres + Redis).

## Tests

```bash
go test ./...            # unit tests (no infra needed)
# integration (real Postgres + Redis):
TEST_DATABASE_URL=postgres://vabobd:vabobd@127.0.0.1:5432/vabobd_test?sslmode=disable \
TEST_REDIS_ADDR=127.0.0.1:8568 TEST_REDIS_PASSWORD=testpass \
go test ./internal/integration/ -v
# or in CI: INTEGRATION=1 go test ./internal/integration/ -v   (testcontainers)
```

## API surface (all under `/v1`, Bearer access token unless noted)

- Auth: `POST /v1/auth/register|login|refresh|logout|verify-email|request-password-reset|reset-password|resend-verification`
- Me: `GET|PATCH /v1/me`, `POST /v1/me/username`, `GET /v1/users/search?username=`
- `POST /v1/ws-ticket`
- Conversations: `GET|POST /v1/conversations`, `POST /v1/conversations/{id}/accept|decline`,
  `GET|POST /v1/conversations/{id}/messages`
- `POST|GET /v1/blocks`, `POST /v1/reports`
- Media: `POST /v1/attachments`, `POST /v1/attachments/{id}/complete`, `GET /v1/attachments/{id}/url`
- Push: `POST|DELETE /v1/push/subscriptions[/...]`
- WebSocket: `GET /ws?ticket=...` (Origin must be `https://chat.vabobd.top`)

See `docs/decisions.md` at the repo root for recorded decisions and gaps.
