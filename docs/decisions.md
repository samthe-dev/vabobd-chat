# Decisions (vabobd chat v1 backend)

Recorded per REQUIREMENTS.md §15: when a decision was needed, the stated
default was used and written down here instead of blocking.

## Locked in the requirements (not re-decided here)

- E2EE deliberately excluded from v1; no group chat, voice/video, edit,
  reactions, replies, search, calls, phone/OTP, contact sync, stories,
  mute/archive/pin, admin panel (reports stored only).
- Profile pictures: none in v1. Read receipts: always on.
- Frontend framework default: Next.js (to confirm with owner before
  scaffolding the full UI — the monorepo member is a minimal scaffold).

## Decisions taken during implementation

1. **Block + send semantics (§5).** The spec says both "either direction
   blocks ... sending" and "messages sent by the blocked user after the
   block are accepted from their point of view but never shown to the
   blocker". Implemented as:
   - Recipient blocked the sender → send is acked + persisted (sender
     sees "sent"), but never fanned out, pushed, or replayed to the
     blocker (replay hides the sender's messages sent after the block).
   - Sender blocked the recipient → send is rejected (the blocker
     should not be messaging someone they blocked).
   - Creating a new conversation while blocked in either direction
     returns 404 (does not reveal who blocked whom).
2. **Username case.** Input is lower-cased and validated against
   `^[a-z][a-z0-9_]{2,29}$` (so `Sijan_1` becomes `sijan_1`); stored
   lowercase, citext unique.
3. **Register response.** Register returns no tokens; the user logs in
   after verifying. Identical response for existing emails, plus a
   "someone tried to register" email to the owner.
4. **CSRF on cookie endpoints.** `refresh`/`logout` require
   `Origin: https://chat.vabobd.top` AND a non-empty `X-Requested-With`
   header.
5. **Media processing without govips.** The worker uses the libvips CLI
   (`vipsthumbnail`, installed in the Docker image) instead of cgo
   govips bindings, so `go test`/`go build` work anywhere while
   production output is still WebP (Q~80, 1600px + 320px thumb,
   metadata stripped). Where no libvips binary exists (local dev/tests)
   a stdlib fallback decodes pixels and re-encodes JPEG Q80 — metadata
   is still stripped by construction, but the format is JPEG, not WebP.
   This fallback is documented in `internal/media` and covered by tests.
6. **S3/R2 without the AWS SDK.** SigV4 presigning + signed requests
   are implemented in `internal/s3` (~250 lines) to avoid the large SDK
   dependency. Presigned PUT binds content-type; GET is 1h.
7. **Sync reply type.** The spec does not name the WebSocket reply to a
   `sync` request; it is `sync.result` with
   `{conversations, messages: {convID: [...]}}`.
8. **Presence broadcast.** Online/offline presence is pushed to the
   other member of each *accepted* conversation only when both users
   have `show_presence` on (reciprocal toggle, §7).
9. **Rate limiting.** Fixed-window Redis counters (INCR + expiry),
   failing open on Redis errors (availability over strict limiting).
   The limiter is keyed per §11 table.
10. **Refresh-token cookie domain.** `Domain=chat-connection.vabobd.top`
    is set only when `ENV=prod`; in dev the cookie has no Domain so
    localhost flows work.

## Known gaps / not measured (2026-12-05)

- **Load test not run.** Target ~500 concurrent connections, p95
  send-to-delivered < ~500ms (§12) — not measured; needs the home
  server + a load harness before launch.
- **No live Brevo / R2 / Neon credentials were available** in this
  environment, so the Brevo client, R2 presign/signing and Neon
  connectivity are code-reviewed and unit-tested (presign structure)
  but not exercised against the real services. Verify on first deploy.
- **Docker build / compose could not be validated on this VM:**
  the VM's Docker daemon cannot run containers (overlayfs mount
  fails) and `apt install libvips` is blocked by broken hatch-patched
  apt dependencies (`libpoppler`/`libheif`/`libzstd` version skew).
  The Dockerfile uses Debian bookworm (clean apt) and installs
  `libvips-tools`; CI runs `docker build` + `docker compose config`.
- **libvips path untested locally** for the same apt reason; the
  stdlib fallback path is what local media tests exercise. The vips
  CLI path is exercised in CI (libvips-tools installed there) only
  via the worker's error handling, not an end-to-end image run —
  verify with a real upload on first deploy.
- **Integration tests** run against local Postgres 16 + Redis 7 in
  this environment (see test report); the testcontainers path is
  implemented and used when `INTEGRATION=1` (CI uses service
  containers instead).
- **No recovery runbook test**: `docs/runbook.md` documents recovery;
  it has not been rehearsed on the home server.
