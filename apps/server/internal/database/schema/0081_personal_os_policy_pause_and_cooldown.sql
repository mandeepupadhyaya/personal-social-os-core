-- Migration 0081: Personal Social OS — Persisted Workspace/Platform Pause Flags & Per-Platform Rate-Limit Cooldown
-- Extends personal_os_workspace_policies (0074) and personal_os_platform_cadence (0077)
-- so live publisher hooks honor persisted global pause, paused platforms, and active 429 cooldowns across restarts.

ALTER TABLE personal_os_workspace_policies
    ADD COLUMN IF NOT EXISTS workspace_paused BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS paused_platforms TEXT[] NOT NULL DEFAULT '{}';

ALTER TABLE personal_os_platform_cadence
    ADD COLUMN IF NOT EXISTS rate_limited_until TIMESTAMPTZ;
