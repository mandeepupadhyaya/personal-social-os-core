# Stage 0 Capability Audit Against `REFERENCE-FEATURE-ADOPTION.md`

**Target Fork:** `mandeepupadhyaya/personal-social-os-core` (branch: `mandeepupadhyaya-social-os-project-foundation`)
**Reference Plan:** `mandeepupadhyaya/personal-social-os/docs/REFERENCE-FEATURE-ADOPTION.md`
**Foundation Rule:** Preserve OpenPost's Go (`apps/server`) + SvelteKit 3 / Svelte 5 (`apps/web`) + Go CLI/MCP (`apps/cli`) architecture; adopt selective behaviors without duplicating existing infrastructure.

---

## A. SimplePost — Publishing Contract & Agent Interfaces

| Capability | Status in Fork | Verified Evidence / Gap | Personal Social OS Action |
| :--- | :--- | :--- | :--- |
| Stable internal publishing contract | **Existing** | `apps/web/openapi.json` (OpenAPI 3.1.0 with `x-openpost-automation`), `packages/api-contract`, `internal/api/routes.go` (Huma v2). | Extended via `personal_os.go` Huma handler + `openapi.personal-os.fragment.json`. |
| Preflight / preview stage | **Partial** | `internal/capabilities/capabilities.go` & `publisher.preflightPublicationAuthorization` exist, but lacked Instagram authentic-media ban on synthetic images and explicit skip-slot recommendation. | Completed in `internal/services/personalos/media_preflight.go` (`0075`). |
| Explicit destination-level results | **Partial** | OpenPost tracks renditions, but lacked explicit `partial_success` / `uncertain_timeout` reconciliation aggregation. | Completed in `delivery_reconciliation.go` (`0076`). |
| Connected account / destination ID validation | **Existing** | `apps/cli/internal/accountpicker`, `internal/services/publisher`, `internal/api/handlers`. | Enforced identically for MCP/CLI via `agent_contract.go`. |
| Idempotency keys | **Partial** | `internal/idempotency` exists for HTTP requests; destination-level slot idempotency across retries needed explicit schema. | Completed via `personal_os_destination_deliveries.idempotency_key` (`0076`). |
| MCP & CLI agent workflows | **Existing (Gap on Approval Guardrail)** | `apps/cli/cmd/openpost`, `apps/cli/cmd/openpost-mcp`, `apps/cli/internal/mcpstdio`. Needed hard server-side block preventing agents from self-approving or bypassing `uncertain_timeout`. | Completed in `agent_contract.go` + `x-openpost-automation` metadata. |

---

## B. Mixpost Lite — Content Calendar, Reusable Assets & Templates

| Capability | Status in Fork | Verified Evidence / Gap | Personal Social OS Action |
| :--- | :--- | :--- | :--- |
| Calendar view | **Existing** | `apps/web/src/routes/calendar/+page.svelte`. | Retain; surface skipped slots as valid outcomes. |
| Reusable media library | **Partial** | `apps/web/src/routes/media/media-library.svelte.ts` + `internal/services/mediastore` exist, but lacked immutable SHA-256 original provenance + synthetic-media rejection. | Completed in `media_preflight.go` + `0075_personal_os_immutable_media_and_preflight.sql`. |
| One source post -> independent destination variants | **Existing** | `apps/web/src/lib/components/compose-text-post.svelte` (`ComposerDestinationTabs`, `ComposerVariantToolbar`). | Retain; disable `AIMemeRecommendation` for ordinary personal posts. |
| Reusable text templates | **Partial** | `apps/web/src/routes/templates` exists, but lacked strict `{{variable}}` validation prohibiting fabricated facts. | Completed in `templates_and_pillars.go` (`0078`). |
| Hashtag groups & content-pillar labels | **Missing** | No per-platform hashtag cap groups or draft-only content-pillar topic queues in fork. | Added in `templates_and_pillars.go` (`0078`). |
| Account health / connection status | **Partial** | `account-management.svelte` + `internal/services/platformpublishing` (`0072`/`0073` pause) exist; lacked unified 5-platform secret-redacted health summary. | Completed in `sandbox_and_health.go` + `PersonalOSHandler`. |

---

## C. Shoutrrr — Reliable Secret-Safe Notifications

| Capability | Status in Fork | Verified Evidence / Gap | Personal Social OS Action |
| :--- | :--- | :--- | :--- |
| Notification service | **Existing** | `internal/services/notifications`, `internal/discordwebhook`, `apps/web/src/lib/stores/notifications.svelte.ts`. | Keep OpenPost's notification service; wrap with `SecretRedactingNotifier`. |
| Multi-destination fan-out + quiet hours | **Missing** | No quiet-hours suppression or unified personal-OS event taxonomy (`approval_requested`, `reconciliation_required`, `slot_skipped`). | Added in `notifications.go` (`0077`). |
| Secret-redacted notifications | **Missing** | Needed deterministic regex scrubbing for Gemini keys (`AIza...`), Bearer tokens, OAuth secrets before outbound dispatch. | Completed in `RedactSecrets` (`notifications.go`) + unit tests. |

---

## D. Open-Post — Lightweight Queue, Transparent Automation & Fallback

| Capability | Status in Fork | Verified Evidence / Gap | Personal Social OS Action |
| :--- | :--- | :--- | :--- |
| Per-destination delivery logs & partial-success | **Partial** | `internal/queue/worker.go` & `internal/services/publishrecovery/recovery.go` exist, but stale leases needed conservative `uncertain_timeout` hold instead of blind retry. | Completed in `delivery_reconciliation.go` + `pipeline_wiring.go` (`0076`). |
| Retry only confirmed failures + exponential backoff | **Partial** | Queue retry existed without distinguishing `failed_confirmed` vs `uncertain_timeout`. | Completed in `PrepareSafeRetry` + `RecordDispatchOutcome`. |
| Sandbox / dry-run mode | **Missing** | No zero-external-call sandbox dispatcher for testing full publishing flows safely. | Added in `SandboxDispatcher` (`sandbox_and_health.go`). |
| Topic / content-pillar cadence queues | **Missing** | No per-platform cadence/window evaluator or draft-only topic queues. | Added in `cadence.go` (`0077`) + `templates_and_pillars.go` (`0078`). |
| Transparent AI provenance & deterministic fallback | **Partial** | `internal/ai/openrouter.go` + `internal/services/aiusage/editor.go` existed; Gemini Google AI Studio provider + deterministic fallback were missing. | Completed in `internal/ai/gemini.go` (`0074`). |
| SaaS billing / multi-tenant commercialization | **Deferred** | Out of scope until sustained personal reliability (Stage 6). | Explicitly deferred per `ROADMAP.md`. |
