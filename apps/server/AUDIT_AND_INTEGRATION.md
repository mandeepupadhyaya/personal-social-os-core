# Stage 2–4 Audit & Go Integration Guide (`mandeepupadhyaya-social-os-project-foundation`)

## 1. Branch Audit (`mandeepupadhyaya/personal-social-os-core` @ `mandeepupadhyaya-social-os-project-foundation`)
- **Module:** `github.com/openpost/backend` (Go `1.27.4`, Echo v4 + Huma v2, `pgx/v5` + `uptrace/bun` + `modernc.org/sqlite`).
- **Already Implemented on Branch:**
  - Workspace publishing pause (`internal/database/schema/0072_workspace_publishing_pause.sql`).
  - Per-platform publishing pause (`internal/database/schema/0073_workspace_platform_publishing_pause.sql`, `internal/services/platformpublishing`).
  - Durable queue & recovery foundation (`internal/queue`, `internal/idempotency`, `internal/services/publisher`, `internal/services/publishrecovery`).
  - AI scaffolding (`internal/ai/openrouter.go`, `internal/services/aiusage`, `internal/services/aiprompts`, `internal/services/postgeneration`).
- **Remaining Stage 2–4 Gaps Addressed by This Drop-In Bundle:**
  1. **Stage 2 — Optional Gemini AI Provider + Mandatory Human Approval (`0074`, `internal/ai/gemini.go`, `internal/services/personalos/approval.go`):**
     - `internal/ai/` only had OpenRouter (`openrouter.go`) and Fal images (`fal_images.go`). Added `gemini.go` reading `GEMINI_API_KEY` from env with model/token/USD cost tracking and deterministic fallback, plus `approval.go` locking `pending_approval` as the workspace default and composing with 0072/0073 pause flags.
  2. **Stage 3 — Immutable Original Media & Instagram Authentic-Media Preflight (`0075`, `internal/services/personalos/media_preflight.go`):**
     - Enforces SHA-256 original deduplication, `user_original` provenance, blocks `ai_generated` synthetic images for ordinary personal posts, blocks Instagram without authentic user media (`RecommendSkip: true`), and permits text-only X/Threads posts.
  3. **Stage 4 — Destination-Level Partial-Success, Idempotency & Conservative Timeout Reconciliation (`0076`, `internal/services/personalos/delivery_reconciliation.go`):**
     - Separates `failed_confirmed` (retryable with exponential backoff) from `uncertain_timeout` (never auto-retried; sets `ReconciliationRequired = true` until resolved via `ReconcileUncertainDelivery`) and aggregates sibling destinations into `all_published`, `partial_success`, `reconciliation_required`, `all_failed`, or `all_skipped`.

## 2. How to Apply & Verify on `mandeepupadhyaya-social-os-project-foundation`
Copy the `apps/` directory from this archive directly onto the root of `personal-social-os-core`, then run:

```bash
cd apps/server
go test -v ./internal/ai/... ./internal/services/personalos/...
```

## 3. Next Wiring Steps for Copilot (Preserving OpenPost Architecture)
1. **Wire `internal/ai/gemini.go`** into `internal/services/postgeneration` and persist `ai.UsageRecord` via `internal/services/aiusage` + migration `0074`.
2. **Wire `personalos.EnsureDispatchAllowed` and `personalos.RunMediaPreflight`** into `internal/services/publisher` and `internal/queue/worker.go` right alongside existing `platformpublishing` pause checks (0072/0073).
3. **Wire `personalos.RecordDispatchOutcome` and `personalos.PrepareSafeRetry`** into `internal/services/publishrecovery` so `uncertain_timeout` outcomes surface in `apps/web/src/routes/publications/+page.svelte` for manual reconciliation rather than auto-retrying.
