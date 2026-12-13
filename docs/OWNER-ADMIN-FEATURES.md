# Owner & Admin Control Plane Features

> **Scope:** Private internal operator console, completely invisible to end users. All AI provider routing, model identifiers, credit accounting, and billing controls live exclusively in this control plane.

## 1. Role & Access Separation

- **Owner/Admin Console vs. End-User UI:** Strictly separated routes, RBAC middleware, and API endpoints. End-user workspaces only expose generic product capabilities (e.g., `AI Assistant`, `AI-assisted · text-only`, `Workspace Rules`).
- **Zero Vendor Exposure:** End users never see underlying model vendors, provider names, API keys, prompt routing rules, or fallback chains in UI copy, tooltips, toast notifications, or client-side audit logs.
- **Role Hierarchy:**
  - `Owner`: Full access to AI routing, billing hooks, API key vault, user overrides, and incident controls.
  - `Admin`: User directory management, support overrides, credit adjustments, and audit inspection (no raw secret/key access).
  - `User`: Standard workspace access only.

## 2. User Account Management

- **User Directory:** Searchable, filterable directory of all workspace accounts with signup date, plan tier, last active timestamp, and verification state.
- **Account Status Lifecycle:** Manage account states (`active`, `trial`, `suspended`) with immediate session/token revocation on suspension.
- **Connected Platforms Visibility:** Track connected social platforms count and integration health per user without exposing user private drafts unless explicitly elevated for support.
- **Per-User Overrides:** Grant temporary tier upgrades, custom rate limits, beta feature flags, or dedicated AI routing overrides for individual accounts.

## 3. Owner-Controlled AI Model Assignment

- **Per-User & Per-Tier Model Routing:** Assign specific AI models and providers (e.g., primary fast model for Trial/Creator, higher-reasoning model for Pro or VIP overrides) centrally from the Owner console.
- **Automatic Fallbacks:** Configure ordered fallback chains on provider timeouts, rate limits, or 5xx errors so end users experience uninterrupted adaptation without knowing which provider handled the request.
- **Centralized Guardrails:** Enforce global, non-overridable safety and product policies at the gateway layer:
  - **Text-only adaptation:** AI assists strictly with copy/text variants.
  - **No synthetic image generation:** Image/media generation endpoints remain disabled across all tiers and prompts.

## 4. Credit Usage, Quotas & Cost Controls

- **Per-User Credit Balances:** Track remaining monthly plan credits and top-up/add-on credit balances separately.
- **Monthly Usage Meters:** Real-time visibility into requests, input/output tokens, and credits consumed per user and across the platform.
- **Hard & Soft Spend Caps:**
  - *Soft caps:* Trigger owner alerts and optional user-facing "approaching monthly limit" notices.
  - *Hard caps:* Gracefully block further AI adaptations once quota/spend limits are reached until reset or top-up.
- **Token-to-Credit Accounting:** Server-side conversion table mapping provider token costs to normalized platform credits so pricing stays decoupled from underlying vendor rate changes.
- **Cost Alerts:** Automated threshold notifications (daily/weekly/monthly burn) to the Owner if anomalous usage or provider cost spikes occur.

## 5. Post-Launch Subscription & Billing Architecture

- **Plan Tiers:**
  - **Free Trial:** Time-bounded or credit-capped onboarding tier with core workspace rules and limited AI adaptations.
  - **Creator:** Standard monthly/annual plan with expanded connected platforms and monthly AI credit allowance.
  - **Pro:** Higher credit quotas, priority routing, and advanced scheduling/workflow limits.
- **Add-On Credit Packs:** One-time purchasable credit bundles that roll over or apply after monthly plan credits are exhausted.
- **Payment Provider Hooks:** Webhook-driven integration points for **Stripe** (global) and **Razorpay** (India/INR) handling subscription lifecycle (`created`, `renewed`, `past_due`, `canceled`) and one-time credit pack fulfillment.
- **Feature Gating:** Server-enforced capability flags tied to active subscription state and plan tier.

## 6. Admin Audit & Security

- **Admin Action Logs:** Immutable audit trail recording every Owner/Admin action (actor, target user, action type, before/after state, timestamp, and reason).
- **API Key Isolation:** Provider API keys and webhook secrets stored exclusively in server-side secret management/vaults, never serialized to client bundles or end-user responses.
- **Safe Incident Pause Controls:** One-click circuit breakers to pause AI adaptations globally, disable a specific provider, or freeze outbound publishing during upstream outages or abuse incidents.
