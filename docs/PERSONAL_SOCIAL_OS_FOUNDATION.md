# Personal Social OS Foundation

This private repository is based on OpenPost and starts with its existing SvelteKit, Go and Expo applications. The upstream architecture remains the source of truth for connected accounts, platform capabilities, content variants, media storage, scheduling, approval, delivery, retries and analytics.

## Product boundaries

- Personal use comes first; multi-user SaaS, billing and UI redesign are deferred.
- The existing OpenPost interface stays in place initially.
- Use official platform APIs only. Platform account types, scopes, app review, media rules and rate limits must be validated before enabling a destination.
- One source draft may have independently editable destination variants. Reuse an approved original asset only where the target platform accepts it.
- AI may help with captions and drafts. It must not invent personal experiences or generate artificial images for ordinary personal posts.
- Human approval is required before publishing by default. Each platform and publishing mode needs its own disable control; a global pause stops all automation.
- Instagram is blocked when no suitable approved user-provided visual exists. Text-only publishing is allowed only when the relevant platform supports it.

## Working method

1. Audit existing OpenPost capability before adding any replacement implementation.
2. Add changes through focused branches, tests and platform-specific preflight checks.
3. Record source, model and approval history for AI-assisted drafts.
4. Treat uncertain external writes as reconciliation work, not an automatic retry.

## Deferred extensions

Cross-platform reposting policies, Gemini provider integration, advanced analytics and the engagement/comment assistant are extensions after the base workflow is verified. The engagement assistant must remain review-first, low-volume, API-gated and independently pausable.

## Licensing

OpenPost is AGPL-3.0-only. Preserve its licence and notices. A future network-hosted version must meet the AGPL source-availability obligations.
