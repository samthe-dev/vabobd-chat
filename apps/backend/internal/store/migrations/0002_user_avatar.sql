-- vabobd chat v1 — 0002 user avatar.
-- avatar_version is a millisecond timestamp used for cache busting and the
-- object key (avatar/<user_id>/<version>.<ext>); avatar_key points at the
-- processed WebP object in R2. Both NULL until the first upload.
ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_key text;
ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_version bigint;
