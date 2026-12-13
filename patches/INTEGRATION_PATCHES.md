# Ready-to-Apply Integration Patches (`mandeepupadhyaya-social-os-project-foundation`)

Apply these targeted edits after copying the 43 files from Slices 1–5 into `mandeepupadhyaya/personal-social-os-core`. Every symbol matches the exact constructors and signatures verified on branch `mandeepupadhyaya-social-os-project-foundation`.

---

## 1. `apps/server/internal/api/routes.go`

Add the Personal OS coordinator and agent gateway to `RouteDeps` and register both the Huma v2 HTTP routes and the server-side MCP tool registry.

```go
// In RouteDeps struct:
type RouteDeps struct {
    // ... existing fields ...
    PersonalOSCoordinator *personalos.PipelineCoordinator
    PersonalOSGateway     *personalos.AgentPublishGateway
}

// Inside RegisterHumaRoutes(api huma.API, deps RouteDeps):
if deps.PersonalOSCoordinator != nil {
    handlers.NewPersonalOSHandler(deps.Auth, deps.PersonalOSCoordinator).RegisterRoutes(api)
}
```

For the server-side `/mcp` handler (`MCPHandler` in `apps/server/internal/api/routes.go`), register `handlers.PersonalOSMCPTools()` and route retry calls through `handlers.DispatchPersonalOSMCPRetry(deps.PersonalOSGateway, delivery, inspectedState)` so MCP agents cannot self-approve drafts or bypass `uncertain_timeout` inspection.

---

## 2. `apps/server/internal/services/publisher/publisher.go`

Match OpenPost's existing `Set*` setter pattern (`SetProviderReadiness`, `SetNotificationService`) on `publisher.Service`:

```go
// On publisher.Service struct:
personalOS *personalos.PipelineCoordinator

// Setter alongside SetProviderReadiness / SetNotificationService:
func (s *Service) SetPersonalOSCoordinator(c *personalos.PipelineCoordinator) {
    s.personalOS = c
}
```

Inside `HandlePublishPublicationJob(ctx context.Context, payload PublishPublicationPayload) error`, after `preflightPublicationAuthorization(...)` passes:

```go
if s.personalOS != nil {
    result, err := s.personalOS.ExecutePublication(ctx, publicationRecord, destinationPlans)
    if err != nil {
        return err
    }
    // Persist destination states via PersonalOSRepository.UpsertDestinationDelivery
    // and treat uncertain_timeout as manual-reconciliation-only (never auto-retry).
    _ = result
    return nil
}
```

Inside `apps/server/internal/services/publishrecovery/recovery.go` (`Recover(ctx, db, jobIDs, cutoff)`), delegate stale-lease destination rows to `coordinator.ReconcileStaleLeaseJob(ctx, &delivery, cutoff)` so timed-out jobs transition to `uncertain_timeout` instead of blind re-dispatch.

---

## 3. `apps/cli/internal/mcpstdio/stdio.go` & `apps/cli/internal/commands/`

### Why `apps/cli/internal/mcpstdio/stdio.go` Requires No Business-Logic Patch
Inspection of `apps/cli/internal/mcpstdio/stdio.go` confirms `Proxy` is a transparent stdio-to-HTTP JSON-RPC bridge forwarding every frame via `POST` to `<instance>/mcp`. Keeping `stdio.go` thin and registering `handlers.PersonalOSMCPTools()` on the server guarantees that MCP clients, CLI callers, and the SvelteKit web UI all traverse the exact same `AgentPublishGateway` and `PipelineCoordinator` guardrails without split logic.

### Registering the CLI Subcommand
In your root Cobra command builder under `apps/cli/internal/commands/`:

```go
rootCmd.AddCommand(newPersonalOSCommand(deps))
```

This exposes:
- `openpost personal-os preflight`
- `openpost personal-os inspect-status`
- `openpost personal-os draft` (enforces `approval_required: true`, never self-approves)
- `openpost personal-os schedule`
- `openpost personal-os cadence`
- `openpost personal-os recommendations` (official-API metrics + skipped-slot history only)

---

## 4. `apps/web` Route/Panel Wiring, OpenAPI & Paraglide `en.json`

### A. `apps/web/src/lib/components/compose-text-post.svelte`
1. Gate or remove `<AIMemeRecommendation />` behind a strict opt-in flag (`false` by default) so ordinary personal posts never generate synthetic images.
2. Mount `<PersonalOSGuardrailPanel />` alongside the composer submit controls:

```svelte
<script lang="ts">
  import PersonalOSGuardrailPanel from '$lib/components/personal-os-guardrail-panel.svelte';
  import { createPersonalOSStore } from '$lib/stores/personal-os.svelte';

  const personalOS = createPersonalOSStore();
</script>

<!-- Inside composer sidebar / pre-publish footer -->
<PersonalOSGuardrailPanel store={personalOS} />
```

### B. Merge OpenAPI & Paraglide Fragments
Run once from repo root after copying the bundle:

```bash
node -e '
const fs = require("fs");
const base = JSON.parse(fs.readFileSync("apps/web/openapi.json", "utf8"));
const frag = JSON.parse(fs.readFileSync("apps/web/openapi.personal-os.fragment.json", "utf8"));
Object.assign(base.paths, frag.paths);
base.components = base.components || {};
base.components.schemas = Object.assign(base.components.schemas || {}, frag.components?.schemas || {});
fs.writeFileSync("apps/web/openapi.json", JSON.stringify(base, null, 2) + "\n");

const en = JSON.parse(fs.readFileSync("apps/web/messages/en.json", "utf8"));
const enFrag = JSON.parse(fs.readFileSync("apps/web/messages/en.personal-os.fragment.json", "utf8"));
Object.assign(en, enFrag);
fs.writeFileSync("apps/web/messages/en.json", JSON.stringify(en, null, 2) + "\n");
'
```

Then run `pnpm --filter @openpost/web run check` and `npx playwright test tests/app/personal-os.spec.ts`.
