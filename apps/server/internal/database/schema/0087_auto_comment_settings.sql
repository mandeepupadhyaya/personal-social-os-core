-- Migration 0087: Dedicated Auto-Comment Settings Table
-- Persists per-workspace Own Posts auto-reply preferences (toggle, 3 style
-- examples, AI adaptation, negative-comment skip) and Other Posts Autopilot
-- preferences (toggle, tier preview/cap, niche list, tone, daily safety cap)
-- in a typed, queryable PostgreSQL table instead of only a client JSON blob.

CREATE TABLE IF NOT EXISTS auto_comment_settings (
    workspace_id        TEXT PRIMARY KEY,
    user_id             TEXT NOT NULL,
    own_enabled         BOOLEAN NOT NULL DEFAULT FALSE,
    own_ai_adapt        BOOLEAN NOT NULL DEFAULT TRUE,
    own_ignore_negative BOOLEAN NOT NULL DEFAULT TRUE,
    own_examples        JSONB NOT NULL DEFAULT '["","",""]'::jsonb,
    other_autopilot     BOOLEAN NOT NULL DEFAULT FALSE,
    other_tier          TEXT NOT NULL DEFAULT 'beta',
    other_niches        JSONB NOT NULL DEFAULT '[]'::jsonb,
    niche               TEXT NOT NULL DEFAULT '',
    keywords            TEXT NOT NULL DEFAULT '',
    platform            TEXT NOT NULL DEFAULT 'li',
    tone                TEXT NOT NULL DEFAULT 'auto',
    daily_cap           INTEGER NOT NULL DEFAULT 10,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_auto_comment_settings_user
    ON auto_comment_settings (user_id);

CREATE INDEX IF NOT EXISTS idx_auto_comment_settings_own_enabled
    ON auto_comment_settings (own_enabled)
    WHERE own_enabled = TRUE;

CREATE INDEX IF NOT EXISTS idx_auto_comment_settings_other_autopilot
    ON auto_comment_settings (other_autopilot)
    WHERE other_autopilot = TRUE;
