-- Migration 0075: Personal Social OS — Immutable Original Media & Authentic-Media Preflight Tracking
-- Ensures original uploads are stored once (SHA-256 deduplicated), never silently replaced
-- with synthetic AI imagery, and verified before Instagram / multi-platform scheduling.

CREATE TABLE IF NOT EXISTS personal_os_original_media (
    media_id                    UUID PRIMARY KEY,
    workspace_id                UUID NOT NULL,
    content_sha256              TEXT NOT NULL,
    provenance                  TEXT NOT NULL DEFAULT 'user_original'
                                CHECK (provenance IN ('user_original', 'ai_generated', 'stock_media')),
    is_immutable                BOOLEAN NOT NULL DEFAULT TRUE,
    original_filename           TEXT NOT NULL,
    mime_type                   TEXT NOT NULL,
    byte_size                   BIGINT NOT NULL CHECK (byte_size >= 0),
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, content_sha256)
);

CREATE INDEX IF NOT EXISTS idx_personal_os_original_media_workspace_provenance
    ON personal_os_original_media (workspace_id, provenance);

CREATE TABLE IF NOT EXISTS personal_os_media_variant_refs (
    media_id                    UUID NOT NULL REFERENCES personal_os_original_media(media_id) ON DELETE RESTRICT,
    publication_id              UUID NOT NULL,
    destination_id              UUID NOT NULL,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (media_id, publication_id, destination_id)
);

CREATE TABLE IF NOT EXISTS personal_os_preflight_checks (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id                UUID NOT NULL,
    publication_id              UUID NOT NULL,
    platform                    TEXT NOT NULL CHECK (platform IN ('instagram', 'facebook', 'threads', 'x', 'linkedin')),
    passed                      BOOLEAN NOT NULL,
    recommend_skip              BOOLEAN NOT NULL DEFAULT FALSE,
    blocking_reasons            JSONB NOT NULL DEFAULT '[]'::jsonb,
    checked_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
