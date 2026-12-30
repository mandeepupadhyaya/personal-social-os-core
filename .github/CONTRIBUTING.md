# Contributing to Personal Social OS (LIFTX)

This repository is a derivative fork of [OpenPost](https://github.com/getopenpost/openpost) (`v9.1.1`) licensed under **AGPL-3.0**.

## Development Setup

```bash
git clone https://github.com/mandeepupadhyaya/personal-social-os-core.git
cd personal-social-os-core
cp .env.example .env
```

The repository supports both:

- **Go backend & CLI** (`apps/server`, `apps/cli`) with PostgreSQL 17+
- **Frontend studio** (`pages-demo/`) and upstream SvelteKit app (`apps/web`, managed with Bun)

Optional: if you use Devenv, `direnv allow && devenv shell -- setup` mirrors the upstream toolchain.

## Commit Conventions

Use [Conventional Commits](https://www.conventionalcommits.org/):

- `fix:` — bug fixes and maintenance changes
- `feat:` — new features
- `docs:` / `chore:` / `refactor:` / `test:` — non-functional changes
- `!` or a `BREAKING CHANGE:` footer — breaking changes

## Testing & Verification Before Opening a Pull Request

Run the checks covering the area you modified:

```bash
# Baseline provenance, secret hygiene, and patch cleanliness
bash scripts/check_upstream_baseline.sh

# Go backend unit tests & dev build
cd apps/server
go build -tags dev ./cmd/openpost
go test ./internal/services/crypto/... ./internal/ai/... ./internal/services/personalos/...

# Go CLI tests
cd ../cli && go test ./internal/commands/...

# Cloudflare Worker edge router tests (from repo root)
cd ../.. && node --test deploy/cloudflare/liftx-edge-router/worker.test.mjs
```

If you have PostgreSQL 17 and Bun workspace dependencies installed, also run:

```bash
OPENPOST_TEST_POSTGRES_URL="postgres://postgres:postgres@127.0.0.1:5432/openpost_test?sslmode=disable" bash scripts/verify_personal_os.sh
```

## Pull Request Guidelines

- Branch from the repository's default branch and open focused, reviewable pull requests.
- Add tests for new behavior and bug fixes; include migration notes for schema changes in `apps/server/internal/database/schema/`.
- Include before/after screenshots for visible UI changes.
- Preserve existing `AGPL-3.0` headers, copyright notices, and third-party attributions (`LICENSE`, `licenses/README.md`, `THIRD_PARTY_NOTICES_ADDENDUM.md`).
- **Never commit** `.env` files, API keys, OAuth secrets, private keys/certificates, database dumps, or personal user data.
- Repository-specific conventions for automated assistants live in [AGENTS.md](../AGENTS.md).
