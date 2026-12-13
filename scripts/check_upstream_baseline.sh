#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel 2>/dev/null || (cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd))"
cd "$REPO_ROOT"

echo "==> Checking Stage 1 upstream baseline, AGPL-3.0 provenance, secret hygiene & patch cleanliness"

# 1. Git branch & upstream remote readiness (non-blocking if offline/unconfigured)
if command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  CURRENT_BRANCH="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
  echo "[info] current branch: ${CURRENT_BRANCH}"
  if git remote get-url upstream >/dev/null 2>&1; then
    echo "[ok] upstream remote configured: $(git remote get-url upstream)"
  else
    echo "[info] upstream remote not configured yet (optional: git remote add upstream <openpost-repo-url>)"
  fi
fi

# 2. AGPL-3.0 provenance notice check
if [[ ! -f "THIRD_PARTY_NOTICES_ADDENDUM.md" ]]; then
  echo "[fail] THIRD_PARTY_NOTICES_ADDENDUM.md is missing" >&2
  exit 1
fi
if ! grep -qi "AGPL" "THIRD_PARTY_NOTICES_ADDENDUM.md"; then
  echo "[fail] THIRD_PARTY_NOTICES_ADDENDUM.md must reference AGPL-3.0 provenance" >&2
  exit 1
fi
echo "[ok] THIRD_PARTY_NOTICES_ADDENDUM.md AGPL-3.0 provenance verified"

# 3. Secret hygiene check on .env.example (if present)
if [[ -f ".env.example" ]]; then
  if grep -En '(AIza[0-9A-Za-z_-]{20,}|sk-[0-9A-Za-z]{20,}|ghp_[0-9A-Za-z]{20,}|xox[baprs]-[0-9A-Za-z-]+|EAA[0-9A-Za-z]{20,})' ".env.example" >/dev/null 2>&1; then
    echo "[fail] potential live secret token detected in .env.example" >&2
    exit 1
  fi
  echo "[ok] .env.example secret hygiene verified"
else
  echo "[info] .env.example not present at repo root; skipping secret scan"
fi

# 4. Personal Social OS patch & wiring inventory cleanliness
REQUIRED_PATCHES=(
  "patches/01-server-routes.patch"
  "patches/02-publisher-and-recovery.patch"
  "patches/03-cli-root-command.patch"
  "patches/04-web-composer-panel.patch"
  "patches/05-pages-demo-index.patch"
  "patches/06-server-main-wiring.patch"
  "patches/07-web-personal-os-nav.patch"
  "patches/08-settings-personal-os-link.patch"
  "patches/09-env-example.patch"
  "patches/merge_contracts.mjs"
  "patches/apply_worker_wiring.mjs"
  "patches/apply_ci_and_pages_wiring.mjs"
  "patches/apply_composer_props_wiring.mjs"
)
for f in "${REQUIRED_PATCHES[@]}"; do
  if [[ ! -f "$f" ]]; then
    echo "[fail] missing required patch/wiring asset: $f" >&2
    exit 1
  fi
done

if find . -maxdepth 4 \( -name '*.rej' -o -name '*.orig' \) -not -path './.git/*' -not -path './node_modules/*' | grep -q .; then
  echo "[fail] leftover .rej/.orig patch artifacts detected" >&2
  exit 1
fi
echo "[ok] all 9 patches + 4 wiring scripts present with zero .rej/.orig leftovers"
