<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./pages-demo/liftx-logo-dark.png">
    <img src="./pages-demo/liftx-logo.png" alt="LIFTX" width="180">
  </picture>
</p>

<h3 align="center">LIFTX — Multi-Platform Publishing Studio &amp; Personal Social OS</h3>

<p align="center">
  Publish once, everywhere across <strong>L</strong>inkedIn, <strong>I</strong>nstagram, <strong>F</strong>acebook, <strong>T</strong>hreads, and <strong>X</strong>.<br>
  Calm editorial workspace · Official OAuth 2.0 · Azure Key Vault KMS Envelope Encryption
</p>

<p align="center">
  <strong>Live App:</strong> <code>liftx.me</code> ·
  <strong>Data Security:</strong> <code>liftx.me/security.html</code> ·
  <strong>Privacy Policy:</strong> <code>liftx.me/privacy.html</code>
</p>

---

## What LIFTX Does

- **5 Official OAuth 2.0 Channels:** Connect LinkedIn, Instagram, Facebook, Threads, and X directly through each platform's official authorization screen — LIFTX never asks for, sees, or stores your social media passwords.
- **Realistic Native Previews & Instagram Crop Check:** Preview LinkedIn, X (including multi-post Thread Mode), Instagram, Threads, and Facebook cards before publishing, with live `1:1`, `4:5`, and `1.91:1` Instagram aspect-ratio verification.
- **Niche + Portfolio AI Adaptation:** Adapt a single master draft into platform-native captions with multi-provider failover (**Google Gemini** → **Groq** → deterministic formatter), 10-minute deduplication caching, and per-workspace rate guards. Uses 100% niche rules for posts 1–5, then blends 75% niche + 25% top-performing past posts from post 6 onward.
- **Visual Scheduling & Calendar:** Month, Week, and List queue views with optimal posting windows and human-in-the-loop approval before publishing.
- **Unified Portfolio Analytics:** Track views, reach, engagement, and follower growth across connected accounts with an interactive hover/touch crosshair chart (`All / Views / Engagement`).
- **Cloud-Synced Workspace:** Drafts, templates, preferences, notifications, and audit history persist in PostgreSQL (`GET/PUT /api/v1/personal-os/workspace-state`) rather than browser `localStorage`, keeping your workspace synced across devices.

---

## Security & Token Architecture

LIFTX is built with defense-in-depth and least-privilege controls:

- **Per-Token Envelope Encryption (Microsoft Azure Key Vault):** Every connected OAuth access and refresh token is encrypted individually with a unique 256-bit **AES-256-GCM** data key wrapped by an **RSA-2048** master key inside Microsoft Azure Key Vault (`RSA-OAEP-256`, `apps/server/internal/services/crypto/azure_keyvault.go`). The master key never leaves Azure Key Vault.
- **Least-Privilege KMS IAM:** The backend authenticates via a dedicated Entra service principal restricted strictly to **`Key Vault Crypto Service Encryption User`** (wrap/unwrap only — cannot export keys, delete keys, or read vault secrets).
- **Real Upstream Revocation on Disconnect:** Clicking **Disconnect** calls `DELETE /api/v1/accounts/{id}/grant` to revoke the OAuth grant upstream with the platform and wipe the encrypted token from PostgreSQL.
- **Multi-Layer Owner Admin Lock:** `GET /api/v1/personal-os/admin/overview` enforces three independent server-side gates (human web session only, PostgreSQL `users.is_admin = true`, and fail-closed `LIFTX_ADMIN_EMAILS` env allowlist) with `Cache-Control: no-store` and zero token/secret exposure.
- **Zero Secrets in Git or Frontend:** All production secrets live exclusively in encrypted backend environment variables and Azure Key Vault.

See the full public overview at `liftx.me/security.html` (`./pages-demo/security.html`).

---

## Architecture & Cloud Stack

| Layer | Technology | Role |
| :--- | :--- | :--- |
| **Frontend (`pages-demo/`)** | Vanilla HTML / CSS / JS on GitHub Pages | Calm Cobalt/Sky Blue editorial UI served at `liftx.me` |
| **Backend (`apps/server/`)** | Go + Huma v2 + Docker on Render | REST API, OAuth 2.0 flows, scheduling, analytics & AI failover |
| **Database** | Neon Serverless PostgreSQL | Users, sessions, encrypted OAuth grants, publications & cloud workspace state |
| **Media Storage & Edge** | Cloudflare R2 & Cloudflare Workers | Zero-egress S3-compatible media storage + health keep-alive |
| **Key Management (KMS)** | Microsoft Azure Key Vault | Non-exportable RSA-2048 master key for per-token envelope encryption |
| **Sign-In & AI** | Google OAuth 2.0, Gemini API, Groq API | Workspace authentication + multi-provider AI variant generation |

---

## Repository Structure

```text
pages-demo/                                  # LIFTX frontend (deployed to liftx.me)
  index.html                                 # Landing page + live studio preview
  signin.html                                # Google OAuth & email sign-in
  setup.html                                 # Account onboarding & OAuth connect
  workspace.html                             # Main LIFTX Dashboard, Composer, Calendar & Library
  admin.html                                 # Locked-down owner Admin Overview
  security.html                              # Public Data Security & Architecture page
  privacy.html / terms.html / data-deletion.html
apps/server/                                 # Go backend API (deployed via Docker on Render)
  internal/services/crypto/azure_keyvault.go # Azure Key Vault RSA-OAEP-256 envelope encryption
  internal/ai/failover.go                    # Gemini -> Groq -> deterministic AI failover
  internal/services/personalos/              # Cloud workspace state & owner admin queries
  internal/api/handlers/personal_os*.go      # Personal Social OS & admin HTTP endpoints
  internal/platform/                         # Official LinkedIn, Meta (IG/FB/Threads) & X APIs
```

---

## Local Development Setup

### Prerequisites

- **Go** (`go.mod` version in `apps/server/go.mod`, currently Go 1.27+)
- **Bun** (for workspace checks, SvelteKit `apps/web`, and unit tests)
- **Node.js 22+** (for `pages-demo/` smoke checks and Cloudflare Worker tests)
- **PostgreSQL 17+** (for server runtime and PostgreSQL integration tests)
- **ffmpeg** (optional; required only for media processing and full baseline handler tests)

### Quick Start

```bash
git clone https://github.com/mandeepupadhyaya/personal-social-os-core.git
cd personal-social-os-core

# 1. Copy environment template (never commit .env)
cp .env.example .env

# 2. Run the Go backend API in dev mode
cd apps/server
go build -tags dev ./cmd/openpost
go run -tags dev ./cmd/openpost

# 3. Run the static LIFTX frontend locally (from repo root)
python3 -m http.server 8081 --directory pages-demo
```

## Running Tests & Checks

```bash
# Backend unit tests (crypto, AI failover, admin auth, Personal Social OS)
cd apps/server
go test ./internal/services/crypto/... ./internal/ai/... ./internal/services/personalos/...
go test ./internal/api/handlers -run "TestAdmin|TestHandleGetAdminOverview|TestAzureKeyVault|TestFailover"

# CLI build & tests
cd ../cli
go test ./internal/commands/...

# Cloudflare Edge Router tests & Personal Social OS baseline check (from repo root)
cd ../..
node --test deploy/cloudflare/liftx-edge-router/worker.test.mjs
bash scripts/check_upstream_baseline.sh
```

## Environment Variables & Credential Storage

Copy [`.env.example`](./.env.example) (or [`apps/server/.env.example`](./apps/server/.env.example)) for local development. Store credentials strictly outside Git:

| Scope | Variables | Recommended Storage |
| :--- | :--- | :--- |
| **Core & Database** | `OPENPOST_DATABASE_URL`, `OPENPOST_APP_URL`, `OPENPOST_JWT_SECRET`, `OPENPOST_ENCRYPTION_KEY`, `OPENPOST_MEDIA_PATH` | Ignored local `.env`; host secrets manager (e.g. Render env vars) in production |
| **Object Storage (S3/R2)** | `OPENPOST_STORAGE_DRIVER`, `OPENPOST_S3_ENDPOINT`, `OPENPOST_S3_REGION`, `OPENPOST_S3_BUCKET`, `OPENPOST_S3_ACCESS_KEY_ID`, `OPENPOST_S3_SECRET_ACCESS_KEY`, `OPENPOST_S3_PUBLIC_BASE_URL` | Host secrets manager |
| **Social Platform OAuth** | `X_CLIENT_ID`, `X_CLIENT_SECRET`, `X_REDIRECT_URI`, `LINKEDIN_CLIENT_ID`, `LINKEDIN_CLIENT_SECRET`, `LINKEDIN_REDIRECT_URI`, `THREADS_CLIENT_ID`, `THREADS_CLIENT_SECRET`, `THREADS_REDIRECT_URI`, `OPENPOST_PROVIDER_APPS` | Host secrets manager |
| **Google Sign-In & Admin** | `GOOGLE_OAUTH_CLIENT_ID` (public ID), `GOOGLE_OAUTH_CLIENT_SECRET`, `LIFTX_ADMIN_EMAILS`, `LIFTX_FEEDBACK_WEBHOOK_URL` | Host env vars / secrets manager |
| **AI Providers (optional)** | `PERSONAL_OS_AI_PROVIDER`, `GEMINI_API_KEY`, `GEMINI_MODEL`, `GROQ_API_KEY`, `GROQ_MODEL`, `MISTRAL_API_KEY`, `OPENROUTER_API_KEY`, `PERSONAL_OS_OPENAI_API_KEY` | Host secrets manager |
| **External KMS / Vault (optional)** | `AZURE_KEYVAULT_URL`, `AZURE_KEYVAULT_KEY_NAME`, `AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, `AZURE_CLIENT_SECRET` (or `GCP_KMS_*` / `INFISICAL_*`) | Host secrets manager with least-privilege IAM |
| **CI Backup Automation** | `OPENPOST_DATABASE_URL`, `RCLONE_R2_CONFIG` | GitHub Actions Secrets (upload to private R2 only; never Artifacts) |

> Set a dedicated `OPENPOST_JWT_SECRET` in production rather than relying on derivation from `OPENPOST_ENCRYPTION_KEY`.

## Deployment

- **Backend API (Docker / Render):** Uses root [`Dockerfile`](./Dockerfile) and [`render.yaml`](./render.yaml). Configure all `sync: false` environment variables in your host's secrets manager.
- **Frontend (`pages-demo/`):** Served statically (e.g. GitHub Pages) behind the optional Cloudflare Worker edge router in [`deploy/cloudflare/liftx-edge-router/`](./deploy/cloudflare/liftx-edge-router/README.md).
- **Self-Hosting Compose / Other Targets:** See `docker-compose.yml` and `deploy/` (`casaos`, `cloudflare`, `coolify`, `docker`, `dockge`, `dokploy`, `portainer`, `umbrel`, `zimaos`).

---

## Contributing & Security

- Read [`.github/CONTRIBUTING.md`](./.github/CONTRIBUTING.md) and our [`CODE_OF_CONDUCT.md`](./CODE_OF_CONDUCT.md) before opening a pull request.
- Report vulnerabilities privately following [`.github/SECURITY.md`](./.github/SECURITY.md) — never open a public issue for security reports.

---

## License & Upstream Attribution

LIFTX / Personal Social OS is built on a derivative fork of **[OpenPost](https://github.com/getopenpost/openpost)** (`v9.1.1`) and is licensed under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](./LICENSE)**.

- All modifications and additions in this repository remain licensed under AGPL-3.0 (including Section 13 remote network interaction).
- See [`./THIRD_PARTY_NOTICES_ADDENDUM.md`](./THIRD_PARTY_NOTICES_ADDENDUM.md) and [`./licenses/README.md`](./licenses/README.md) for third-party dependency licenses, provenance notes, and redistribution notices.
