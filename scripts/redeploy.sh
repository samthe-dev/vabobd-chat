#!/usr/bin/env bash
# vabobd chat backend redeploy — two modes:
#   scripts/redeploy.sh        (default: pull fresh image from GHCR)
#   scripts/redeploy.sh pull   (same as default)
#   scripts/redeploy.sh build  (build image locally from apps/backend)
#
# Both modes recreate the vabobd-chat-go container from the repo-root
# docker-compose.yml. Docker itself must be present; this script only talks
# to Docker. See docs/runbook.md.

set -euo pipefail

MODE="${1:-pull}"

case "$MODE" in
  pull)
    echo "==> Pulling ghcr.io/samthe-dev/vabobd-chat-backend:latest"
    docker compose pull vabobd-chat-go
    ;;
  build)
    echo "==> Building backend image locally (apps/backend)"
    docker compose build vabobd-chat-go
    ;;
  *)
    echo "usage: $0 [pull|build]" >&2
    exit 1
    ;;
esac

echo "==> Recreating vabobd-chat-go"
docker compose up -d vabobd-chat-go

echo "==> Waiting for healthcheck to pass"
deadline=$((SECONDS + 120))
until [ "$(docker inspect -f '{{.State.Health.Status}}' vabobd-chat-go 2>/dev/null)" = "healthy" ]; do
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "!! container did not become healthy in 120s — check: docker logs vabobd-chat-go" >&2
    docker ps --filter name=vabobd-chat-go --format '{{.Status}}'
    exit 1
  fi
  sleep 3
done

echo "==> Redeploy complete. Running image: $(docker inspect -f '{{.Image}}' vabobd-chat-go | cut -c8-19)"
