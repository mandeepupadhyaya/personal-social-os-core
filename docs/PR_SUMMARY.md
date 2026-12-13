# Personal Social OS — Stages 0–5 on OpenPost (`mandeepupadhyaya-social-os-project-foundation`)

## Architecture Compliance
- **Native OpenPost Stack Preserved**: Go (`apps/server`, Echo v4 + Huma v2 + PostgreSQL/`pgx`), SvelteKit 5 (`apps/web`), and Go/Cobra CLI (`apps/cli`) — **zero separate Node scheduler**.
- **Personal-First Guardrails**:
  - Mandatory human approval/rejection by default (`pending_approval`) with fail-closed `resolveCallerKind` (`agent_mcp`, `mcp_agent`, `cli`, and unknown non-empty callers receive `403 Forbidden`).
  - Pluggable text-only AI provider (`internal/ai/gemini.go` default + `internal/ai/openai_compat.go` for local Ollama/OpenAI-compatible/disabled modes via `PERSONAL_OS_AI_PROVIDER`) with strict API key redaction, usage/cost ledger recording, and shared deterministic fallback.
  - Immutable original media uploads (SHA-256 deduplicated) with strict Instagram authentic-media preflight (`allow_synthetic_media = FALSE` default).
  - Per-destination partial-success isolation, explicit HTTP 429 `Retry-After` per-platform cooldown deferral (`ParseRetryAfterHeader`, `PrepareSafeRetryAt`, `EvaluateCadenceSlotWithCooldown`), HTTP `Idempotency-Key` replay (`200`) and payload-mismatch protection (`409 Conflict`), conservative `uncertain_timeout` background-worker recovery (`recoverStaleJobs` -> `ReconcileStaleJobIDsWithPersonalOS`), and retry-only-confirmed-failures.
  - Opt-in bounded autopilot strictly off by default (`enabled = FALSE`), requiring explicit positive daily/weekly caps, instant per-platform or workspace-wide revocation, and immutable `personal_os_autopilot_audit_log`.
  - Official-API-only analytics ingestion (`source = 'official_api'`), zero-network sandbox dry-runs, and AGPL-3.0 provenance (`THIRD_PARTY_NOTICES_ADDENDUM.md`).

## ROADMAP Stage 0–5 Checklist
- [x] **Stage 0**: Fork capability & 5-provider audit (`docs/FORK_AUDIT_AGAINST_REFERENCE_PLAN.md`, `apps/server/PROVIDER_AUDIT_STAGE0_1.md`)
- [x] **Stage 1**: Upstream baseline hygiene (`scripts/check_upstream_baseline.sh`), AGPL-3.0 notice (`THIRD_PARTY_NOTICES_ADDENDUM.md`), app-review checklist (`docs/PROVIDER_APP_REVIEW_CHECKLIST.md`), and safe `.env.example` defaults (`patches/09-env-example.patch`)
- [x] **Stage 2**: Pluggable text-only AI providers (`internal/ai/gemini.go` default + `internal/ai/openai_compat.go` for Ollama/OpenAI-compatible/disabled via `PERSONAL_OS_AI_PROVIDER`), shared deterministic fallback, OpenPost `EditorCallMetadata` bridge (`ai_usage_bridge.go`), usage ledger & mandatory human approval/rejection (`0074`)
- [x] **Stage 3**: Immutable SHA-256 original media, reusable Media Library organization, and strict Instagram authentic-media preflight (`0075`, `0079`)
- [x] **Stage 4**: Destination delivery reconciliation, per-platform HTTP 429 `Retry-After` cooldown & partial-success isolation, `Idempotency-Key` replay/409, conservative `uncertain_timeout` recovery in publisher/recovery/queue worker, per-platform cadence rules, secret-redacted notifications, and zero-network sandbox dry-run (`0076`, `0077`)
- [x] **Stage 5**: Strict reusable templates, hashtag groups, draft-only content pillar queues, official-API analytics & deterministic recommendations, human-only bounded autopilot + audit log + instant revocation (`0078`), auto-hydrated `/personal-os` SvelteKit workspace, live composer guardrail panel props (`compose-text-post.svelte`), GitHub Pages preview (`pages-demo/personal-os.html`), and `postgres:17` CI workflow (`.github/workflows/personal-os-verify.yml`)

## API, MCP & CLI Inventory
- **Database Migrations & Repository**: `0074`–`0081` in `apps/server/internal/database/schema/` and 35 `Repository` methods verified across all 10 real PostgreSQL 17 `-race` integration suites (including `WebhookNotificationChannel` secret-redacted alert dispatch and worker stale-lease recovery).
- **HTTP API / OpenAPI 3.1.0**: **37 operations across 29 paths** under `/api/v1/personal-os/*` (merged into `apps/web/openapi.json` and `packages/api-contract/src/personal-os.schema.d.ts`), with `x-openpost-automation: { access: "human_only", exposure: "disabled" }` on `/posts/{id}/approve`, `/posts/{id}/reject`, `/deliveries/{id}/reconcile`, `/autopilot/grants`, and `POST /policy`.
- **Server-Side MCP Tools (10)**: `personal_os.preflight`, `inspect_status`, `submit_draft`, `evaluate_cadence`, `retry_confirmed_failure`, `list_approvals`, `list_deliveries`, `list_media_assets`, `official_recommendations`, `sandbox_dry_run` (explicitly blocking `approve`, `post_reject`, `reconcile`, and `autopilot_grant` with `-32602`).
- **Go/Cobra CLI (`openpost personal-os ...`, 29 subcommands)**: `usage`, `preflight`, `cadence-evaluate`, `cadence-list`, `cadence-set`, `provider-health`, `approvals-list`, `post-reject`, `deliveries-list`, `templates-create`, `template-render`, `hashtags-create`, `pillars-create`, `slot-skip`, `media-register`, `media-list`, `media-organize`, `notify-test`, `analytics-ingest`, `analytics-metrics`, `recommendations`, `ai-variants`, `autopilot-grant`, `autopilot-audit`, `sandbox-dry-run`, `retry-confirmed`, `revoke-autopilot`, `policy-get`, `policy-set`.
- **Integration Patches & Wiring**: 9 idempotent `.patch` files (`patches/01`–`09`) + 4 idempotent Node wiring scripts (`merge_contracts.mjs`, `apply_worker_wiring.mjs`, `apply_ci_and_pages_wiring.mjs`, `apply_composer_props_wiring.mjs`).

## Verification Commands
```bash
# 1. Stage 1 upstream baseline, AGPL-3.0 provenance & secret hygiene check
bash scripts/check_upstream_baseline.sh

# 2. Apply all patches & wiring scripts (idempotent on repeated runs)
bash patches/apply_all.sh

# 3. Full verification (Go server build -tags dev, go vet, AI/service/publisher/recovery/queue/API/CLI tests, real PostgreSQL 17 Repository + HTTP Handler E2E + -race concurrency tests, Bun contract tests, svelte-check)
OPENPOST_TEST_POSTGRES_URL="postgres://postgres:postgres@localhost:5432/openpost_test?sslmode=disable" bash scripts/verify_personal_os.sh

# 4. Direct -race verification for pluggable AI provider, 429 cooldown & concurrency safety
(cd apps/server && go test -race -count=1 ./internal/ai/... ./internal/services/personalos/...)
(cd apps/server && OPENPOST_TEST_POSTGRES_URL="postgres://postgres:postgres@localhost:5432/openpost_test?sslmode=disable" go test -race -count=1 -v -run TestPersonalOSHandler_RealPostgres ./internal/api/handlers/...)
```
