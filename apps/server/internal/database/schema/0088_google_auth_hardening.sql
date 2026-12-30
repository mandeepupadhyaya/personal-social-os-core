-- Migration 0088: Google OAuth subject binding & legacy password hardening
-- Adds google_sub (nullable, unique when non-empty) so verified Google sign-ins
-- bind permanently to Google's immutable account ID rather than mutable email.
-- Existing users seamlessly migrate on their next verified Google sign-in:
-- google_sub is bound, sign_in_method is set to 'Google', and legacy password_hash
-- is cleared while preserving user.id, workspaces, OAuth grants, and admin flags.
--
-- Rollback compatibility:
--   * Strictly additive schema change (nullable column + partial unique index).
--   * OpenPost's migrator rejects unknown schema_versions entries on older binaries;
--     therefore, any post-0088 rollback MUST be a forward-compatible release that
--     retains this migration file and keeps verified Google sign-in active (because
--     migrated users have password_hash cleared to ''). Do NOT delete rows from
--     schema_versions as a routine rollback procedure.

SET LOCAL lock_timeout = '5s';

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS google_sub TEXT;

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_google_sub
    ON users (google_sub)
    WHERE google_sub IS NOT NULL AND google_sub <> '';
