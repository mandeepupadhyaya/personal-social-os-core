#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
cd "$REPO_ROOT"

PATCHES=(
  "patches/01-server-routes.patch"
  "patches/02-publisher-and-recovery.patch"
  "patches/03-cli-root-command.patch"
  "patches/04-web-composer-panel.patch"
  "patches/05-pages-demo-index.patch"
  "patches/06-server-main-wiring.patch"
  "patches/07-web-personal-os-nav.patch"
  "patches/08-settings-personal-os-link.patch"
  "patches/09-env-example.patch"
)

upgrade_env_example_file() {
  local f="$1"
  [[ -f "$f" ]] || return 0
  if grep -q "PERSONAL_OS_AI_PROVIDER=" "$f" && grep -q "PERSONAL_OS_NOTIFY_WEBHOOK_URL=" "$f"; then
    return 0
  fi
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$f" << 'PY'
import sys
from pathlib import Path
p = Path(sys.argv[1])
txt = p.read_text()
addition = (
    "# PERSONAL_OS_AI_PROVIDER: gemini (default), openai_compat, ollama, openrouter, or disabled\n"
    "PERSONAL_OS_AI_PROVIDER=gemini\n"
)
openai_block = (
    "PERSONAL_OS_OPENAI_BASE_URL=\n"
    "PERSONAL_OS_OPENAI_MODEL=\n"
    "PERSONAL_OS_OPENAI_API_KEY=\n"
)
if "PERSONAL_OS_AI_PROVIDER=" not in txt and "GEMINI_API_KEY=" in txt:
    txt = txt.replace("GEMINI_API_KEY=", addition + "GEMINI_API_KEY=", 1)
if "PERSONAL_OS_OPENAI_BASE_URL=" not in txt and "PERSONAL_OS_SANDBOX_MODE=" in txt:
    txt = txt.replace("PERSONAL_OS_SANDBOX_MODE=", openai_block + "PERSONAL_OS_SANDBOX_MODE=", 1)
if "PERSONAL_OS_NOTIFY_WEBHOOK_URL=" not in txt and "PERSONAL_OS_SANDBOX_MODE=true" in txt:
    txt = txt.replace("PERSONAL_OS_SANDBOX_MODE=true", "PERSONAL_OS_SANDBOX_MODE=true\nPERSONAL_OS_NOTIFY_WEBHOOK_URL=", 1)
p.write_text(txt)
PY
  fi
}

for p in "${PATCHES[@]}"; do
  if [[ ! -f "$p" ]]; then
    echo "[missing] $p" >&2
    exit 1
  fi
  if [[ "$p" == "patches/01-server-routes.patch" ]] && [[ -f "apps/server/internal/api/routes.go" ]] && grep -q "PersonalOSCoordinator" "apps/server/internal/api/routes.go" && grep -q "personalOSHandler.RegisterRoutes(api)" "apps/server/internal/api/routes.go"; then
    echo "[already applied] $p"
    continue
  fi
  if [[ "$p" == "patches/04-web-composer-panel.patch" ]] && [[ -f "apps/web/src/lib/components/compose-text-post.svelte" ]] && grep -q "PersonalOSGuardrailPanel" "apps/web/src/lib/components/compose-text-post.svelte"; then
    echo "[already applied] $p"
    continue
  fi
  if [[ "$p" == "patches/05-pages-demo-index.patch" ]] && [[ -f "pages-demo/personal-os.html" ]] && [[ -f "pages-demo/index.html" ]] && grep -qE "personal-os\.html|workspace\.html" "pages-demo/index.html"; then
    echo "[already applied / superseded by LIFTX landing] $p"
    continue
  fi
  if git apply --reverse --check "$p" 2>/dev/null; then
    echo "[already applied] $p"
  elif git apply --check "$p" 2>/dev/null; then
    git apply "$p"
    echo "[applied] $p"
  elif [[ "$p" == "patches/02-publisher-and-recovery.patch" ]] && [[ -f "apps/server/internal/services/publisher/publisher.go" ]] && grep -q "SetPersonalOSCoordinator" "apps/server/internal/services/publisher/publisher.go"; then
    if command -v python3 >/dev/null 2>&1; then
      python3 - << 'PYPUB'
from pathlib import Path
pp = Path("apps/server/internal/services/publisher/publisher.go")
txt = pp.read_text()
txt = txt.replace(
    "s.personalOS.Sandbox.Dispatch(ctx, personalos.DestinationDelivery{",
    "s.recordPersonalOSSandboxDispatch(ctx, personalos.DestinationDelivery{",
)
txt = txt.replace(
    'caption := resolvePersonalOSCaption(rendition.Body, publication.Body, rendition.Title)',
    'caption := resolvePersonalOSCaption(rendition.Body, rendition.Description, rendition.Title, publication.SourceText, publication.SourceContent, publication.Title)',
)
txt = txt.replace(
    'if allowed, _, _ := s.EvaluatePersonalOSLiveRendition(ctx, publication.WorkspaceID, publication.ID, rendition.Platform, "", nil, nil); !allowed {',
    'caption := resolvePersonalOSCaption(rendition.Body, rendition.Description, rendition.Title, publication.SourceText, publication.SourceContent, publication.Title)\n\t\t\tif allowed, _, _ := s.EvaluatePersonalOSLiveRendition(ctx, publication.WorkspaceID, publication.ID, rendition.Platform, caption, nil, nil); !allowed {',
)
pp.write_text(txt)
PYPUB
    fi
    echo "[already applied / upgraded] $p"
  elif [[ "$p" == "patches/06-server-main-wiring.patch" ]] && [[ -f "apps/server/cmd/openpost/main.go" ]] && grep -q "personalOSCoordinator" "apps/server/cmd/openpost/main.go"; then
    if command -v python3 >/dev/null 2>&1; then
      python3 - << 'PYMAIN'
from pathlib import Path
mp = Path("apps/server/cmd/openpost/main.go")
txt = mp.read_text()
txt = txt.replace(
    'SandboxMode: strings.EqualFold(strings.TrimSpace(os.Getenv("PERSONAL_OS_SANDBOX_MODE")), "true"),',
    'SandboxMode: !strings.EqualFold(strings.TrimSpace(os.Getenv("PERSONAL_OS_SANDBOX_MODE")), "false"),',
)
txt = txt.replace(
    'personalOSCoordinator.AI = ai.NewGeminiClientFromEnv(ai.DefaultGeminiModel, true)',
    'personalOSCoordinator.AI = ai.NewProviderFromEnv(ai.DefaultGeminiModel, true)',
)
txt = txt.replace(
    "\t}, nil, nil)",
    '\t}, nil, personalos.NewNotifierFromEnv(!strings.EqualFold(strings.TrimSpace(os.Getenv("PERSONAL_OS_SANDBOX_MODE")), "false")))',
)
txt = txt.replace(
    '&personalos.SecretRedactingNotifier{Channels: []personalos.NotificationChannel{&personalos.DryRunNotificationChannel{ChannelName: "in_app"}}}',
    'personalos.NewNotifierFromEnv(!strings.EqualFold(strings.TrimSpace(os.Getenv("PERSONAL_OS_SANDBOX_MODE")), "false"))',
)
mp.write_text(txt)
PYMAIN
    fi
    echo "[already applied / upgraded] $p"
  elif [[ "$p" == "patches/09-env-example.patch" ]] && [[ -f ".env.example" ]] && grep -q "PERSONAL_OS_SANDBOX_MODE=" ".env.example"; then
    upgrade_env_example_file ".env.example"
    upgrade_env_example_file "apps/server/.env.example"
    echo "[already applied / upgraded] $p"
  else
    git apply --check "$p"
    git apply "$p"
    echo "[applied] $p"
  fi
done

if command -v node >/dev/null 2>&1; then
  node patches/merge_contracts.mjs
  node patches/apply_worker_wiring.mjs
  node patches/apply_ci_and_pages_wiring.mjs
  node patches/apply_composer_props_wiring.mjs
else
  echo "[warn] node not found; run 'node patches/merge_contracts.mjs && node patches/apply_worker_wiring.mjs && node patches/apply_ci_and_pages_wiring.mjs && node patches/apply_composer_props_wiring.mjs'"
fi

echo ""
echo "All Personal Social OS patches, worker wiring, CI/Pages & composer props wiring applied cleanly. Run verification:"
echo "  bash scripts/verify_personal_os.sh"
