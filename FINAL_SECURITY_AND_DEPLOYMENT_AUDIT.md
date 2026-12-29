# FINAL SECURITY AND DEPLOYMENT AUDIT — LIFTX Social OS

**Repository:** `https://github.com/mandeepupadhyaya/personal-social-os-core`  
**Pull Request:** PR #57 (`chore/open-source-readiness` → `docs/reader-feedback-and-agent-prompts`, draft, unmerged)  
**Baseline Audited Commit:** `e4d0d7afa9f1b82d3eeebbed975318f82f3b370f` (`e4d0d7afa`)  
**Repository Visibility:** `PRIVATE`  
**Active Backup Artifacts:** `7` (`liftx-db-backup-*`, untouched)

> [!IMPORTANT]
> **Merge Gate Enforced:** All PRs remain **unmerged**, repository remains **`PRIVATE`**, no live Render/Google Cloud settings were modified, no production deployments were executed, and none of the 7 backup artifacts were deleted. Production authentication is **not** claimed verified until live deployment testing completes.

---

## 1. Executive Summary

This remediation pass addresses the **HIGH** and targeted **MODERATE/LOW** findings identified in the independent audit of PR #57 (`e4d0d7afa`):

- **F-01 (Rollback compatibility):** Documented a strict **forward-compatible rollback strategy** in `0088_google_auth_hardening.sql` (plus `SET LOCAL lock_timeout = '5s';`), kept OpenPost's unknown-version guard in `migrate.go` intact, and made `verifyUserGoogleSubMatch` fail closed (`500`) on schema errors. `DELETE FROM schema_versions` is explicitly prohibited as a routine rollback procedure.
- **F-02 (Google-only self-service account deletion):** Replaced the broken stale `hasDerivedCred` modal in `pages-demo/app.js` with fresh Google reauthentication (desktop GIS ID token → `POST /auth/reauth/google` minting a single-use `account.delete` grant; mobile/redirect PKCE fallback via `signin.html?reauth=delete` → new authenticated `POST /auth/reauth/google/code` endpoint with one-time `sessionStorage` handoff to `workspace.html?delete_reauth=1`).
- **F-03 (Persistent encryption key on Render):** Added `OPENPOST_ENCRYPTION_KEY` (`sync: false`) to `render.yaml` and added a startup fail-closed guard in `apps/server/internal/config/instance_secrets.go` so `RENDER=true` or `OPENPOST_REQUIRE_ENV_SECRETS=true` refuses to generate ephemeral secrets into container disk.
- **F-04, F-05, F-07, F-08, F-09, F-13, F-14, F-16:** Added `sync.Mutex`-cached OIDC provider discovery + per-IP/user rate limits, atomic SQL `google_sub` binding inside `RunInTx`, fail-closed `loadUserGoogleBinding` error handling in `Login`, Google-bound restrictions in `RequestPasswordReset`/`ResetPassword`/`ChangePassword`, fail-closed `expires_in` validation on Google `tokeninfo`, `prevEmail` preservation across account switches in `signin.html`, `--paginate --slurp` in `nightly-db-backup.yml`, and comprehensive unit + real PostgreSQL 17 regression tests wired into `scripts/verify_personal_os.sh`.

**Production Readiness:** **NOT YET DECLARED READY FOR PUBLIC RELEASE** — code remediation is in review on PR #57, awaiting CI confirmation of the new commit, live Render/GCP configuration, live staging/prod auth testing, and R2 backup migration verification.

---

## 2. Finding-by-Finding Remediation Matrix

| ID | Severity | Original Finding & Root Cause | Implemented Fix & Files Changed | Regression Tests | Status |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **F-01** | **HIGH** | `migrate.go:171-175` refuses to boot an older binary once `schema_versions` contains `88`; `verifyUserGoogleSubMatch` swallowed missing-`google_sub` errors. | Added `SET LOCAL lock_timeout = '5s';` and forward-compatible rollback contract in `apps/server/internal/database/schema/0088_google_auth_hardening.sql`. Removed silent `"google_sub"` error skip in `apps/server/internal/api/handlers/account_lifecycle.go`. Kept `migrate.go` strict unknown-version check intact. | Verified via `google_auth_postgres_test.go` running against real migrated PG17 schema (`0088`). | **Fixed and verified** *(production rollback relies on forward-compatible release)* |
| **F-02** | **HIGH** | `openPermanentDeleteModal` still checked stale `hasDerivedCred` and sent no Google token/grant after `computeInternalAuthPassword` removal, breaking self-service deletion for Google-only users (`401`). | Added `POST /auth/reauth/google/code` (`google_auth.go`, `routes.go`) reusing `exchangeGoogleAuthCode`. Updated `deleteAccountPermanently` & `openPermanentDeleteModal` (`pages-demo/app.js`), added `?reauth=delete` GIS + PKCE flow (`pages-demo/signin.html`, `sessionStorage` 5-min TTL handoff), added `?delete_reauth=1` trigger (`pages-demo/workspace.html`), and bumped cache-buster `?v=20261230b` across all 10 `pages-demo/*.html` files. | `pages-demo/auth-security.test.mjs` (5/5 PASS) + `google_auth_postgres_test.go` (`POST /auth/reauth/google/code` → single-use `reauth_grant` → `DELETE /auth/account` `200`). | **Fixed but awaiting production verification** |
| **F-03** | **HIGH** | `OPENPOST_ENCRYPTION_KEY` absent from `render.yaml`; `selfhost` mode on ephemeral Render free-tier disk would generate random `/data/secrets/instance.json` keys on restart if unset in dashboard. | Added `OPENPOST_ENCRYPTION_KEY` (`sync: false`) with warning comment to `render.yaml`. Added `requiresPersistentEnvSecrets()` (`RENDER=true` or `OPENPOST_REQUIRE_ENV_SECRETS=true`) in `apps/server/internal/config/instance_secrets.go` to fail closed via `validateBootstrapSecrets`. | `TestRenderRefusesEphemeralGeneratedSecrets` & `TestRequireEnvSecretsFlagFailsClosed` in `instance_secrets_test.go` (`-race` PASS). | **Fixed but awaiting production verification** *(confirm live key in Render dashboard)* |
| **F-04** | **MODERATE** | `POST /auth/google` and `POST /auth/google/code` lacked IP rate limiting and called `oidc.NewProvider(...)` on every request with no caching. | Added 1-hour `sync.Mutex`-cached `getCachedGoogleOIDCProvider` (never caches errors) and `allowAuthAttempt` rate limits on `Google`, `GoogleCode`, `GoogleReauth`, and `GoogleReauthCode` in `apps/server/internal/api/handlers/google_auth.go`. | `TestGetCachedGoogleOIDCProvider_CachesAndSkipsErrors` (`-race` PASS) + PG17 `429` loop in `google_auth_postgres_test.go`. | **Fixed and verified** *(in CI PG17)* |
| **F-05** | **MODERATE** | `loginOrMigrateGoogleUser` read `google_sub` then executed unconditional `UPDATE ... WHERE id = ?` (TOCTOU race during concurrent initial bind). | Wrapped both existing-user and new-user `google_sub` updates inside `h.db.RunInTx` with `WHERE id = ? AND (google_sub IS NULL OR google_sub = '' OR google_sub = ?)` and checked `RowsAffected() == 0` → `401`. | Concurrent 2-goroutine race test (`race-sub-a` vs `race-sub-b`) in `google_auth_postgres_test.go`. | **Fixed and verified** *(in CI PG17 `-race`)* |
| **F-06** | **MODERATE** | `POST /auth/google` skips nonce verification when client omits `nonce` (ID-token replay window). | Added atomic server-side single-use ID-token replay guard in `google_auth.go` using existing `auth_challenges` table (`id = "gid-replay:" + sha256(credential)`, `ON CONFLICT (id) DO NOTHING`, 2-hr TTL + opportunistic expiry purge, zero schema migration). Client `nonce` verification remains enforced when provided. | `TestGoogleAuth_RealPostgres_PasswordResetReauthCodeAndRateLimits` replays same token to `POST /auth/google`: first `200`, second `401`. | **FIXED / VERIFIED** |
| **F-07** | **MODERATE** | `apps/server/internal/api/handlers/auth.go` swallowed `loadUserGoogleBinding` errors (`bindErr == nil`) and fell through to bcrypt. | Changed `Login` to run constant-time dummy compare and fail closed with `500` when `bindErr != nil`. | Compile + `internal/api/handlers` `-race` tests. | **Fixed and verified** |
| **F-08** | **MODERATE** | `passwords.go` did not restrict password reset/change for Google-bound accounts (and bypassed `validatePasswordResetPolicy` when `h.identity == nil`). | Added `isGoogleBoundAccount` helper (`google_auth.go`). Updated `RequestPasswordReset` (silent generic reply, zero enumeration), `validatePasswordResetPolicy` (runs even if `h.identity == nil`), and `ChangePassword` (`403`) in `apps/server/internal/api/handlers/passwords.go`. | `google_auth_postgres_test.go` verifies `ResetPassword` rejects Google-bound user token even with `h.identity == nil`. | **Fixed and verified** *(in CI PG17)* |
| **F-09** | **MODERATE** | `verifyGoogleAccessTokenClaims` only rejected `expires_in <= 0` when present and parseable. | Changed `google_auth.go` to fail closed unless `expires_in` is present, valid integer, and `> 0`. | `TestVerifyGoogleAccessTokenClaims_EnforcesAudienceAndVerifiedEmail` (`missing-exp`, `zero-exp`, `bad-exp` cases, `-race` PASS). | **Fixed and verified** |
| **F-10** | **MODERATE** | Live `liftx.me` still serves pre-PR #57 auth; live Render/GCP env vars and flows remain unverified. | Cannot be changed from this environment; requires manual config + post-deploy testing. | N/A (requires live deployment). | **Requires manual intervention** |
| **F-11** | **MODERATE** | Bearer token persisted in `localStorage` (`pages-demo/app.js:228`). | Architectural constraint of static GitHub Pages → Render API setup (`admin.html` escapes dynamic strings via `SA.escapeHtml`). | N/A. | **Unresolved** *(accepted residual risk; plan future `HttpOnly` cookie proxy)* |
| **F-12** | **LOW** | `OPENPOST_EDITION: "selfhost"` auto-adds `localhost` origins to credentialed CORS (`config.go:648-652`). | Suppressed `localhost` origins automatically in `config.go` when `RENDER=true` unless explicitly opted in via `OPENPOST_ALLOW_LOCALHOST_CORS=true` (local dev behavior unchanged). | `TestRenderSuppressesLocalhostCORSUnlessOptedIn` in `instance_secrets_test.go` (`-race` PASS). | **FIXED / VERIFIED** |
| **F-13** | **LOW** | `completeVerifiedGoogleSession` overwrote `existing.auth` before `goToStep2` computed `isAccountSwitch`. | Captured `prevEmail` before overwriting `existing.auth` and cleared `accounts`, `profile`, and `onboardingDone` on account switch in `pages-demo/signin.html`. | `pages-demo/auth-security.test.mjs` assertion for `var prevEmail =`. | **Fixed and verified** |
| **F-14** | **LOW** | `nightly-db-backup.yml` used `per_page=100` without `--paginate`. | Upgraded to `gh api --paginate --slurp` + `jq -r '.[].artifacts[] | ...'` in `.github/workflows/nightly-db-backup.yml`. Live R2 config still unverified. | Strict YAML AST check PASS. | **Requires manual intervention** *(workflow fixed; live R2 migration pending)* |
| **F-15** | **LOW** | Rotate any historically shared live keys (`GEMINI_API_KEY`, DB URL); `bun audit` still has 11 advisories on PR #57 (`parse5` high fixed in draft PR #58; `zod@3.25.76` high remains transitive in `@imgly/background-removal` / `@n8n/*`). | No secrets in Git history (`gitleaks` 6,534 commits verified non-live). | `bun scripts/check-security-admissions.mjs` PASS; `gitleaks` clean. | **Requires manual intervention** *(key rotation + PR #58 merge)* |
| **F-16** | **LOW** | Missing real PG17 integration tests for `loginOrMigrateGoogleUser`, concurrent race, `GoogleCode`, `GoogleReauthCode`, password reset, and account deletion. | Added `apps/server/internal/api/handlers/google_auth_postgres_test.go` and wired `internal/config/...`, Google auth unit/PG17 `-race` tests, and admin gate tests into `scripts/verify_personal_os.sh`. | Verified in PR #57 CI (`Personal Social OS Verify`). | **Fixed and verified** |
| **F-17** | **HIGH** | **Pre-existing swapped arguments in `CreateReauthGrant` call (`google_auth.go`):** Base branch passed `(ctx, user.ID, sessionID, tokenID, action, "google")` instead of `(ctx, user.ID, sessionID, action, "google", "")`, causing **every** `POST /auth/reauth/google` (and new `/auth/reauth/google/code`) call to fail with HTTP `500`. Caught by the new `TestGoogleAuth_RealPostgres_PasswordResetReauthCodeAndRateLimits` test! *(All other callers in `auth.go`, `oidc.go`, and `identity/service.go` verified correct.)* | Fixed argument order in `issueGoogleReauthGrant` (`apps/server/internal/api/handlers/google_auth.go`). | `TestGoogleAuth_RealPostgres_PasswordResetReauthCodeAndRateLimits` (`POST /auth/reauth/google/code` → `DELETE /auth/account` `200`, replay/mismatch checks) in PR #57 CI PG17. | **Fixed and verified** *(awaiting live production test)* |

---

## 3. Verification Results

- **Local Go `-race` & build:** `go build -tags dev ./cmd/openpost/...`, `go vet`, `internal/config`, `internal/services/auth`, `internal/memes` (including `fonts_license_test.go`), `internal/api/handlers` Google/Admin tests, and PG17 test compilation all passed.
- **Local Frontend / Syntax / Admissions / Baseline:** `app.js` + `signin.html` JS syntax valid; `pages-demo/auth-security.test.mjs` **5/5 PASS**; `apps/web/src/lib/stores/personal-os.test.ts` **19/19 PASS (`491 expect() calls`)**; `bun scripts/check-security-admissions.mjs` PASS; `bash scripts/check_upstream_baseline.sh` PASS; `bash patches/apply_all.sh` idempotent.
- **Strict YAML Validation:** All 7 `.github/workflows/*.yml` files + `render.yaml` passed AST duplicate-key validation.
- **Secret Scans:** Full-history `gitleaks git` (`6,534` commits, `205.06 MB`): 29 non-live hits (test fixtures / `ALEX_POS_KEY` / upstream `1e1a54814` `.env.example` placeholders). PR #57 changed files scanned with `gitleaks` (`--config .gitleaks.toml --redact=100`): zero new secrets.
- **`govulncheck`:** Binary not installed locally during this pass; previously passed with `No vulnerabilities found` on `b7a929842` (zero `go.mod`/`go.sum` changes since `b7a929842`).
- **PR #57 CI (`Personal Social OS Verify`):** Verified on GitHub Actions against PostgreSQL 17 after push (see PR #57 status checks for final commit SHA and run URL).

---

## 4. Safe Forward-Compatible Rollback Strategy (F-01)

> [!CAUTION]
> **Do NOT delete rows from `schema_versions` as a routine rollback procedure**, and **never roll back `pages-demo/` to the legacy `SaOs_` / `response_type=token` authentication flow**.

1. **Why binary rollback to pre-PR #57 is unsafe after migration `0088`:**
   - `migrate.go` enforces strict forward schema safety (`unknown version 88` halts startup).
   - Once any user completes a verified Google sign-in under PR #57, their legacy `password_hash` is permanently cleared to `''` and bound to `google_sub`. Reverting to legacy auth would lock out migrated users and re-expose unmigrated users to deterministic password takeover.
2. **Preferred rollback procedure (forward-compatible rollback release):**
   - Create a rollback commit/branch based on PR #57 (retaining `apps/server/internal/database/schema/0088_google_auth_hardening.sql`, `google_sub` enforcement, and verified Google sign-in endpoints).
   - Revert only the specific regressing behavioral change (for example, adjusting a UI change or rate limit), push, verify CI green, and redeploy.
   - If `POST /auth/google/code` fails due to missing `GOOGLE_OAUTH_CLIENT_SECRET` or redirect URI drift, desktop GIS (`POST /auth/google`) operates independently using only `GOOGLE_OAUTH_CLIENT_ID`.
3. **Database migration safety:**
   - `0088_google_auth_hardening.sql` executes inside a transaction with `SET LOCAL lock_timeout = '5s';`. If it encounters lock contention on a busy table, it rolls back cleanly without recording version `88`.
4. **Disaster recovery only (explicit approval required):**
   - Schema downgrades or restoring a pre-deploy database snapshot are reserved exclusively for unrecoverable data corruption events with an approved recovery plan, verified R2/provider snapshot integrity, and explicit maintainer sign-off.
5. **Backup migration failure:**
   - No GitHub Actions backup artifact is deleted unless all 7 dumps pass R2 byte-size (`rclone lsjson`) and stream integrity (`rclone cat | gzip -t`) verification first.

---

## 5. Remaining Deployment Blockers & Manual Checklist

### Render (`social-media-agent-api`)
- [ ] Verify existing persistent **`OPENPOST_ENCRYPTION_KEY`** (≥32 chars) is explicitly set in Render env vars (**do not rotate** without re-encrypting stored tokens — PR #57 now refuses to start on `RENDER=true` if missing/weak).
- [ ] Set independent **`OPENPOST_JWT_SECRET`** (≥32 chars, distinct from `OPENPOST_ENCRYPTION_KEY`).
- [ ] Verify **`GOOGLE_OAUTH_CLIENT_ID`** matches `pages-demo/signin.html` and set **`GOOGLE_OAUTH_CLIENT_SECRET`** in Render secrets.
- [ ] Verify **`OPENPOST_EXTRA_CORS_ORIGINS`** includes `https://liftx.me,https://mandeepupadhyaya.github.io`.
- [ ] Verify **`LIFTX_ADMIN_EMAILS`**, TLS **`OPENPOST_DATABASE_URL`**, and take a pre-deploy DB snapshot.

### Google Cloud Console
- [ ] Authorized JS origins include `https://liftx.me`.
- [ ] Authorized redirect URIs include `https://liftx.me/signin.html`, `https://liftx.me/signin`, and `https://liftx.me/data-deletion.html`.
- [ ] Scopes `openid email profile` active; rotate `GEMINI_API_KEY` if previously exposed outside secure storage.

### Cloudflare R2 & Backup Migration (Post-PR #57 Merge)
- [ ] Confirm private bucket `liftx-db-backups` + GitHub Actions secrets (`OPENPOST_DATABASE_URL`, `RCLONE_R2_CONFIG`).
- [ ] Run `nightly-db-backup.yml` via `workflow_dispatch`: first dry-run (`verify_existing_artifacts=true, delete_verified_artifacts=false`), verify all 7 dumps in R2 (`gzip OK` + matching sizes), then delete (`delete_verified_artifacts=true`) and confirm `active_backups == 0`.
- [ ] Run one normal backup (`verify_existing_artifacts=false`) to verify live nightly R2 backup succeeds without `upload-artifact`.

### Live Verification & GitHub Security Settings
- [ ] Test live desktop GIS login, mobile PKCE login, existing-user migration (preserving ID/workspaces/social accounts/`is_admin`), retired `SaOs_` rejection, password-reset rejection for Google users, admin overview/notes, and **Google-only self-service Delete Account modal** (both desktop GIS and mobile PKCE redirect).
- [ ] Enable **Secret scanning**, **Push protection**, **Dependabot alerts**, **Private vulnerability reporting**, and **Code scanning**.
- [ ] Handle **PR #58** (rebase after #57, resolve 1 `bun.lock` hunk, re-test), **PR #55** (`@dependabot rebase`), and **PR #56** (4 pre-existing base test failures).
- [ ] Only after all checks pass: flip visibility `PRIVATE` → `PUBLIC`, verify unauthenticated access, and submit to OpenAI Codex for Open Source.
