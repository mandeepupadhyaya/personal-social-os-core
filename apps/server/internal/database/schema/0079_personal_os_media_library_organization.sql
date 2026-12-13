-- Migration 0079: Personal Social OS — Reusable Media Library Organization & Notification Severity
-- Auto-loaded by apps/server/internal/database/migrate.go (//go:embed schema/*.sql)

CREATE TABLE IF NOT EXISTS personal_os_media_library_items (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        UUID NOT NULL,
    media_id            UUID NOT NULL,
    content_sha256      TEXT NOT NULL CHECK (char_length(content_sha256) = 64),
    provenance          TEXT NOT NULL CHECK (provenance IN ('user_original', 'ai_generated', 'stock_media')),
    is_immutable        BOOLEAN NOT NULL DEFAULT TRUE CHECK (is_immutable = TRUE),
    original_filename   TEXT NOT NULL,
    mime_type           TEXT NOT NULL,
    byte_size           BIGINT NOT NULL DEFAULT 0 CHECK (byte_size >= 0),
    tags                TEXT[] NOT NULL DEFAULT '{}',
    collection_name     TEXT NOT NULL DEFAULT '',
    is_favorite         BOOLEAN NOT NULL DEFAULT FALSE,
    source_attribution  TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, content_sha256)
);

CREATE INDEX IF NOT EXISTS idx_personal_os_media_library_workspace_collection
    ON personal_os_media_library_items (workspace_id, collection_name, is_favorite DESC, updated_at DESC);

ALTER TABLE personal_os_notification_prefs
    ADD COLUMN IF NOT EXISTS min_severity TEXT NOT NULL DEFAULT 'warning'
    CHECK (min_severity IN ('info', 'warning', 'urgent'));
