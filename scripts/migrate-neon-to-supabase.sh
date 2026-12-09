#!/usr/bin/env bash
# One-time data migration: Neon Postgres -> Supabase Postgres.
#
# Dumps everything in Neon's public schema (schema + data) and restores it
# into Supabase. After this, point the backend's DATABASE_URL at Supabase
# (see apps/backend/.env.example) — the backend's startup migrations are
# idempotent (IF NOT EXISTS), so a restored schema_migrations table is fine.
#
# Usage:
#   NEON_URL='postgres://...neon.tech/neondb?sslmode=require' \
#   SUPABASE_URL='postgres://postgres:<pw>@db.<ref>.supabase.co:5432/postgres?sslmode=require' \
#   ./scripts/migrate-neon-to-supabase.sh
#
# Notes:
# - Use the DIRECT Supabase URL (db.<ref>.supabase.co:5432) for the restore,
#   not the pooler — pg_restore's COPY/sessions behave badly through PgBouncer
#   in transaction mode.
# - Fresh database and no data to keep? Skip this script entirely: the
#   backend applies the embedded migrations on first boot.
# - Requires pg_dump, pg_restore and psql (postgres-client >= 15).
set -euo pipefail

: "${NEON_URL:?Set NEON_URL to the source Neon connection string}"
: "${SUPABASE_URL:?Set SUPABASE_URL to the direct Supabase connection string}"

for cmd in pg_dump pg_restore psql; do
  command -v "$cmd" >/dev/null || { echo "$cmd not found (install postgres-client)"; exit 1; }
done

DUMP_DIR="$(mktemp -d)"
trap 'rm -rf "$DUMP_DIR"' EXIT

echo "==> Dumping Neon (public schema, schema + data)..."
pg_dump "$NEON_URL" \
  --schema=public \
  --no-owner --no-privileges \
  --format=custom \
  --file="$DUMP_DIR/neon.dump"

echo "==> Restoring into Supabase..."
pg_restore \
  --no-owner --no-privileges \
  --clean --if-exists \
  --dbname="$SUPABASE_URL" \
  "$DUMP_DIR/neon.dump"

echo "==> Row counts (source vs target):"
printf '  %-22s %8s %8s\n' table neon supabase
for t in users conversations messages attachments push_subscriptions; do
  neon_count=$(psql "$NEON_URL" -tAc "SELECT count(*) FROM $t")
  supa_count=$(psql "$SUPABASE_URL" -tAc "SELECT count(*) FROM $t")
  printf '  %-22s %8s %8s\n' "$t" "$neon_count" "$supa_count"
done

echo "==> Done. Set DATABASE_URL in .env to the Supabase session-pooler URL and restart the backend."
