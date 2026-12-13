# Slice 2 Wiring Guide — `mandeepupadhyaya-social-os-project-foundation`

All files in this archive align directly with the verified packages on `mandeepupadhyaya/personal-social-os-core` (branch `mandeepupadhyaya-social-os-project-foundation`).

## 1. Exact Plug-In Points in OpenPost (`apps/server`)
1. **`internal/services/publisher/publisher.go`**
   - Add `personalOS *personalos.PipelineCoordinator` field and `func (s *Service) SetPersonalOSCoordinator(c *personalos.PipelineCoordinator)` setter alongside `SetProviderReadiness` / `SetNotificationService`.
   - Inside `HandlePublishPublicationJob(ctx, jobPayload)`, invoke `s.personalOS.ExecutePublication(...)` right alongside `s.preflightPublicationAuthorization(...)` so disabled platforms, 0072/0073 pauses, 0074 human-approval defaults, 0075 Instagram authentic-media preflight, sandbox mode, and 0076 idempotency execute in the live pipeline.
2. **`internal/services/publishrecovery/recovery.go`**
   - Inside `Recover(ctx, db, jobIDs, cutoff)`, invoke `coordinator.ReconcileStaleLeaseJob(ctx, delivery, cutoff)` for timed-out publication jobs so stale leases transition conservatively to `uncertain_timeout` (`reconciliation_required = TRUE`) instead of blindly re-enqueuing duplicates.
3. **`internal/services/aiusage/editor.go`**
   - Use `personalos.CostMicroUSD(resp.Usage.EstimatedCostUSD)` when mapping `ai.GeminiClient` `UsageRecord` into `aiusage.EditorCall.CostMicrousd` (`table:editor_ai_calls`) alongside `personal_os_ai_usage_events` (migration `0074`).
4. **`internal/api/routes.go` & `internal/api/handlers/personal_os.go`**
   - Add `PersonalOSHandler *handlers.PersonalOSHandler` and `PersonalOSCoordinator *personalos.PipelineCoordinator` to `api.RouteDeps`.
   - In `RegisterHumaRoutes(api huma.API, deps RouteDeps)`, instantiate `handlers.NewPersonalOSHandler(deps.Auth, deps.PersonalOSCoordinator)` and call `.RegisterRoutes(api)`.

## 2. Apply & Run Tests
Extract `personal-social-os-core-stage2-4.zip` first, then extract this Slice 2 archive over `personal-social-os-core` and run:

```bash
cd apps/server
go test -v ./internal/ai/... ./internal/services/personalos/...
```
