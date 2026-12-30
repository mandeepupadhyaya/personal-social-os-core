# Security Policy

## Supported Versions

Security patches are provided on the repository's default branch.

| Version | Supported |
| --- | --- |
| Default branch (latest) | Yes |
| Older commits / tags | No |

We recommend deploying the latest patched version and keeping dependencies updated.

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.

Instead, report vulnerabilities privately using either:

1. **GitHub Private Vulnerability Reporting** on `mandeepupadhyaya/personal-social-os-core` (Security tab → *Report a vulnerability*), or
2. Email at `support@liftx.me` with `[SECURITY]` in the subject line.

For vulnerabilities specific to upstream **OpenPost** (outside this fork's modifications), you may also notify the upstream OpenPost maintainers per `https://github.com/getopenpost/openpost/security`.

Please include:

- Description of the vulnerability and affected component/file
- Steps to reproduce or proof of concept
- Potential impact
- Any suggested fix, if available

## Security Best Practices for Self-Hosters

### Secrets Management

- Never commit `.env` files, private keys, certificates, `rclone.conf`, or database dumps to version control.
- Store secrets in an ignored local `.env` (development), your hosting provider's secrets manager (production), or GitHub Actions Secrets (CI/CD).
- Generate strong, independent random secrets for `OPENPOST_JWT_SECRET` and `OPENPOST_ENCRYPTION_KEY` (e.g. `openssl rand -base64 32`). Do not rely on deriving `OPENPOST_JWT_SECRET` from `OPENPOST_ENCRYPTION_KEY` in production.
- Never upload production database dumps as GitHub Actions Artifacts in a public repository — store backups strictly in private encrypted object storage (e.g. Cloudflare R2).
- Restrict `LIFTX_ADMIN_EMAILS` strictly to verified administrator email addresses (fails closed when unset).
- Use least-privilege IAM roles when enabling Azure Key Vault, GCP KMS, or Infisical envelope encryption.
- Rotate any credential immediately if it may have been exposed.

### Network Security

- Run behind a reverse proxy with TLS.
- Configure a proper firewall.
- Do not expose the OpenPost port directly to the internet unless that is part of your deliberate reverse-proxy setup.
- For Threads media publishing, confirm that Meta can reach the public media endpoint.
- Use HTTPS before configuring production OAuth callbacks for X, Mastodon, LinkedIn, Threads, Facebook, Instagram, TikTok, or YouTube.

### Data Protection

- Back up the database and media directory regularly.
- Back up secrets together with the database and media directory.
- Store backups in a secure location.
- Consider encrypting backups at rest.
- Restrict filesystem permissions on the PostgreSQL data directory (`/data/postgres` in the container image), media folder, generated secrets, and backup artifacts.

### OAuth Provider Security

- Regularly review connected accounts.
- Rotate OAuth tokens and secrets periodically.
- Revoke access for accounts no longer in use.

### Assistant And Automation Access

- Prefer an `mcp:read` token when a client only needs to inspect workspaces, accounts, media, drafts, schedules, or delivery state. The MCP server omits mutation tools for this scope and rejects cached or direct mutation calls.
- Use `mcp:full` only when the client must create drafts or renditions, upload media, schedule, publish, reply, or moderate. OpenPost separates read operations from `execute_operation`, but the MCP client controls whether and when it asks for approval.
- Limit each MCP token to one workspace when possible. Create a separate token per client and revoke it from Settings when the connection is no longer needed.
- Treat API tokens as secrets. OpenPost stores only their hashes and shows the raw value once.
- Connected-provider credentials remain on the OpenPost server and are not returned through MCP responses.

## Security Features in OpenPost

OpenPost includes:

- Encrypted provider access and refresh tokens at rest
- Bcrypt password hashing
- JWT authentication
- Account MFA with TOTP
- WebAuthn passkeys
- OAuth 1.0a for X account connections
- Revocable, expiring API tokens with optional workspace boundaries
- Server-enforced read-only MCP access, separate read and mutation tools, and MCP tool-call audit records
- A self-contained server binary with no required external queue or database service

## Third-Party Dependencies

OpenPost uses Go modules, Bun/npm frontend dependencies, and Docker base images. Keep deployments updated to receive dependency fixes.

## Scope

This policy applies to the OpenPost server, embedded frontend, and OAuth integrations. It does not cover third-party OAuth providers, deployment infrastructure, or external storage services you configure.
