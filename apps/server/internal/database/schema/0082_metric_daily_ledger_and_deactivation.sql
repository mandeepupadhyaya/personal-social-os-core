-- Migration 0082: Decoupled 1-Year Daily Metric Ledger & Account Deactivation
-- Stores compact daily (0-30d), weekly (31-90d), and monthly (91-365d) metric snapshots
-- keyed by stable external platform/account/post IDs with NO foreign-key ON DELETE CASCADE,
-- so disconnecting a channel or deleting a post retains up to 1 year of history across reconnects.
-- Permanent account deletion (DELETE /auth/account / Meta Data Deletion Callback) explicitly
-- wipes both ledger tables in workspacedeletion.DeleteWorkspaceData().
-- All ID columns use TEXT to match workspaces.id, users.id, and social_accounts.id.

CREATE TABLE IF NOT EXISTS account_metric_ledger (
    workspace_id         TEXT NOT NULL,
    platform             TEXT NOT NULL,
    external_account_id  TEXT NOT NULL,
    day                  DATE NOT NULL,
    followers            BIGINT,
    visibility           BIGINT,
    reach                BIGINT,
    views                BIGINT,
    engagement           BIGINT,
    metrics_json         JSONB NOT NULL DEFAULT '{}'::jsonb,
    metric_metadata_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, platform, external_account_id, day)
);

CREATE INDEX IF NOT EXISTS idx_account_metric_ledger_ws_day
    ON account_metric_ledger (workspace_id, day DESC);

CREATE TABLE IF NOT EXISTS post_metric_ledger (
    workspace_id         TEXT NOT NULL,
    platform             TEXT NOT NULL,
    external_account_id  TEXT NOT NULL,
    external_post_id     TEXT NOT NULL,
    day                  DATE NOT NULL,
    published_at         TIMESTAMPTZ,
    label                TEXT NOT NULL DEFAULT '',
    external_url         TEXT NOT NULL DEFAULT '',
    likes                BIGINT,
    comments             BIGINT,
    shares               BIGINT,
    saves                BIGINT,
    clicks               BIGINT,
    views                BIGINT,
    reach                BIGINT,
    engagement           BIGINT,
    metrics_json         JSONB NOT NULL DEFAULT '{}'::jsonb,
    metric_metadata_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, platform, external_post_id, day)
);

CREATE INDEX IF NOT EXISTS idx_post_metric_ledger_ws_day
    ON post_metric_ledger (workspace_id, day DESC);

CREATE INDEX IF NOT EXISTS idx_post_metric_ledger_ws_pub
    ON post_metric_ledger (workspace_id, published_at DESC);

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS deactivated_at TIMESTAMPTZ;
