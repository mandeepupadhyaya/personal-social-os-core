-- Migration 0077: Personal Social OS — Per-Platform Cadence Windows, Sandbox Mode & Secret-Safe Notification Preferences
-- Follows 0074-0076 in apps/server/internal/database/schema/

CREATE TABLE IF NOT EXISTS personal_os_platform_cadence (
    workspace_id            UUID NOT NULL,
    platform                TEXT NOT NULL CHECK (platform IN ('instagram', 'facebook', 'threads', 'x', 'linkedin')),
    enabled                 BOOLEAN NOT NULL DEFAULT TRUE,
    max_posts_per_week      INTEGER NOT NULL DEFAULT 3 CHECK (max_posts_per_week >= 0),
    min_hours_between_posts INTEGER NOT NULL DEFAULT 18 CHECK (min_hours_between_posts >= 0),
    allowed_weekdays        INTEGER[] NOT NULL DEFAULT '{1,2,3,4,5}', -- 0=Sun..6=Sat
    preferred_start_hour    INTEGER NOT NULL DEFAULT 9 CHECK (preferred_start_hour BETWEEN 0 AND 23),
    preferred_end_hour      INTEGER NOT NULL DEFAULT 21 CHECK (preferred_end_hour BETWEEN 0 AND 23),
    timezone                TEXT NOT NULL DEFAULT 'Asia/Kolkata',
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, platform)
);

CREATE TABLE IF NOT EXISTS personal_os_notification_prefs (
    workspace_id            UUID PRIMARY KEY,
    sandbox_mode            BOOLEAN NOT NULL DEFAULT TRUE,
    quiet_hours_enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    quiet_start_hour        INTEGER NOT NULL DEFAULT 22 CHECK (quiet_start_hour BETWEEN 0 AND 23),
    quiet_end_hour          INTEGER NOT NULL DEFAULT 8 CHECK (quiet_end_hour BETWEEN 0 AND 23),
    timezone                TEXT NOT NULL DEFAULT 'Asia/Kolkata',
    enabled_channels        TEXT[] NOT NULL DEFAULT '{"in_app"}',
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
