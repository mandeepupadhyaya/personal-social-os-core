-- Migration 0078: Personal Social OS — Templates, Hashtag Groups, Content Pillars, Draft-Only Topic Queues, Official Analytics & Opt-In Bounded Autopilot
-- Auto-loaded by apps/server/internal/database/migrate.go (//go:embed schema/*.sql)

CREATE TABLE IF NOT EXISTS personal_os_templates (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        UUID NOT NULL,
    name                TEXT NOT NULL,
    body                TEXT NOT NULL,
    required_variables  TEXT[] NOT NULL DEFAULT '{}',
    pillar_label        TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, name)
);

CREATE TABLE IF NOT EXISTS personal_os_hashtag_groups (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        UUID NOT NULL,
    platform            TEXT NOT NULL CHECK (platform IN ('instagram', 'facebook', 'threads', 'x', 'linkedin')),
    name                TEXT NOT NULL,
    tags                TEXT[] NOT NULL DEFAULT '{}',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, platform, name)
);

CREATE TABLE IF NOT EXISTS personal_os_topic_cadence_queue (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        UUID NOT NULL,
    pillar_label        TEXT NOT NULL,
    topic_prompt        TEXT NOT NULL,
    target_platforms    TEXT[] NOT NULL DEFAULT '{}',
    draft_only          BOOLEAN NOT NULL DEFAULT TRUE CHECK (draft_only = TRUE),
    status              TEXT NOT NULL DEFAULT 'draft_queued'
                        CHECK (status IN ('draft_queued', 'draft_created', 'skipped')),
    target_slot_at      TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS personal_os_official_analytics (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        UUID NOT NULL,
    publication_id      UUID NOT NULL,
    platform            TEXT NOT NULL CHECK (platform IN ('instagram', 'facebook', 'threads', 'x', 'linkedin')),
    external_post_id    TEXT NOT NULL,
    source              TEXT NOT NULL CHECK (source = 'official_api'),
    impressions         BIGINT NOT NULL DEFAULT 0 CHECK (impressions >= 0),
    likes               BIGINT NOT NULL DEFAULT 0 CHECK (likes >= 0),
    comments            BIGINT NOT NULL DEFAULT 0 CHECK (comments >= 0),
    shares              BIGINT NOT NULL DEFAULT 0 CHECK (shares >= 0),
    collected_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_personal_os_analytics_workspace_platform
    ON personal_os_official_analytics (workspace_id, platform, collected_at DESC);

CREATE TABLE IF NOT EXISTS personal_os_autopilot_policies (
    workspace_id        UUID NOT NULL,
    platform            TEXT NOT NULL CHECK (platform IN ('instagram', 'facebook', 'threads', 'x', 'linkedin')),
    enabled             BOOLEAN NOT NULL DEFAULT FALSE,
    allowed_categories  TEXT[] NOT NULL DEFAULT '{}',
    max_auto_per_day    INTEGER NOT NULL DEFAULT 1 CHECK (max_auto_per_day >= 0),
    max_auto_per_week   INTEGER NOT NULL DEFAULT 3 CHECK (max_auto_per_week >= 0),
    revoked_at          TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, platform)
);

CREATE TABLE IF NOT EXISTS personal_os_autopilot_audit_log (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        UUID NOT NULL,
    publication_id      UUID NOT NULL,
    platform            TEXT NOT NULL,
    category            TEXT NOT NULL,
    allowed             BOOLEAN NOT NULL,
    decision_reason     TEXT NOT NULL,
    decided_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_personal_os_autopilot_audit_workspace
    ON personal_os_autopilot_audit_log (workspace_id, decided_at DESC);
