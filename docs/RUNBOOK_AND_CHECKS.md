# Personal Social OS — Runbook, Secrets Checklist & Verification Commands

## 1. Upstream OpenPost Remote Setup
Keep upstream OpenPost history intact while developing on `mandeepupadhyaya-social-os-project-foundation`:

```bash
git remote add upstream https://github.com/openpost/openpost.git 2>/dev/null || true
git fetch upstream
git status
```

## 2. Environment Variables & Secrets Checklist (Never Commit Secrets)
Configure these strictly in local `.env` (gitignored) or deployment secret stores:
- `OPENPOST_DATABASE_URL` — PostgreSQL connection string (`timezone=UTC`, migrations `0074`–`0081` auto-run via `internal/database/migrate.go`).
- `PERSONAL_OS_AI_PROVIDER` — Optional text-only AI provider selector: `gemini` (default), `openai_compat`, `ollama`, `openrouter`, or `disabled` (also accepts `AI_PROVIDER`).
- `GEMINI_API_KEY` / `GEMINI_MODEL` — Optional Google AI Studio API key and model (default `gemini-2.5-flash`; if omitted, `internal/ai/gemini.go` falls back deterministically with `$0.00` cost).
- `PERSONAL_OS_OPENAI_BASE_URL` / `PERSONAL_OS_OPENAI_MODEL` / `PERSONAL_OS_OPENAI_API_KEY` — Optional OpenAI-compatible or local Ollama endpoint (`http://127.0.0.1:11434/v1`), model (default `llama3.2`), and blank-by-default API key (redacted in all error/fallback paths).
- `PERSONAL_OS_SANDBOX_MODE` and optional `PERSONAL_OS_NOTIFY_WEBHOOK_URL` (blank by default; live redacted JSON webhook alerts when non-sandbox) — Defaults to `true` for zero-network dry-run safety until real OAuth credentials are ready.
- Meta OAuth credentials (Instagram Business/Creator + Facebook Pages + Threads; requires HTTPS public media URLs per `capabilities.go`).
- X OAuth 1.0a consumer key/secret (`internal/platform/x.go`).
- LinkedIn OAuth 2.0 client ID/secret (`w_member_social`, optional org/analytics scopes).

## 3. Exact Integration Patches (`patches/INTEGRATION_PATCHES.md`)
Run `bash patches/apply_all.sh` (9 idempotent `.patch` files + 4 idempotent Node wiring scripts: `merge_contracts.mjs`, `apply_worker_wiring.mjs`, `apply_ci_and_pages_wiring.mjs`, `apply_composer_props_wiring.mjs`):
1. `apps/server/internal/api/routes.go`: Add `PersonalOSHandler *handlers.PersonalOSHandler` and `PersonalOSCoordinator *personalos.PipelineCoordinator` to `RouteDeps`, and call `personalOSHandler.RegisterRoutes(api)` inside `RegisterHumaRoutes`.
2. `apps/server/internal/services/publisher/publisher.go` + `internal/queue/worker.go`: Wire `SetPersonalOSCoordinator`, `ExecutePublication`, and conservative `recoverStaleJobs` -> `ReconcileStaleJobIDsWithPersonalOS`.
3. `apps/web/src/lib/components/compose-text-post.svelte`: Disable/hide `AIMemeRecommendation` for ordinary personal posts and mount `<PersonalOSGuardrailPanel />` with live composer props.
4. Merge `apps/web/openapi.personal-os.fragment.json` into `apps/web/openapi.json` and `apps/web/messages/en.personal-os.fragment.json` into `apps/web/messages/en.json`.

## 4. Verification Commands
```bash
# Stage 1 upstream baseline, AGPL-3.0 notice, and secret hygiene check
bash scripts/check_upstream_baseline.sh

# Backend Go unit + race tests (migrations 0074-0081, Gemini & OpenAI-compatible AI providers, 429 Retry-After cooldown, approval, preflight, reconciliation, cadence, notifier, sandbox, MCP parity, recommendations)
cd apps/server && go test -race -v ./internal/ai/... ./internal/services/personalos/...

# Full offline or real PostgreSQL 17 verification (with -race concurrency & E2E handler tests)
OPENPOST_TEST_POSTGRES_URL="postgres://postgres:postgres@localhost:5432/openpost_test?sslmode=disable" bash scripts/verify_personal_os.sh

# Frontend typecheck, Paraglide i18n, and Vitest/Bun tests
bun run check:frontend:types
bun run --filter @openpost/web test:server

# Playwright E2E test
bunx playwright test tests/app/personal-os.spec.ts
```
