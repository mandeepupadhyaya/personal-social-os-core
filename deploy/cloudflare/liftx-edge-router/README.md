# LIFTX Edge Router (Cloudflare Worker)

Serves **both** the public landing page (`index.html`) and the logged-in dashboard (`workspace.html`) at **`https://liftx.me/`** — the exact pattern used by X, LinkedIn, and Facebook — while adding clean extensionless routes (`/signin`, `/admin`, `/privacy`, `/terms`, `/security`, `/data-deletion`) and security headers.

## How It Works
- **Signed out (`/`):** Serves `index.html` from origin (cacheable, SEO-indexed).
- **Signed in (`/`):** Serves `workspace.html` from origin at `https://liftx.me/` with `Cache-Control: private, no-store, no-cache, must-revalidate` and `X-Robots-Tag: noindex, nofollow`.
- **Signed in (`/?landing=1`):** Escape hatch to view the marketing homepage while logged in.
- **Signed in (`/workspace.html`):** Clean `302` redirect to `/`.
- **Clean routes:** `/signin`, `/setup`, `/admin`, `/privacy`, `/terms`, `/security`, `/data-deletion` rewrite internally to their `.html` files without changing the URL.
- **Cookie check:** Checks `liftx_session` (for future `HttpOnly` backend cookie auth) or the non-secret `liftx_signed_in=1` routing hint cookie set by `pages-demo/app.js`.

## 5-Minute Deployment Steps
1. **Move `liftx.me` DNS to Cloudflare (Free plan):**
   - Add `liftx.me` in Cloudflare Dashboard → copy the 2 assigned Cloudflare nameservers.
   - Replace nameservers in Namecheap → wait for **Active** status.
   - Keep existing DNS records (`CNAME` / `A` / Email Routing) and set `liftx.me` proxy to **Proxied (orange cloud)**.
2. **Deploy the Worker:**
   ```bash
   cd deploy/cloudflare/liftx-edge-router
   npx wrangler login
   npx wrangler deploy
   ```
3. **Attach route** in `wrangler.toml` (uncomment `routes = [{ pattern = "liftx.me/*", zone_name = "liftx.me" }]`) and re-run `npx wrangler deploy`.
4. **Verify:**
   - Logged out `https://liftx.me/` → landing page.
   - Sign in → `https://liftx.me/` → Workspace dashboard (no `/workspace.html`).
   - `https://liftx.me/?landing=1` → landing page while signed in.
   - `https://liftx.me/privacy` → Privacy Policy.
5. *(Optional later)* Set `REDIRECT_HTML_EXTENSIONS = "true"` once all external OAuth callback URLs & links use extensionless paths, and swap `liftx_signed_in` for a real backend-issued `HttpOnly` `liftx_session` cookie.

## Rollback
Remove the `liftx.me/*` Worker route in Cloudflare Dashboard → traffic immediately falls back to GitHub Pages with zero downtime.

## Local Tests
```bash
node --test worker.test.mjs
```
