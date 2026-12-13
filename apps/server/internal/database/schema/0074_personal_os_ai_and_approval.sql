-- Migration 0074: Personal Social OS — Optional Gemini AI Provider, Usage/Cost Ledger, and Mandatory Human Approval Defaults
-- Follows 0072_workspace_publishing_pause.sql and 0073_workspace_platform_publishing_pause.sql
-- Preserves OpenPost workspace boundaries while enforcing personal-first defaults.

CREATE TABLE IF NOT EXISTS personal_os_workspace_policies (
    workspace_id                UUID PRIMARY KEY,
    human_approval_required     BOOLEAN NOT NULL DEFAULT TRUE,
    allow_synthetic_media       BOOLEAN NOT NULL DEFAULT FALSE,
    ai_provider                 TEXT NOT NULL DEFAULT 'gemini' CHECK (ai_provider IN ('gemini', 'openrouter', 'disabled')),
    ai_model                    TEXT NOT NULL DEFAULT 'gemini-2.5-flash',
    ai_deterministic_fallback   BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS personal_os_publication_approvals (
    publication_id              UUID PRIMARY KEY,
    workspace_id                UUID NOT NULL,
    approval_state              TEXT NOT NULL DEFAULT 'pending_approval'
                                CHECK (approval_state IN ('pending_approval', 'approved', 'rejected', 'skipped')),
    approved_by_user_id         UUID,
    approved_at                 TIMESTAMPTZ,
    decision_reason             TEXT,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_personal_os_approvals_workspace_state
    ON personal_os_publication_approvals (workspace_id, approval_state, created_at DESC);

CREATE TABLE IF NOT EXISTS personal_os_ai_usage_events (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id                UUID NOT NULL,
    publication_id              UUID,
    provider                    TEXT NOT NULL,
    model                       TEXT NOT NULL,
    execution_mode              TEXT NOT NULL CHECK (execution_mode IN ('live', 'deterministic_fallback')),
    prompt_tokens               INTEGER NOT NULL DEFAULT 0 CHECK (prompt_tokens >= 0),
    output_tokens               INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    estimated_cost_usd          NUMERIC(12, 6) NOT NULL DEFAULT 0,
    fallback_reason             TEXT,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_personal_os_ai_usage_workspace_created
    ON personal_os_ai_usage_events (workspace_id, created_at DESC);
