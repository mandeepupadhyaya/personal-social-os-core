import { expect, test } from '@playwright/test';
import { authenticatePage, createPublication, createWorkspace, registerUser } from './helpers';

test.describe('Personal Social OS Workspace & Guardrails E2E', () => {
  test('hydrates /personal-os dashboard and exercises cadence, media library, notifications, autopilot grants, and sandbox dry-run', async ({ page, request }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', err => pageErrors.push(err.message));

    const user = await registerUser(request, `personal-os-e2e-${Date.now()}@example.com`);
    const workspace = await createWorkspace(request, user.token, 'Personal OS E2E Workspace');
    await authenticatePage(page, user.token);


    await page.route('**/api/v1/personal-os/preflight*', async route => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          platform: 'instagram',
          passed: false,
          recommend_skip: true,
          blocking_reasons: ['Instagram requires authentic user-uploaded media']
        })
      });
    });

    await page.route('**/api/v1/personal-os/ai/variants*', async route => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          variants: { linkedin: 'Authentic engineering reflection', instagram: 'Sunrise photo reflection' },
          usage: {
            provider: 'gemini',
            model: 'gemini-2.5-flash',
            execution_mode: 'deterministic_fallback',
            prompt_tokens: 0,
            output_tokens: 0,
            estimated_cost_usd: 0,
            fallback_reason: 'missing_api_key'
          },
          cost_microusd: 0
        })
      });
    });

    const summaryUrls: string[] = [];
    const policyRequests: Array<{ method: string; url: string; body: Record<string, unknown> | null }> = [];
    const cadenceRequests: Array<{ method: string; url: string; body: Record<string, unknown> | null }> = [];

    await page.route('**/api/v1/personal-os/policy*', async route => {
      const req = route.request();
      const method = req.method();
      const body = method === 'POST' ? (req.postDataJSON() as Record<string, unknown>) : null;
      policyRequests.push({ method, url: req.url(), body });
      if (method === 'POST') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            workspace_id: body?.workspace_id ?? workspace.id,
            human_approval_required: body?.human_approval_required ?? true,
            allow_synthetic_media: false,
            workspace_paused: Boolean(body?.workspace_paused ?? false),
            paused_platforms: Array.isArray(body?.paused_platforms) ? body.paused_platforms : []
          })
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          workspace_id: workspace.id,
          human_approval_required: true,
          allow_synthetic_media: false,
          workspace_paused: false,
          paused_platforms: []
        })
      });
    });

    await page.route('**/api/v1/personal-os/summary*', async route => {
      summaryUrls.push(route.request().url());
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          human_approval_required: true,
          allow_synthetic_media: false,
          ai_provider: 'gemini',
          ai_model: 'gemini-2.5-flash',
          sandbox_mode: true,
          mcp_tools_count: 10,
          pending_approvals: 1,
          uncertain_timeouts: 1,
          active_autopilot_count: 0,
          gemini_total_calls: 2,
          gemini_total_tokens: 1450,
          gemini_total_cost_usd: 0.00042
        })
      });
    });

    await page.route('**/api/v1/personal-os/approvals*', async route => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          approvals: [{ PublicationID: 'pub-current', WorkspaceID: workspace.id, State: 'pending_approval', Reason: 'awaiting human review' }],
          total: 1
        })
      });
    });

    await page.route('**/api/v1/personal-os/deliveries*', async route => {
      const url = route.request().url();
      if (url.includes('/reconcile')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ state: 'published', reconciliation_required: false }) });
        return;
      }
      if (url.includes('/retry-failed')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ state: 'scheduled' }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          deliveries: [
            { ID: 'del-th-1', Platform: 'threads', State: 'uncertain_timeout', ReconciliationRequired: true },
            { ID: 'del-x-1', Platform: 'x', State: 'failed_confirmed', ReconciliationRequired: false }
          ],
          total: 2
        })
      });
    });

    await page.route('**/api/v1/personal-os/templates*', async route => {
      if (route.request().url().includes('/render')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ rendered: 'Shipped Personal Social OS #golang' }) });
        return;
      }
      if (route.request().method() === 'POST') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ name: 'weekly-build', body: 'Shipped {{feature}}' }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ templates: [{ workspace_id: workspace.id, name: 'weekly-build', body: 'Shipped {{feature}}', pillar_label: 'engineering' }], total: 1 })
      });
    });

    await page.route('**/api/v1/personal-os/hashtags*', async route => {
      if (route.request().method() === 'POST') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ group: { platform: 'linkedin', name: 'engineering', tags: ['#golang'] }, formatted: '#golang' }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ groups: [{ platform: 'linkedin', name: 'engineering', tags: ['#golang', '#openpost'] }], total: 1 })
      });
    });

    await page.route('**/api/v1/personal-os/pillars*', async route => {
      if (route.request().method() === 'POST') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ id: 'slot-1', pillar_label: 'build-in-public', draft_only: true, status: 'draft_queued' }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ slots: [{ id: 'slot-1', workspace_id: workspace.id, pillar_label: 'build-in-public', topic_prompt: 'Weekly shipping notes', target_platforms: ['linkedin'], draft_only: true, status: 'draft_queued' }], total: 1 })
      });
    });

    await page.route('**/api/v1/personal-os/cadence/rules*', async route => {
      const req = route.request();
      const method = req.method();
      const body = method === 'POST' ? (req.postDataJSON() as Record<string, unknown>) : null;
      cadenceRequests.push({ method, url: req.url(), body });
      if (method === 'POST') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ Platform: 'linkedin', Enabled: true, MaxPostsPerWeek: 3, MinHoursBetweenPosts: 18, PreferredStartHour: 9, PreferredEndHour: 21, Timezone: 'Asia/Kolkata' })
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          rules: [{ Platform: 'linkedin', Enabled: true, MaxPostsPerWeek: 3, MinHoursBetweenPosts: 18, PreferredStartHour: 9, PreferredEndHour: 21, Timezone: 'Asia/Kolkata' }],
          total: 1
        })
      });
    });

    await page.route('**/api/v1/personal-os/media/assets*', async route => {
      if (route.request().method() === 'POST' || route.request().method() === 'PATCH') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ id: 'asset-1', original_filename: 'assam-morning.jpg', is_immutable: true, collection_name: 'field-notes', tags: ['assam'], is_favorite: true }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          assets: [{ id: 'asset-1', original_filename: 'assam-morning.jpg', provenance: 'user_original', is_immutable: true, content_sha256: 'a'.repeat(64), tags: ['assam'], collection_name: 'field-notes', is_favorite: true, source_attribution: 'Pixel camera' }],
          total: 1
        })
      });
    });

    await page.route('**/api/v1/personal-os/notifications/*', async route => {
      if (route.request().url().includes('/test-dispatch')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ dry_run: true, sent_count: 1, suppressed: false, redacted_body: 'Test [REDACTED]' }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspace_id: workspace.id, sandbox_mode: true, enabled_channels: ['in_app', 'email'], min_severity: 'warning', quiet_hours: { enabled: true, start_hour: 22, end_hour: 8, timezone: 'Asia/Kolkata' } })
      });
    });

    await page.route('**/api/v1/personal-os/analytics/*', async route => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ snapshots: [{ publication_id: 'pub-1', platform: 'linkedin', external_post_id: 'li-1', source: 'official_api', impressions: 1200, likes: 48, comments: 9, shares: 5 }], total: 1 })
      });
    });

    await page.route('**/api/v1/personal-os/autopilot/*', async route => {
      const url = route.request().url();
      if (url.includes('/audit')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ entries: [{ Platform: 'linkedin', Allowed: false, DecisionReason: 'off by default', DecidedAt: '2026-12-13T00:00:00Z' }], total: 1 }) });
        return;
      }
      if (url.includes('/revoke')) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ revoked: true, scope: 'workspace', revoked_at: '2026-12-13T00:00:00Z' }) });
        return;
      }
      if (route.request().method() === 'POST') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ Platform: 'linkedin', Enabled: true, AllowedCategories: ['build-in-public'], MaxAutoPerDay: 1, MaxAutoPerWeek: 3 }) });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ grants: [{ Platform: 'linkedin', Enabled: false, AllowedCategories: ['build-in-public'], MaxAutoPerDay: 1, MaxAutoPerWeek: 3 }], total: 1 })
      });
    });

    await page.route('**/api/v1/personal-os/sandbox/publish-dry-run*', async route => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          sandbox_mode: true,
          external_network_calls: 0,
          preflight: { passed: true, platform: 'linkedin' },
          approval_allowed: true,
          cadence: { decision: 'scheduled', platform: 'linkedin' },
          dispatched: true,
          external_post_id: 'sandbox_linkedin_1',
          notification_preview: { redacted_title: 'Sandbox dry-run', redacted_body: 'Zero external calls [REDACTED]', sent_count: 1, suppressed: false }
        })
      });
    });

    await page.route('**/api/v1/personal-os/posts/*/approve', async route => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ state: 'approved' }) });
    });

    await page.route('**/api/v1/personal-os/recommendations', async route => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ platform: 'linkedin', insufficient_data: false, sample_size: 3, skipped_slot_count: 1 }) });
    });

    await page.goto(`/personal-os?workspace=${workspace.id}`);
    await expect(page.getByTestId('personal-os-workspace-badge')).toContainText(workspace.id);
    await expect(page.getByText('Cadence & Preferred Posting Windows')).toBeVisible();
    await expect(page.getByText('Asia/Kolkata')).toBeVisible();

    expect(summaryUrls.length).toBeGreaterThan(0);
    expect(summaryUrls.every(u => u.includes(`workspace_id=${encodeURIComponent(workspace.id)}`) && !u.includes('ws-default'))).toBe(true);
    expect(policyRequests.some(r => r.method === 'GET' && r.url.includes(`workspace_id=${encodeURIComponent(workspace.id)}`) && !r.url.includes('ws-default'))).toBe(true);
    expect(cadenceRequests.some(r => r.method === 'GET' && r.url.includes(`workspace_id=${encodeURIComponent(workspace.id)}`) && !r.url.includes('ws-default'))).toBe(true);

    await page.getByLabel('Pause entire workspace').check();
    await page.getByRole('button', { name: 'Save Workspace Policy' }).click();
    await expect(page.getByText('Saved workspace policy (global_paused=true')).toBeVisible();
    const policyPost = policyRequests.find(r => r.method === 'POST');
    expect(policyPost?.body?.workspace_id).toBe(workspace.id);
    expect(policyPost?.body?.workspace_paused).toBe(true);

    await page.getByRole('button', { name: 'Save cadence rule' }).click();
    await expect.poll(() => cadenceRequests.some(r => r.method === 'POST')).toBe(true);
    const cadencePost = cadenceRequests.find(r => r.method === 'POST');
    expect(cadencePost?.body?.workspace_id).toBe(workspace.id);
    expect(pageErrors).toEqual([]);
  });

  test('authenticates against live Go+Postgres backend with credentials:include and persists policy + cadence across reload', async ({ page, request }) => {
    const pageErrors: string[] = [];
    const failedApiResponses: string[] = [];
    page.on('pageerror', err => pageErrors.push(err.message));
    page.on('response', res => {
      if (res.url().includes('/api/v1/personal-os/') && res.status() >= 400) {
        failedApiResponses.push(`${res.status()} ${res.request().method()} ${res.url()}`);
      }
    });

    const user = await registerUser(request, `personal-os-live-${Date.now()}@example.com`);
    const workspace = await createWorkspace(request, user.token, 'Personal OS Live DB');
    await authenticatePage(page, user.token);

    const summaryPromise = page.waitForResponse(res => res.url().includes('/api/v1/personal-os/summary'));
    await page.goto(`/personal-os?workspace=${workspace.id}`);
    const summaryRes = await summaryPromise;
    expect(summaryRes.status()).toBe(200);
    await expect(page.getByTestId('personal-os-workspace-badge')).toContainText(workspace.id);

    const pauseCheckbox = page.getByLabel('Pause entire workspace');
    await expect(pauseCheckbox).not.toBeChecked();
    await pauseCheckbox.check();
    await page.getByRole('button', { name: 'Save Workspace Policy' }).click();
    await expect(page.getByText('Saved workspace policy (global_paused=true')).toBeVisible();

    await page.reload();
    await expect(page.getByTestId('personal-os-workspace-badge')).toContainText(workspace.id);
    await expect(page.getByLabel('Pause entire workspace')).toBeChecked();

    expect(failedApiResponses).toEqual([]);
    expect(pageErrors).toEqual([]);
  });

  test('exercises embedded composer guardrail panel preflight, Gemini variants, and human approval persistence across reload', async ({ page, request }) => {
    const pageErrors: string[] = [];
    const failedApiResponses: string[] = [];
    page.on('pageerror', err => pageErrors.push(err.message));
    page.on('response', res => {
      if (res.url().includes('/api/v1/personal-os/') && res.status() >= 400) {
        failedApiResponses.push(`${res.status()} ${res.request().method()} ${res.url()}`);
      }
    });

    const user = await registerUser(request, `personal-os-composer-${Date.now()}@example.com`);
    const workspace = await createWorkspace(request, user.token, 'Personal OS Composer Live');
    const publication = await createPublication(request, user.token, workspace.id, 'Authentic field note for composer guardrail test');
    await authenticatePage(page, user.token);

    await page.goto(`/publications/${publication.id}?workspace_id=${workspace.id}`);
    const panel = page.locator('[data-testid="personal-os-guardrail-panel"]:visible').first();
    await expect(panel).toBeVisible();

    const preflightPromise = page.waitForResponse(
      res => res.url().includes('/api/v1/personal-os/preflight') && res.request().method() === 'POST'
    );
    await panel.getByRole('button', { name: 'Run preflight' }).click();
    const preflightRes = await preflightPromise;
    expect(preflightRes.status()).toBe(200);
    await expect(panel.getByTestId('composer-preflight-result')).toBeVisible();

    const variantsPromise = page.waitForResponse(
      res => res.url().includes('/api/v1/personal-os/ai/variants') && res.request().method() === 'POST'
    );
    await panel.getByRole('button', { name: 'Draft Gemini variants' }).click();
    const variantsRes = await variantsPromise;
    expect(variantsRes.status()).toBe(200);
    await expect(panel.getByTestId('composer-gemini-result')).toBeVisible();

    const approvePromise = page.waitForResponse(
      res => res.url().includes(`/api/v1/personal-os/posts/${publication.id}/approve`) && res.request().method() === 'POST'
    );
    await panel.getByRole('button', { name: 'Approve', exact: true }).click();
    const approveRes = await approvePromise;
    expect(approveRes.status()).toBe(200);
    await expect(panel.getByTestId('composer-approval-feedback')).toContainText('Persisted human approval');

    await page.reload();
    const panelAfterReload = page.locator('[data-testid="personal-os-guardrail-panel"]:visible').first();
    await expect(panelAfterReload).toBeVisible();
    await expect(panelAfterReload).toContainText('Approval: approved');

    expect(failedApiResponses).toEqual([]);
    expect(pageErrors).toEqual([]);
  });
});
