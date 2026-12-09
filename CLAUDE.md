# CLAUDE.md — Backend redeploy rules

## Redeploy rules

- Backend runs on the home server via `docker-compose.yml` (service:
  `vabobd-chat-go`, image: `ghcr.io/samthe-dev/vabobd-chat-backend:latest`).
- CI (`.github/workflows/ci.yml`, `docker-backend` job) builds and pushes the
  image to GHCR on every push to `main` — only after Go build/vet/test pass.
- Never redeploy with plain `docker compose up -d`: compose defaults to
  `pull_policy: missing`, so an already-pulled image is NOT refreshed.
- Always redeploy through `scripts/redeploy.sh`:
  - `./scripts/redeploy.sh pull` — pull fresh image from GHCR (default path).
  - `./scripts/redeploy.sh build` — build locally from `apps/backend`
    (when CI is not an option or you want to test an uncommitted change).
- The script recreates the container and waits up to 120s for the Docker
  healthcheck; if it exits with "did not become healthy", check
  `docker logs vabobd-chat-go` before retrying.
- Do not edit the GHCR image tag or remove the `build:` block in
  `docker-compose.yml` — both redeploy paths depend on it.
- Never bypass the healthcheck, restart with `--no-deps` on the redis
  service, or run the backend with privileged/root permissions (container
  runs as user `10001:10001` on purpose).
- Secrets come from `.env` at the repo root; never commit `.env` or bake
  secrets into the image.
