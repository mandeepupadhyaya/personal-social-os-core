-- Migration 0076: Personal Social OS — Destination-Level Partial-Success Delivery, Idempotency & Conservative Timeout Reconciliation
-- Complements OpenPost internal/queue, internal/idempotency, and internal/services/publishrecovery.

CREATE TABLE IF NOT EXISTS personal_os_destination_deliveries (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id                UUID NOT NULL,
    source_publication_id       UUID NOT NULL,
    destination_account_id      UUID NOT NULL,
    platform                    TEXT NOT NULL CHECK (platform IN ('instagram', 'facebook', 'threads', 'x', 'linkedin')),
    idempotency_key             TEXT NOT NULL UNIQUE,
    delivery_state              TEXT NOT NULL DEFAULT 'pending_approval'
                                CHECK (delivery_state IN (
                                    'pending_approval',
                                    'scheduled',
                                    'dispatching',
                                    'published',
                                    'failed_confirmed',
                                    'uncertain_timeout',
                                    'skipped'
                                )),
    attempt_count               INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    max_attempts                INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts >= 1),
    external_post_id            TEXT,
    last_error_code             TEXT,
    last_error_message          TEXT,
    reconciliation_required     BOOLEAN NOT NULL DEFAULT FALSE,
    next_retry_at               TIMESTAMPTZ,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_personal_os_deliveries_source
    ON personal_os_destination_deliveries (source_publication_id, delivery_state);

CREATE INDEX IF NOT EXISTS idx_personal_os_deliveries_retry_queue
    ON personal_os_destination_deliveries (workspace_id, delivery_state, next_retry_at)
    WHERE delivery_state IN ('scheduled', 'failed_confirmed');

CREATE INDEX IF NOT EXISTS idx_personal_os_deliveries_reconciliation
    ON personal_os_destination_deliveries (workspace_id, reconciliation_required)
    WHERE reconciliation_required = TRUE;
