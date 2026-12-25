-- Migration 0085: Private Admin Triage Notes / Engineering Diary
-- Stores actionable follow-up notes created from user feedback ("Take a note")
-- or written freeform inside admin.html#notes.

CREATE TABLE IF NOT EXISTS admin_notes (
    id                 TEXT PRIMARY KEY,
    title              TEXT NOT NULL DEFAULT '',
    body               TEXT NOT NULL,
    tag                TEXT NOT NULL DEFAULT 'next_up',
    status             TEXT NOT NULL DEFAULT 'open',
    source_feedback_id TEXT,
    source_meta        TEXT NOT NULL DEFAULT '',
    created_by         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_admin_notes_status_created
    ON admin_notes (status, created_at DESC);
