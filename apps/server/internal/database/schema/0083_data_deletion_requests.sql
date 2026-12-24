-- Migration 0083: User-Submitted Data Deletion Request Queue
-- Stores user-initiated requests for admin/developer (or future operator agent) review
-- prior to permanent account erasure, including whether the user wants a copy emailed first.
-- Intentionally omits ON DELETE CASCADE on user_id so a PII-redacted fulfillment receipt
-- survives permanent account deletion (user_id cleared, email replaced with SHA-256 prefix).

CREATE TABLE IF NOT EXISTS data_deletion_requests (
    id              TEXT PRIMARY KEY,
    user_id         TEXT,
    email           TEXT NOT NULL,
    want_copy       BOOLEAN NOT NULL DEFAULT FALSE,
    note            TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending',
    copy_sent_at    TIMESTAMPTZ,
    resolved_by     TEXT,
    resolution_note TEXT NOT NULL DEFAULT '',
    resolved_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_data_deletion_requests_status
    ON data_deletion_requests (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_data_deletion_requests_email
    ON data_deletion_requests (LOWER(email));
