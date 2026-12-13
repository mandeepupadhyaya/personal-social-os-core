-- Migration 0080: Personal Social OS — Durable HTTP Idempotency-Key Persistence
-- Auto-loaded by apps/server/internal/database/migrate.go (//go:embed schema/*.sql)

CREATE TABLE IF NOT EXISTS personal_os_http_idempotency (
    scope           TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_hash    TEXT NOT NULL,
    response_json   JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_personal_os_http_idempotency_created_at
    ON personal_os_http_idempotency (created_at DESC);
