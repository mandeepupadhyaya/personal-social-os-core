# Third-Party Notices Addendum & AGPL-3.0 Provenance Notes

This addendum documents license compliance, upstream provenance, and architectural reference boundaries for **Personal Social OS** (`mandeepupadhyaya/personal-social-os-core`).

## 1. Upstream Base: OpenPost (AGPL-3.0)

- **Upstream Project**: [OpenPost](https://github.com/getopenpost/openpost) (`v9.1.1`)
- **License**: GNU Affero General Public License v3.0 (`AGPL-3.0`)
- **Compliance & Provenance**:
  - `mandeepupadhyaya/personal-social-os-core` is a derivative fork of OpenPost and retains the full `AGPL-3.0` license, copyright notices, and `apps/server` (Go) + `apps/web` (SvelteKit) + `apps/cli` (Go/Cobra) architecture.
  - All Personal Social OS additions (migrations `0074`–`0078`, `internal/ai/gemini.go`, `internal/services/personalos/*`, `internal/api/handlers/personal_os*.go`, `apps/cli/internal/commands/personal_os*.go`, `apps/web/src/lib/*/personal-os*`, and `tests/app/personal-os.spec.ts`) are authored as part of this AGPL-3.0 codebase and must remain available under AGPL-3.0 whenever the service is made accessible over a network.
  - All original OpenPost license headers, `LICENSE`, and third-party dependency notices remain unmodified.

## 2. Reference Architecture Inspiration Boundaries (`docs/REFERENCE-FEATURE-ADOPTION.md`)

During planning (`mandeepupadhyaya/personal-social-os`), three external open-source projects were reviewed strictly as **functional/architectural references** (never vendored or copy-pasted):

- **SimplePost**: Referenced only for personal-first workflow concepts (human approval by default, authentic media preflight, cadence skip-as-valid-outcome). Implemented clean-room in Go stdlib under `internal/services/personalos/`.
- **Mixpost Lite**: Referenced only for reusable templates, hashtag groups, and content-pillar concepts. Implemented clean-room in Go + PostgreSQL (`0078_personal_os_templates_pillars_and_autopilot.sql`, `templates_and_pillars.go`).
- **Shoutrrr**: Referenced only for notification channel abstraction patterns. Implemented clean-room in Go stdlib (`notifications.go`) with secret-redaction and quiet-hours enforcement; no Shoutrrr source code is vendored.

## 3. Optional Third-Party AI Service: Google Gemini API

- **Integration**: `apps/server/internal/ai/gemini.go` calls the official Gemini REST API using Go's `net/http` standard library only when `GEMINI_API_KEY` is configured and enabled in `personal_os_workspace_policies`.
- **Fallback**: When disabled, unconfigured, or unreachable, the service degrades deterministically (`execution_mode = 'deterministic_fallback'`) without blocking publishing workflows or fabricating facts/media.
- **No Unofficial Scrapers**: Analytics (`personal_os_official_analytics`) and recommendations (`recommendations.go`) strictly enforce `source = 'official_api'`; no third-party scraping libraries or unofficial platform clients are included.

## 4. Bundled Assets Requiring Redistribution Review (Inherited from Upstream)

The following four font binaries under `apps/server/internal/memes/catalog/fonts/` were inherited unchanged from upstream OpenPost (`v9.1.1`) and carry proprietary copyright/EULA headers without a separate open-source font license file in this repository:

- `Impact.ttf` — Monotype Corporation (`NOTIFICATION OF LICENSE AGREEMENT`)
- `Segoe UI Bold.ttf` — Microsoft Corporation (`© 2006 Microsoft Corporation. All Rights Reserved.`)
- `Tahoma-Bold.ttf` — Microsoft Corporation (`© 2004 Microsoft Corporation. All rights reserved.`)
- `HG-Mincho-B.ttc` — Ricoh Company, Ltd. / Ryobi Imagix Co. (`(C) 1997 RICOH COMPANY,LTD.`)

Because `apps/server/internal/memes/catalog/fonts/fonts.go` embeds `*.ttf` and `*.ttc` into the Go server binary, redistributors and maintainers should confirm licensing rights or replace these four files with SIL OFL-licensed equivalents before public redistribution. Meme template images in `apps/server/internal/memes/catalog/templates/` remain subject to upstream's disclaimer in `licenses/README.md`.
