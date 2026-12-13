# Personal Social OS — Morning Handoff Summary

**Repository**: `mandeepupadhyaya/personal-social-os-core`  
**Branch**: `mandeepupadhyaya-social-os-project-foundation`  
**Architecture**: Native OpenPost Go (`apps/server`) + SvelteKit (`apps/web`) + Go/Cobra CLI (`apps/cli`) — zero separate Node scheduler.  
**Verified Status**: Real **PostgreSQL 17** migrations (`0001`–`0081`), all **10 real PostgreSQL 17 `-race` integration suites** (covering **35/35** `Repository` methods in both real Postgres and offline SQL mock tests, live publisher hook, worker stale-lease recovery & webhook alerts, HTTP Handler E2E, concurrency & restart-durable idempotency, MCP DB/policy/cadence/quiet-hours parity, authoritative delivery & 429 cooldown, workspace policy controls, and restart-durable media/notifications), live Huma OpenAPI `x-openpost-automation` parity (37 operations / 29 paths), **29/29** CLI subcommand `-race` coverage, **19 Bun tests (489 assertions)** with `Bun.Transpiler` & 1:1 `PersonalOSPaths` TypeScript contract parity, pluggable AI provider (`GeminiClient` + `OpenAICompatibleProvider` + `DisabledProvider`), `WebhookNotificationChannel` secret-redacted alert dispatch, fail-closed `resolveCallerKind`, `go build -tags dev`, `go vet`, `svelte-check --tsgo` (0 errors, 0 warnings), `check:types`, `check:i18n`, `check:theme-icons`, and `@openpost/docs` OG card rendering all passing end-to-end in live GitHub Actions CI on PR #5 (`MERGEABLE` & `CLEAN`).

---

## 1. Database Schema Migrations (`0074`–`0081`)
Located in `apps/server/internal/database/schema/`:
- `0074_personal_os_ai_and_approval.sql`: Optional pluggable AI usage ledger (provider, model, prompt/output tokens, estimated cost, deterministic fallback reason) and mandatory human approval/rejection state (`pending_approval` by default).
- `0075_personal_os_immutable_media_and_preflight.sql`: Immutable SHA-256 original media uploads and strict Instagram authentic-media preflight (`allow_synthetic_media = FALSE` by default).
- `0076_personal_os_destination_delivery_reconciliation.sql`: Per-destination delivery isolation, idempotency keys, partial-success tracking, HTTP 429 `Retry-After` cooldown deferral, conservative `uncertain_timeout` human reconciliation, and retry-only-confirmed-failures.
- `0077_personal_os_cadence_and_notifications.sql`: Per-platform cadence rules (including isolated `rate_limited_until` cooldown), preferred windows, explicit skipped-slot logging, notification channel config, and quiet hours.
- `0078_personal_os_templates_pillars_and_autopilot.sql`: Strict reusable templates, platform hashtag groups, draft-only content pillar slots, official-API-only analytics snapshots, opt-in bounded autopilot policies (`enabled = FALSE` default), and immutable `personal_os_autopilot_audit_log`.
- `0079_personal_os_media_library_organization.sql`: Reusable Media Library metadata (tags, collections, favorites, authentic source attribution) without mutating immutable original uploads.
- `0080_personal_os_http_idempotency.sql`: Durable PostgreSQL HTTP `Idempotency-Key` persistence (`personal_os_http_idempotency`) surviving server restarts with `200` replay and `409 Conflict` mismatch detection.
- `0081_personal_os_policy_pause_and_cooldown.sql`: Persisted workspace pause & platform disable controls (`workspace_paused`, `paused_platforms`) on `personal_os_workspace_policies` and `rate_limited_until` cooldown column on `personal_os_cadence_rules`.

## 2. HTTP API, Idempotency & OpenAPI 3.1.0 Contract (37 Operations / 29 Paths)
Registered via `PersonalOSHandler` under `/api/v1/personal-os/*` and merged into `apps/web/openapi.json` + `packages/api-contract/src/personal-os.schema.d.ts` (full 37-op / 29-path `PersonalOSPaths` parity verified in `bun test` and live Huma `api.OpenAPI()` parity verified in `TestPersonalOSStartupWiring_RouteDepsAndOpenAPI`):
- **Workspace & Guardrails**: `GET /summary`, `GET/POST /policy` *(POST is human-only)*, `POST /preflight`, `GET/POST /cadence/rules` *(Idempotency-Key)*, `POST /cadence/evaluate` *(supports `rate_limited_until` cooldown)*, `POST /providers/health`, `POST /ai/variants` *(Idempotency-Key, `PERSONAL_OS_AI_PROVIDER` selector)*
- **Approvals & Deliveries**: `GET /approvals`, `POST /posts/{id}/approve` *(human-only)*, `POST /posts/{id}/reject` *(human-only)*, `GET /deliveries`, `POST /deliveries/{id}/reconcile` *(human-only)*, `POST /deliveries/{id}/retry-failed`
- **Templates, Hashtags & Pillars**: `GET/POST /templates` *(Idempotency-Key)*, `POST /templates/render`, `GET/POST /hashtags`, `GET/POST /pillars` *(Idempotency-Key)*, `POST /pillars/slots/{id}/skip`
- **Media Library & Notifications**: `GET/POST /media/assets`, `PATCH /media/assets/{id}/organize`, `GET/POST /notifications/config`, `POST /notifications/test-dispatch` *(backed by `WebhookNotificationChannel` secret-redacted alert dispatch when `PERSONAL_OS_NOTIFY_WEBHOOK_URL` is configured outside sandbox mode)*
- **Official Analytics & Recommendations**: `POST /analytics/ingest` *(official_api only)*, `GET /analytics/metrics`, `POST /recommendations`
- **Bounded Autopilot & Sandbox**: `GET /autopilot/grants`, `POST /autopilot/grants` *(human-only)*, `GET /autopilot/audit`, `POST /autopilot/revoke`, `POST /sandbox/publish-dry-run` *(Idempotency-Key, 0 external calls)*
- **Guardrail Enforcement**: All 5 human-only endpoints (`/posts/{id}/approve`, `/posts/{id}/reject`, `/deliveries/{id}/reconcile`, `/autopilot/grants`, `POST /policy`) attach live Huma `x-openpost-automation: { access: "human_only", exposure: "disabled" }` extensions (matching `openapi.personal-os.fragment.json`) and fail-closed `resolveCallerKind` (`agent_mcp`/`mcp_agent`/`cli`/unknown non-empty callers -> `403 Forbidden`). Huma v2 request DTOs mark optional/server-populated fields `required:"false"` with snake_case JSON tags. Mutating POST endpoints with `Idempotency-Key` replay identical payloads (`200`) and return `409 Conflict` on mismatched payload reuse.

## 3. Server-Side MCP Tools (10 Tools)
Exposed via `apps/server/internal/api/handlers/personal_os_mcp.go`:
- **Read-only / Sandbox / Guarded**: `personal_os.preflight`, `inspect_status`, `submit_draft`, `evaluate_cadence`, `retry_confirmed_failure`, `list_approvals`, `list_deliveries`, `list_media_assets`, `official_recommendations`, `sandbox_dry_run` (honoring persisted `WorkspacePolicy`, persisted approvals, persisted cadence/cooldown rules, and persisted `NotificationConfig` quiet hours).
- **Explicitly Blocked (`-32602`)**: Any MCP attempt to call `approve`, `post_reject`, `reconcile`, or `autopilot_grant`.

## 4. Pluggable AI, 429 Cooldown, Publisher, Worker & Real PostgreSQL 17 Tests (10 Suites)
- `apps/server/internal/ai/gemini.go` & `openai_compat.go` (`openai_compat_test.go`): Default `GeminiClient` (honoring `PERSONAL_OS_GEMINI_MODEL` / `GEMINI_MODEL`) plus pluggable `OpenAICompatibleProvider` (local Ollama or hosted endpoints) and `DisabledProvider` selected via `PERSONAL_OS_AI_PROVIDER` / `AI_PROVIDER`, strict API key redaction, usage/token recording, and shared deterministic fallback.
- `apps/server/internal/services/personalos/delivery_reconciliation.go`, `cadence.go`, `notifications.go`, & `rate_limit_cooldown_test.go`: Explicit HTTP 429 `Retry-After` parsing (`ParseRetryAfterHeader`), per-destination cooldown blocking (`IsRateLimitCooldownActive`, `PrepareSafeRetryAt`), platform-isolated cadence deferral (`EvaluateCadenceSlotWithCooldown`), and `WebhookNotificationChannel` secret-redacted alert dispatch (`TestWebhookNotificationChannel_RedactsSecretsAndRespectsSandbox`).
- `apps/server/internal/services/personalos/repository_postgres_test.go` & `repository_sql_test.go`: **35/35** `Repository` methods verified in both real PostgreSQL 17 integration tests (migrations `0001`–`0081` with `t.Cleanup`) and offline SQL mock unit tests.
- **All 10 Verified Real PostgreSQL 17 `-race` Suites**:
  1. `TestRepository_RealPostgres_FullRoundTrip` (`internal/services/personalos/repository_postgres_test.go`)
  2. `TestPersonalOSPublisherHook_RealPostgres` (`internal/services/publisher/personal_os_hook_postgres_test.go`)
  3. `TestPersonalOSWorker_RealPostgres_StaleJobRecoveryAndWebhook` (`internal/queue/personal_os_worker_postgres_test.go`)
  4. `TestPersonalOSHandler_RealPostgres` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
  5. `TestPersonalOSHandler_RealPostgres_ConcurrencyAndIdempotency` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
  6. `TestPersonalOSHandler_RealPostgres_IdempotencySurvivesRestart` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
  7. `TestPersonalOSMCP_RealPostgres` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
  8. `TestPersonalOSHandler_RealPostgres_DeliveryAuthoritativeStateAndCooldown` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
  9. `TestPersonalOSHandler_RealPostgres_WorkspacePolicyControls` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
  10. `TestPersonalOSHandler_RealPostgres_MediaAndNotificationsSurviveRestart` (`internal/api/handlers/personal_os_handler_postgres_test.go`)
- `apps/server/internal/services/publisher/personal_os_hook_test.go`, `publishrecovery/personal_os_recovery_test.go`, & `queue/personal_os_worker_test.go`: Publisher sandbox/live gating (unconditionally blocking `skipped` and `rejected` publications), conservative `uncertain_timeout` recovery, and `recoverStaleJobs` -> `ReconcileStaleJobIDsWithPersonalOS`.
- `apps/server/internal/services/personalos/ai_usage_bridge.go` & `ai_usage_bridge_test.go`: Bridges `ai.UsageRecord` to OpenPost `EditorCallMetadata` (micro-USD cost, tokens, model, fallback).

## 5. Go/Cobra CLI Parity (29/29 Subcommands — `-race` Covered)
All **29/29** subcommands in `apps/cli/internal/commands/personal_os.go` are covered by HTTP-mocked `-race` tests (`go test -race ./internal/commands/...`):
`usage`, `preflight`, `cadence-evaluate`, `cadence-list`, `cadence-set`, `provider-health`, `approvals-list`, `post-reject`, `deliveries-list`, `templates-create`, `template-render`, `hashtags-create`, `pillars-create`, `slot-skip`, `media-register`, `media-list`, `media-organize`, `notify-test`, `analytics-ingest`, `analytics-metrics`, `recommendations`, `ai-variants`, `autopilot-grant`, `autopilot-audit`, `sandbox-dry-run`, `retry-confirmed`, `revoke-autopilot`, `policy-get`, `policy-set`.

## 6. Web Workspace, Live Composer Props, GitHub Pages & CI Workflows
- **Full Auto-Hydration, Bun Suite & Playwright E2E**: `/personal-os` resolves `?workspace=` / `?workspace_id=` dynamically and auto-hydrates all persisted workspace state on mount (`summary`, `policy`, `approvals`, `deliveries`, `templates`, `hashtags`, `pillars`, `cadence/rules`, `media/assets`, `notifications/config`, `autopilot/grants`, `autopilot/audit`), covered by `tests/app/personal-os.spec.ts`, **19 Bun tests (489 assertions)** (`personal-os.test.ts` including `Bun.Transpiler` checks and 1:1 `PersonalOSPaths` parity), and `svelte-check`.
- **Live Composer Guardrail Panel**: `PersonalOSGuardrailPanel` in `compose-text-post.svelte` receives **6 live props** (`selectedWorkspaceId`, `publicationId={activePost?.id ?? ''}`, normalized `platform`, `caption`, `hasAuthenticMedia`, and `onSelectVariant`) via `patches/apply_composer_props_wiring.mjs`, wiring persistent `approvePostRemote`/`rejectPostRemote` and reactive `displayedApprovalState` hydration (`loadApprovalsRemote`).
- **GitHub Pages Preview**: `pages-demo/personal-os.html` (linked from `pages-demo/index.html` and copied into `dist/investor-pages/` via `patches/apply_ci_and_pages_wiring.mjs`).
- **GitHub Actions CI**: `.github/workflows/personal-os-verify.yml` runs a `postgres:17` service container with `OPENPOST_TEST_POSTGRES_URL`, executing `bash scripts/verify_personal_os.sh`, explicit `-race` `TestPersonalOSHandler_RealPostgres`, `bash patches/apply_all.sh` idempotency, and `go build -tags dev ./cmd/openpost/...`.

## 7. Morning Readiness — Apply & Verify Commands
```bash
# 1. Check Stage 1 upstream baseline, AGPL-3.0 notice, secret hygiene & patch inventory
bash scripts/check_upstream_baseline.sh

# 2. Apply all 9 idempotent patches (01-09) + 4 wiring scripts (contracts, worker, CI/Pages, composer props)
bash patches/apply_all.sh

# 3. Run full end-to-end verification (with all 10 real PostgreSQL 17 -race suites + CLI -race + svelte-check + 19 Bun tests)
OPENPOST_TEST_POSTGRES_URL="postgres://postgres:postgres@localhost:5432/openpost_test?sslmode=disable" bash scripts/verify_personal_os.sh

# 4. Confirm patch & wiring idempotency (second run exits 0 cleanly)
bash patches/apply_all.sh
```
