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

## Running Backend Tests Locally

```bash
cd apps/server
go test ./internal/services/crypto/... ./internal/ai/... ./internal/api/handlers -run "TestAdmin|TestHandleGetAdminOverview|TestAzureKeyVault|TestFailover"
```

---

## License & Upstream Attribution

LIFTX is built on a fork of **OpenPost** and is licensed under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](./LICENSE)**.

- All modifications and LIFTX additions in this repository are made available in compliance with AGPL-3.0 (including Section 13 remote network interaction).
- See [`./licenses/README.md`](./licenses/README.md) for third-party dependency licenses and upstream notices.
- To report a security issue privately, follow [`./.github/SECURITY.md`](./.github/SECURITY.md).
