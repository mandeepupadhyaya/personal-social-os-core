# Provider App-Review, Public-Media & Stage 1 Upstream Checklist

Aligned directly with `mandeepupadhyaya/personal-social-os-core` (`mandeepupadhyaya-social-os-project-foundation`) and verified against `apps/server/internal/platform/*.go` and `apps/server/internal/capabilities/capabilities.go`.

## 1. Stage 1 Upstream Remote & Branch Safety Checks

Run these commands locally before cutting any release or syncing upstream OpenPost changes:

```bash
git remote -v
# Ensure origin -> https://github.com/mandeepupadhyaya/personal-social-os-core.git
# Add upstream if missing:
git remote add upstream https://github.com/openpost-dev/openpost.git
git fetch upstream --tags

# Verify active branch and clean working tree before rebase/merge:
git status --short --branch
git log --oneline -n 5
```

- Keep all Personal Social OS additions isolated in `0074`–`0078` SQL migrations, `internal/ai/gemini.go`, `internal/services/personalos/`, `internal/api/handlers/personal_os*.go`, `apps/cli/internal/commands/personal_os*.go`, and `apps/web/src/lib/*/personal-os*` to minimize merge conflicts on upstream pulls.

## 2. Public-Media HTTPS Fetchability Requirements

| Platform | Public HTTPS Media URL Required? | Exact Capability Flags in `capabilities.go` | Operational Requirement |
| :--- | :--- | :--- | :--- |
| **Instagram** | **Yes (all media profiles)** | `RequiresPublicMedia: true`, `RequiresPublicURL: true`, `RequiresHTTPSFetchable: true` | Serve original media over a valid TLS HTTPS URL (no localhost/private IPs; Meta crawler must receive `200 OK` with exact `Content-Type` and `Content-Length`). |
| **Facebook Pages** | **Yes (Image, Carousel, Story, ShortVideo)** | `RequiresPublicMedia: true`, `RequiresPublicURL: true`, `RequiresHTTPSFetchable: true` (LongVideo uses `rupload.facebook.com`) | Same public HTTPS reachability requirement as Instagram; verify signed URL TTL exceeds publish + retry window. |
| **Threads** | **Yes (media/carousel/video)** | `RequiresPublicMedia: true`, `RequiresPublicURL: true`, `RequiresHTTPSFetchable: true` | Text-only (`<= 500` chars) works without media hosting; any image/video requires public HTTPS URL. |
| **X (Twitter)** | **No** | Direct chunked/simple `UploadMedia` | Binary uploaded directly to X media API; no public URL required. |
| **LinkedIn** | **No** | Direct `/rest/images`, video, document upload | Binary uploaded directly to LinkedIn; no public URL required. |

## 3. Per-Platform OAuth Scopes & App-Review Checklist

### Instagram (`internal/platform/instagram.go`, `instagram_login.go`)
- [ ] Account converted to **Instagram Business** or **Creator** (`ErrInstagramLoginProfessionalAccount` blocks personal accounts).
- [ ] Choose login track:
  - **Facebook Login**: `business_management`, `instagram_basic`, `instagram_content_publish`, `instagram_manage_comments`, `instagram_manage_messages`, `instagram_manage_insights`, `pages_show_list`, `pages_read_engagement`, `pages_read_user_content`, `pages_manage_metadata`.
  - **Instagram Login**: `instagram_business_basic`, `instagram_business_content_publish`, `instagram_business_manage_comments`, `instagram_business_manage_messages`, `instagram_business_manage_insights`.
- [ ] **App Review**: Required for Advanced Access (including Stories where `RequiresAppReview: true`). Record screencast demonstrating human-approved authentic media publishing, OAuth consent, and disconnect/revocation.
- [ ] Confirm **Authentic-Media Preflight** blocks text-only posts and synthetic AI images before calling Meta Graph API.

### Facebook Pages (`internal/platform/facebook.go`)
- [ ] User holds admin/editor permissions on at least one manageable Facebook Page (`ErrNoFacebookPages`).
- [ ] Scopes configured on Meta Graph `v25.0`: `business_management`, `pages_show_list`, `pages_read_engagement`, `pages_read_user_content`, `pages_manage_engagement`, `pages_manage_metadata`, `pages_manage_posts`, `pages_messaging`.
- [ ] **App Review**: Submit screencast for `pages_manage_posts` and Stories (`RequiresAppReview: true`) if moving beyond Dev Mode / App Roles.

### Threads (`internal/platform/threads.go`)
- [ ] Threads API product enabled in Meta App Dashboard.
- [ ] Scopes: `threads_basic`, `threads_content_publish`, `threads_read_replies`, `threads_manage_mentions`, `threads_manage_replies`, `threads_manage_insights`, `threads_location_tagging`.
- [ ] Verify token refresh job runs before 60-day long-lived token expiry and alert threshold triggers via `EvaluateProviderHealth`.

### X / Twitter (`internal/platform/x.go`)
- [ ] Developer Portal app configured with **OAuth 1.0a** (`Read and Write` permissions) and callback URL registered.
- [ ] Verify subscription tier (`Basic` / `Premium` / `PremiumPlus`) matches expected character and video limits.
- [ ] Confirm `uncertain_timeout` deliveries never auto-retry without manual verification to prevent duplicate tweets.

### LinkedIn (`internal/platform/linkedin.go`)
- [ ] Base scopes enabled: `openid`, `profile` (or `r_basicprofile` in `community_management` mode), `w_member_social`.
- [ ] Optional analytics/org scopes requested only if needed: `r_member_profileAnalytics`, `r_member_postAnalytics`, `rw_organization_admin`, `w_organization_social`, `r_organization_social`.
- [ ] Verify Community Management API approval if publishing to organization pages (`urn:li:organization:...`).
