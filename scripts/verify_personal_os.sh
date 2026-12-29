#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
cd "$REPO_ROOT"

echo "==> 1. Checking Stage 1 baseline hygiene & applying Personal Social OS patches"
bash scripts/check_upstream_baseline.sh
bash patches/apply_all.sh

echo "==> 2. Running Go server build, vet & tests"
(
  cd apps/server
  go build -tags dev ./cmd/openpost/...
  go build ./internal/ai/... ./internal/services/personalos/... ./internal/api/... ./internal/services/publisher/... ./internal/services/publishrecovery/... ./internal/queue/... ./internal/capabilities/... ./internal/platform/...
  go vet ./internal/ai/... ./internal/services/personalos/... ./internal/api/... ./internal/services/publisher/... ./internal/services/publishrecovery/... ./internal/queue/... ./internal/capabilities/... ./internal/platform/... ./internal/config/...
  go test -race -count=1 ./internal/config/...
  go test -race ./internal/ai/... ./internal/services/personalos/...
  go test -race -run TestPersonalOS ./internal/services/publisher/... ./internal/services/publishrecovery/... ./internal/queue/...
  go test -race -count=1 -run 'TestIsLegacyDerived|TestVerifyGoogle|TestIsAllowedGoogle|TestGetCachedGoogleOIDCProvider|TestAdmin|TestHandleGetAdminOverview|TestHandleAdmin' ./internal/api/handlers/...
  if [[ -n "${OPENPOST_TEST_POSTGRES_URL:-}" ]]; then
    echo "[info] OPENPOST_TEST_POSTGRES_URL set; running real PostgreSQL Repository & -race HTTP/MCP Handler E2E suites"
    go test -race -count=1 -v -run TestRepository_RealPostgres ./internal/services/personalos/...
    go test -race -count=1 -v -run TestPersonalOSPublisherHook_RealPostgres ./internal/services/publisher/...
    go test -race -count=1 -v -run TestPersonalOSWorker_RealPostgres ./internal/queue/...
    go test -race -count=1 -v -run 'TestPersonalOSHandler_RealPostgres|TestPersonalOSMCP_RealPostgres|TestGoogleAuth_RealPostgres' ./internal/api/handlers/...
    go test -count=1 -run TestPersonalOS ./internal/api/... ./internal/api/handlers/...
    if command -v ffmpeg >/dev/null 2>&1 || [[ "${OPENPOST_RUN_BASELINE_HANDLERS:-0}" == "1" ]]; then
      echo "[info] ffmpeg detected (or OPENPOST_RUN_BASELINE_HANDLERS=1); running full baseline API & handler suites"
      go test ./internal/api/... ./internal/api/handlers/...
    else
      echo "[info] ffmpeg not found in PATH; skipping unrelated baseline audio handler tests (set OPENPOST_RUN_BASELINE_HANDLERS=1 to force)"
    fi
  else
    echo "[info] OPENPOST_TEST_POSTGRES_URL unset; running PersonalOS API & handler tests only"
    go test -count=1 -run TestPersonalOS ./internal/api/... ./internal/api/handlers/...
  fi
)

echo "==> 3. Running Go CLI vet & tests"
(
  cd apps/cli
  go vet ./internal/commands/...
  go test -race ./internal/commands/...
)

echo "==> 4. Running SvelteKit store/OpenAPI tests & Bun workspace svelte-check"
if command -v bun >/dev/null 2>&1; then
  bun test apps/web/src/lib/stores/personal-os.test.ts
else
  echo "[warn] bun not found; skipping frontend unit test"
fi

if command -v bun >/dev/null 2>&1 && [[ -d "node_modules" || -d "apps/web/node_modules" ]]; then
  echo "[info] running Bun web svelte-check & workspace checks"
  bun run --cwd apps/web check
  if grep -q '"check:i18n"' apps/web/package.json 2>/dev/null; then
    bun run --cwd apps/web check:i18n
  fi
  if grep -q '"check:types"' package.json 2>/dev/null; then
    bun run check:types
  elif grep -q '"check:types"' apps/web/package.json 2>/dev/null; then
    bun run --cwd apps/web check:types
  fi
else
  echo "[info] bun or workspace node_modules not present; skipping svelte-check (run 'bun install --frozen-lockfile' to enable)"
fi

echo "==> 5. All Personal Social OS checks passed!"
git status --short
