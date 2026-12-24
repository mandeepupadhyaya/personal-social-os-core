-- Migration 0084: User Feedback & Bug Report Inbox
-- Persists in-app feedback submitted via POST /api/v1/personal-os/feedback
-- so administrators can triage new/resolved items in admin.html.

CREATE TABLE IF NOT EXISTS user_feedback (
    id          TEXT PRIMARY KEY,
    user_id     TEXT,
    user_email  TEXT NOT NULL DEFAULT '',
    user_name   TEXT NOT NULL DEFAULT '',
    category    TEXT NOT NULL DEFAULT 'bug',
    page        TEXT NOT NULL DEFAULT 'workspace',
    message     TEXT NOT NULL,
    user_agent  TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'new',
    resolved_by TEXT,
    resolved_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_feedback_status_created
    ON user_feedback (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_user_feedback_created
    ON user_feedback (created_at DESC);
