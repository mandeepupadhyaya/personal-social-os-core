import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import {
  evaluateFrontendPreflight,
  summarizeGeminiUsage,
  reconcileDeliveryRecord,
  revokeAllAutopilot,
  filterMediaLibraryAssets,
  previewSecretRedaction,
  summarizeOfficialAnalytics,
  partitionDeliveriesForAction,
  validateAutopilotGrantDraft,
  summarizeSandboxDryRun,
  formatComposerGuardrailBadge,
  resolvePersonalOSWorkspaceId,
  type AutopilotState,
  type DestinationRecord,
  type MediaLibraryItem,
  type OfficialAnalyticsEntry
} from './personal-os.logic';

describe('Personal Social OS frontend store logic', () => {
  it('blocks Instagram preflight without authentic user media and blocks synthetic media', () => {
    const noMedia = evaluateFrontendPreflight('instagram', 'Real caption', []);
    expect(noMedia.passed).toBe(false);
    expect(noMedia.recommendSkip).toBe(true);

    const synthetic = evaluateFrontendPreflight('instagram', 'Caption', [
      { id: 'm1', filename: 'ai.png', provenance: 'ai_generated', immutable: true }
    ]);
    expect(synthetic.passed).toBe(false);

    const xTextOnly = evaluateFrontendPreflight('x', 'Authentic short update.', []);
    expect(xTextOnly.passed).toBe(true);
  });

  it('aggregates Gemini token usage, USD cost, and fallback counts', () => {
    const summary = summarizeGeminiUsage([
      { model: 'gemini-2.5-flash', executionMode: 'live', promptTokens: 800, outputTokens: 200, estimatedCostUsd: 0.00024 },
      { model: 'gemini-2.5-flash', executionMode: 'deterministic_fallback', promptTokens: 0, outputTokens: 0, estimatedCostUsd: 0 }
    ]);
    expect(summary.calls).toBe(2);
    expect(summary.totalTokens).toBe(1000);
    expect(summary.totalCostUsd).toBe(0.00024);
    expect(summary.fallbackCount).toBe(1);
  });

  it('reconciles uncertain_timeout conservatively without auto-retry', () => {
    const timedOut: DestinationRecord = {
      id: 'del-1',
      platform: 'threads',
      state: 'uncertain_timeout',
      reconciliationRequired: true
    };
    const skipped = reconcileDeliveryRecord(timedOut, { markSkipped: true });
    expect(skipped.state).toBe('skipped');
    expect(skipped.reconciliationRequired).toBe(false);

    const confirmed = reconcileDeliveryRecord(timedOut, { confirmedExternalPostId: 'th_889' });
    expect(confirmed.state).toBe('published');
    expect(confirmed.externalPostId).toBe('th_889');
  });

  it('revokes all opt-in autopilot flags immediately', () => {
    const active: AutopilotState = {
      enabledByPlatform: { instagram: false, facebook: false, threads: true, x: true, linkedin: false },
      revokedAt: null
    };
    const revoked = revokeAllAutopilot(active, '2026-12-13T02:15:00.000Z');
    expect(Object.values(revoked.enabledByPlatform).every(v => v === false)).toBe(true);
    expect(revoked.revokedAt).toBe('2026-12-13T02:15:00.000Z');
  });

  it('filters reusable immutable media library assets by tag, collection, and favorite', () => {
    const items: MediaLibraryItem[] = [
      {
        id: 'a1',
        filename: 'sunrise.jpg',
        provenance: 'user_original',
        immutable: true,
        contentSha256: 'a'.repeat(64),
        tags: ['assam', 'travel'],
        collectionName: 'field-notes',
        isFavorite: true,
        sourceAttribution: 'Pixel camera'
      },
      {
        id: 'a2',
        filename: 'desk.jpg',
        provenance: 'user_original',
        immutable: true,
        contentSha256: 'b'.repeat(64),
        tags: ['workspace'],
        collectionName: 'build-log',
        isFavorite: false,
        sourceAttribution: 'Pixel camera'
      }
    ];
    const filtered = filterMediaLibraryAssets(items, { tag: '#assam', collection: 'field-notes', favoriteOnly: true });
    expect(filtered).toHaveLength(1);
    expect(filtered[0].id).toBe('a1');
  });

  it('redacts Bearer tokens and API keys before notification preview', () => {
    const clean = previewSecretRedaction('Failed: Bearer secret_token_123 api_key=AIzaSy123456789012345678901234');
    expect(clean).not.toContain('secret_token_123');
    expect(clean).not.toContain('AIzaSy');
    expect(clean).toContain('[REDACTED]');
  });

  it('summarizes only official_api analytics and excludes scraped entries', () => {
    const entries: OfficialAnalyticsEntry[] = [
      { publicationId: 'p1', platform: 'linkedin', externalPostId: 'li-1', source: 'official_api', impressions: 1200, likes: 40, comments: 8, shares: 4 },
      { publicationId: 'p2', platform: 'x', externalPostId: 'x-1', source: 'html_scraper', impressions: 9999, likes: 500, comments: 0, shares: 0 }
    ];
    const summary = summarizeOfficialAnalytics(entries);
    expect(summary.verifiedCount).toBe(1);
    expect(summary.rejectedCount).toBe(1);
    expect(summary.totalImpressions).toBe(1200);
    expect(summary.totalEngagements).toBe(52);
  });

  it('partitions deliveries strictly into human reconciliation vs retryable confirmed failures', () => {
    const records: DestinationRecord[] = [
      { id: 'd1', platform: 'threads', state: 'uncertain_timeout', reconciliationRequired: true },
      { id: 'd2', platform: 'x', state: 'failed_confirmed', reconciliationRequired: false },
      { id: 'd3', platform: 'linkedin', state: 'published', externalPostId: 'li-9', reconciliationRequired: false }
    ];
    const parts = partitionDeliveriesForAction(records);
    expect(parts.needsHumanReconciliation.map(d => d.id)).toEqual(['d1']);
    expect(parts.retryableConfirmedFailures.map(d => d.id)).toEqual(['d2']);
    expect(parts.published.map(d => d.id)).toEqual(['d3']);
  });

  it('requires categories and positive caps before enabling bounded autopilot', () => {
    const invalid = validateAutopilotGrantDraft({
      platform: 'linkedin',
      enabled: true,
      allowedCategories: [],
      maxAutoPerDay: 0,
      maxAutoPerWeek: 2
    });
    expect(invalid.valid).toBe(false);
    expect(invalid.errors).toHaveLength(2);

    const valid = validateAutopilotGrantDraft({
      platform: 'linkedin',
      enabled: true,
      allowedCategories: ['build-in-public'],
      maxAutoPerDay: 1,
      maxAutoPerWeek: 3
    });
    expect(valid.valid).toBe(true);
  });

  it('summarizes sandbox dry-run pipeline stages with zero external network calls', () => {
    const blocked = summarizeSandboxDryRun({
      sandbox_mode: true,
      external_network_calls: 0,
      preflight: { passed: true },
      approval_allowed: false,
      cadence: { decision: 'publish' },
      dispatched: false
    });
    expect(blocked.sandboxMode).toBe(true);
    expect(blocked.externalNetworkCalls).toBe(0);
    expect(blocked.blockedStages).toEqual(['approval']);
  });

  it('formats composer guardrail preflight and Gemini usage/fallback badges cleanly', () => {
    const blockedFallback = formatComposerGuardrailBadge(
      { passed: false, recommendSkip: true },
      { model: 'gemini-2.5-flash', executionMode: 'deterministic_fallback', promptTokens: 0, outputTokens: 0, estimatedCostUsd: 0, fallbackReason: 'missing_api_key' }
    );
    expect(blockedFallback.preflightStatus).toBe('blocked_skip');
    expect(blockedFallback.usedFallback).toBe(true);
    expect(blockedFallback.geminiSummary).toContain('fallback (missing_api_key)');

    const livePass = formatComposerGuardrailBadge(
      { passed: true, recommendSkip: false },
      { model: 'gemini-2.5-flash', executionMode: 'live', promptTokens: 900, outputTokens: 300, estimatedCostUsd: 0.000315 }
    );
    expect(livePass.preflightStatus).toBe('passed');
    expect(livePass.usedFallback).toBe(false);
    expect(livePass.geminiSummary).toContain('1200 tok');
    expect(livePass.geminiSummary).toContain('$0.0003');
  });

  it('resolves workspace ID from ?workspace or ?workspace_id query parameters with clean fallback', () => {
    const uuid = '11111111-2222-4333-8444-555555555555';
    expect(resolvePersonalOSWorkspaceId(`?workspace=${uuid}`)).toBe(uuid);
    expect(resolvePersonalOSWorkspaceId(`?workspace_id=${uuid}`)).toBe(uuid);
    expect(resolvePersonalOSWorkspaceId(`?workspace=%20%20&workspace_id=${uuid}`)).toBe(uuid);
    expect(resolvePersonalOSWorkspaceId(`?workspace=%20${uuid}%20`)).toBe(uuid);
    expect(resolvePersonalOSWorkspaceId('')).toBe('ws-default');
    expect(resolvePersonalOSWorkspaceId('?other=1', 'ws-custom')).toBe('ws-custom');
  });
});

describe('Personal Social OS OpenAPI 3.1.0 contract validation', () => {
  const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
  const repoRoot = path.resolve(webRoot, '..', '..');
  const openApiPath = path.join(webRoot, 'openapi.json');
  const fragmentPath = path.join(webRoot, 'openapi.personal-os.fragment.json');
  const personalOSSchemaPath = path.join(repoRoot, 'packages', 'api-contract', 'src', 'personal-os.schema.d.ts');
  const mainSchemaPath = path.join(repoRoot, 'packages', 'api-contract', 'src', 'schema.d.ts');
  const httpMethods = ['get', 'post', 'put', 'patch', 'delete'] as const;

  const loadSpec = () => {
    const target = fs.existsSync(openApiPath) ? openApiPath : fragmentPath;
    return {
      source: target,
      spec: JSON.parse(fs.readFileSync(target, 'utf8')) as {
        openapi?: string;
        paths: Record<string, Record<string, {
          operationId?: string;
          summary?: string;
          description?: string;
          tags?: string[];
          'x-openpost-automation'?: {
            access?: string;
            exposure?: string;
            effect?: string;
          };
        }>>;
      }
    };
  };

  it('validates OpenAPI 3.1.0 metadata, operationIds, and tags for all 37 Personal OS operations', () => {
    const { spec } = loadSpec();
    if (spec.openapi) {
      expect(spec.openapi.startsWith('3.1.')).toBe(true);
    }

    const personalPaths = Object.entries(spec.paths || {}).filter(([p]) =>
      p.startsWith('/personal-os/') || p.startsWith('/api/v1/personal-os/')
    );
    expect(personalPaths.length).toBeGreaterThanOrEqual(29);

    const seenOpIds = new Set<string>();
    let opCount = 0;

    for (const [routePath, pathItem] of personalPaths) {
      for (const method of httpMethods) {
        const op = pathItem[method];
        if (!op) continue;
        opCount += 1;
        expect(typeof op.operationId).toBe('string');
        expect((op.operationId || '').trim().length).toBeGreaterThan(0);
        expect(seenOpIds.has(op.operationId!)).toBe(false);
        seenOpIds.add(op.operationId!);

        expect(Array.isArray(op.tags)).toBe(true);
        expect(op.tags).toContain('PersonalSocialOS');
        expect(op['x-openpost-automation']).toBeDefined();
        expect(typeof op.summary).toBe('string');
        expect((op.summary || '').trim().length).toBeGreaterThan(0);
        expect((op.summary || '').trim().length).toBeLessThanOrEqual(95);
        expect(routePath.length).toBeGreaterThan(0);
      }
    }

    expect(opCount).toBeGreaterThanOrEqual(37);
  });

  it('enforces x-openpost-automation exposure: disabled on all human-only approve, reject, reconcile, and autopilot-grant endpoints', () => {
    const { spec } = loadSpec();
    const humanOnlyEndpoints = [
      { suffix: '/personal-os/posts/{id}/approve', method: 'post' },
      { suffix: '/personal-os/posts/{id}/reject', method: 'post' },
      { suffix: '/personal-os/deliveries/{id}/reconcile', method: 'post' },
      { suffix: '/personal-os/autopilot/grants', method: 'post' },
      { suffix: '/personal-os/policy', method: 'post' }
    ] as const;

    for (const endpoint of humanOnlyEndpoints) {
      const pathItem =
        spec.paths[endpoint.suffix] ||
        spec.paths[`/api/v1${endpoint.suffix}`];
      expect(pathItem).toBeDefined();
      const op = pathItem?.[endpoint.method];
      expect(op).toBeDefined();
      expect(op?.['x-openpost-automation']?.access).toBe('human_only');
      expect(op?.['x-openpost-automation']?.exposure).toBe('disabled');
    }
  });

  it('keeps pages-demo/personal-os.html valid (workspace redirect or OpenAPI hero parity)', () => {
    const demoHtmlPath = path.resolve(webRoot, '..', '..', 'pages-demo', 'personal-os.html');
    if (!fs.existsSync(demoHtmlPath)) {
      return;
    }
    const html = fs.readFileSync(demoHtmlPath, 'utf8');
    if (html.includes('http-equiv="refresh"') && html.includes('url=workspace.html')) {
      expect(html).toContain('noindex, nofollow');
      expect(html).toContain("window.location.replace('workspace.html')");
      const workspacePath = path.resolve(webRoot, '..', '..', 'pages-demo', 'workspace.html');
      expect(fs.existsSync(workspacePath)).toBe(true);
      return;
    }
    expect(html).toContain('37 Operations');
    expect(html).toContain('29 OpenAPI 3.1.0 paths');
  });

  it('validates apply_ci_and_pages_wiring.mjs syntax and idempotent deploy branch guard on investor-pages.yml', () => {
    const wiringScript = path.join(repoRoot, 'patches', 'apply_ci_and_pages_wiring.mjs');
    expect(fs.existsSync(wiringScript)).toBe(true);

    const scriptSource = fs.readFileSync(wiringScript, 'utf8');
    const expectedGuard =
      "if: github.ref == 'refs/heads/docs/reader-feedback-and-agent-prompts' || github.ref == 'refs/heads/main'";
    expect(scriptSource).toContain(expectedGuard);

    const bunRuntime = (globalThis as Record<string, unknown>).Bun as
      | { Transpiler?: new (opts: { loader: string }) => { transformSync(code: string): string } }
      | undefined;
    if (bunRuntime?.Transpiler) {
      const transpiler = new bunRuntime.Transpiler({ loader: 'js' });
      expect(() => transpiler.transformSync(scriptSource)).not.toThrow();
    }

    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'personal-os-pages-wiring-'));
    try {
      const wfDir = path.join(tmpDir, '.github', 'workflows');
      fs.mkdirSync(wfDir, { recursive: true });
      const wfPath = path.join(wfDir, 'investor-pages.yml');
      fs.writeFileSync(
        wfPath,
        [
          'name: Investor Pages',
          'on:',
          '  push:',
          '    branches:',
          '      - docs/reader-feedback-and-agent-prompts',
          'jobs:',
          '  build:',
          '    runs-on: ubuntu-latest',
          '    steps:',
          '      - run: cp pages-demo/index.html pages-demo/styles.css dist/investor-pages/',
          '  deploy:',
          '    needs: build',
          '    runs-on: ubuntu-latest',
          '    environment:',
          '      name: github-pages',
          ''
        ].join('\n'),
        'utf8'
      );

      execFileSync(process.execPath, [wiringScript], { cwd: tmpDir, encoding: 'utf8' });
      const firstPass = fs.readFileSync(wfPath, 'utf8');
      expect(firstPass).toContain('mandeepupadhyaya-social-os-project-foundation');
      expect(firstPass).toContain('pages-demo/personal-os.html');
      expect(firstPass).toContain(`  deploy:\n    ${expectedGuard}\n    needs: build`);

      const secondOut = execFileSync(process.execPath, [wiringScript], { cwd: tmpDir, encoding: 'utf8' });
      const secondPass = fs.readFileSync(wfPath, 'utf8');
      expect(secondPass).toBe(firstPass);
      expect(secondOut).toContain('[already applied]');
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  });

  it('transpiles api-contract TypeScript schema declarations cleanly and enforces 1:1 PersonalOSPaths parity with OpenAPI 3.1.0 (37 ops / 29 paths)', () => {
    expect(fs.existsSync(personalOSSchemaPath)).toBe(true);
    const schemaSource = fs.readFileSync(personalOSSchemaPath, 'utf8');

    expect(schemaSource).toContain('export interface PersonalOSCadenceRule');
    expect(schemaSource).toContain('rate_limited_until?: string');

    const bunRuntime = (globalThis as Record<string, unknown>).Bun as
      | { Transpiler?: new (opts: { loader: string }) => { transformSync(code: string): string } }
      | undefined;

    if (bunRuntime?.Transpiler) {
      const transpiler = new bunRuntime.Transpiler({ loader: 'ts' });
      expect(() => transpiler.transformSync(schemaSource)).not.toThrow();
      if (fs.existsSync(mainSchemaPath)) {
        const mainSchemaSource = fs.readFileSync(mainSchemaPath, 'utf8');
        expect(() => transpiler.transformSync(mainSchemaSource)).not.toThrow();
      }
    }

    const extractBalancedBlock = (src: string, openBraceIndex: number): { body: string; endIndex: number } => {
      let depth = 0;
      for (let i = openBraceIndex; i < src.length; i++) {
        const ch = src[i];
        if (ch === '{') {
          depth += 1;
        } else if (ch === '}') {
          depth -= 1;
          if (depth === 0) {
            return { body: src.slice(openBraceIndex + 1, i), endIndex: i };
          }
        }
      }
      throw new Error(`Unbalanced brace block starting at index ${openBraceIndex}`);
    };

    const pathsHeaderMatch = schemaSource.match(/export\s+interface\s+PersonalOSPaths\s*\{/);
    expect(pathsHeaderMatch).not.toBeNull();
    const openBraceIdx = schemaSource.indexOf('{', pathsHeaderMatch!.index!);
    const { body: pathsBody } = extractBalancedBlock(schemaSource, openBraceIdx);

    const parsedPaths = new Map<string, Set<string>>();
    const methodSet = new Set<string>(httpMethods);
    let cursor = 0;

    while (cursor < pathsBody.length) {
      const routeMatch = /'([^']+)'\s*:\s*\{/.exec(pathsBody.slice(cursor));
      if (!routeMatch) break;
      const routePath = routeMatch[1];
      const routeOpenIdx = cursor + routeMatch.index + routeMatch[0].length - 1;
      const { body: routeBody, endIndex: routeEndIdx } = extractBalancedBlock(pathsBody, routeOpenIdx);

      const methods = new Set<string>();
      let rCursor = 0;
      let depth = 0;
      while (rCursor < routeBody.length) {
        const ch = routeBody[rCursor];
        if (ch === '{') {
          depth += 1;
          rCursor += 1;
          continue;
        }
        if (ch === '}') {
          depth -= 1;
          rCursor += 1;
          continue;
        }
        if (depth === 0) {
          const mMatch = /^\s*(get|post|put|patch|delete)\s*:\s*\{/.exec(routeBody.slice(rCursor));
          if (mMatch && methodSet.has(mMatch[1])) {
            methods.add(mMatch[1]);
            const mOpenIdx = rCursor + mMatch[0].length - 1;
            const { endIndex: mEndIdx } = extractBalancedBlock(routeBody, mOpenIdx);
            rCursor = mEndIdx + 1;
            continue;
          }
        }
        rCursor += 1;
      }

      parsedPaths.set(routePath, methods);
      cursor = routeEndIdx + 1;
    }

    const fragmentSpec = JSON.parse(fs.readFileSync(fragmentPath, 'utf8')) as {
      paths: Record<string, Record<string, unknown>>;
    };
    const fragmentEntries = Object.entries(fragmentSpec.paths || {});
    expect(fragmentEntries.length).toBe(29);
    expect(parsedPaths.size).toBe(29);

    const missingPaths: string[] = [];
    const missingOps: string[] = [];
    let checkedOps = 0;
    for (const [routePath, pathItem] of fragmentEntries) {
      const tsMethods = parsedPaths.get(routePath);
      if (!tsMethods) {
        missingPaths.push(routePath);
        continue;
      }
      for (const method of httpMethods) {
        if (!pathItem[method]) continue;
        checkedOps += 1;
        if (!tsMethods.has(method)) {
          missingOps.push(`${method.toUpperCase()} ${routePath}`);
        }
      }
    }
    expect(missingPaths).toEqual([]);
    expect(missingOps).toEqual([]);

    let totalTsOps = 0;
    for (const methods of parsedPaths.values()) {
      totalTsOps += methods.size;
    }
    expect(checkedOps).toBe(37);
    expect(totalTsOps).toBe(37);
  });
});

describe('Personal Social OS Svelte store transpilation & runtime behavior', () => {
  const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');

  it('transpiles personal-os.svelte.ts and Svelte <script lang="ts"> blocks cleanly via Bun.Transpiler', () => {
    const bunRuntime = (globalThis as Record<string, unknown>).Bun as
      | { Transpiler?: new (opts: { loader: string }) => { transformSync(code: string): string } }
      | undefined;

    const storePath = path.join(webRoot, 'src', 'lib', 'stores', 'personal-os.svelte.ts');
    const pagePath = path.join(webRoot, 'src', 'routes', 'personal-os', '+page.svelte');
    const panelPath = path.join(webRoot, 'src', 'lib', 'components', 'personal-os-guardrail-panel.svelte');

    const storeSource = fs.readFileSync(storePath, 'utf8');
    const extractScript = (sveltePath: string) => {
      const raw = fs.readFileSync(sveltePath, 'utf8');
      const match = raw.match(/<script\b[^>]*>([\s\S]*?)<\/script>/);
      expect(match).not.toBeNull();
      return match![1];
    };

    const pageScript = extractScript(pagePath);
    const panelScript = extractScript(panelPath);

    if (bunRuntime?.Transpiler) {
      const transpiler = new bunRuntime.Transpiler({ loader: 'ts' });
      const outStore = transpiler.transformSync(storeSource);
      const outPage = transpiler.transformSync(pageScript);
      const outPanel = transpiler.transformSync(panelScript);
      expect(outStore).toContain('createPersonalOSStore');
      expect(outPage).toContain('handleSaveWorkspacePolicy');
      expect(outPanel).toContain('runLivePreflight');
      expect(outPanel).toContain('approveFromComposer');
      expect(outPanel).toContain('rejectFromComposer');
    } else {
      expect(storeSource).toContain('get cadenceRules()');
      expect(storeSource).not.toContain('this.templates');
      expect(storeSource).not.toContain('this.cadenceRules');
    }

    expect(panelScript).toContain('publicationId');
    expect(panelScript).toContain('approvePostRemote');
    expect(panelScript).toContain('rejectPostRemote');
    expect(panelScript).toContain('displayedApprovalState');
    expect(panelScript).toContain('loadApprovalsRemote');

    const composerPath = path.join(webRoot, 'src', 'lib', 'components', 'compose-text-post.svelte');
    if (fs.existsSync(composerPath)) {
      const composerRaw = fs.readFileSync(composerPath, 'utf8');
      if (composerRaw.includes('PersonalOSGuardrailPanel')) {
        expect(composerRaw).toContain('publicationId=');
      }
    }
  });

  it('executes createPersonalOSStore remote methods for policy, cadence, templates, media, and notifications', async () => {
    const g = globalThis as Record<string, unknown>;
    const prevState = g.$state;
    const prevDerived = g.$derived;
    g.$state = <T>(initial: T): T => initial;
    g.$derived = <T>(value: T): T => value;

    const calls: Array<{ url: string; method: string; callerHeader: string | null; credentials: RequestCredentials | null }> = [];
    let savedCadenceCount = 0;

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      const headers = new Headers(init?.headers);
      calls.push({ url, method, callerHeader: headers.get('X-OpenPost-Caller'), credentials: init?.credentials ?? null });

      const jsonResponse = (body: unknown) =>
        new Response(JSON.stringify(body), {
          status: 200,
          headers: { 'Content-Type': 'application/json' }
        });

      if (url.startsWith('/api/v1/personal-os/policy') && method === 'POST') {
        return jsonResponse({
          workspace_id: 'ws-test',
          human_approval_required: true,
          allow_synthetic_media: false,
          workspace_paused: true,
          paused_platforms: ['x']
        });
      }
      if (url.startsWith('/api/v1/personal-os/cadence/rules') && method === 'POST') {
        savedCadenceCount += 1;
        return jsonResponse({ saved: true });
      }
      if (url.startsWith('/api/v1/personal-os/cadence/rules') && method === 'GET') {
        return jsonResponse({
          rules: [
            {
              platform: 'linkedin',
              enabled: true,
              max_posts_per_week: savedCadenceCount > 0 ? 5 : 3,
              min_hours_between_posts: 18,
              preferred_start_hour: 9,
              preferred_end_hour: 21,
              timezone: 'Asia/Kolkata'
            }
          ]
        });
      }
      if (url.startsWith('/api/v1/personal-os/templates') && method === 'GET') {
        return jsonResponse({
          templates: [
            {
              name: 'weekly-build',
              body: 'Shipped {{feature}}',
              pillar_label: 'build-in-public',
              required_variables: ['feature']
            }
          ]
        });
      }
      if (url.startsWith('/api/v1/personal-os/media/assets') && method === 'GET') {
        return jsonResponse({
          assets: [
            {
              id: 'asset-1',
              original_filename: 'sunrise.jpg',
              provenance: 'user_original',
              is_immutable: true,
              content_sha256: 'a'.repeat(64),
              tags: ['assam'],
              collection_name: 'field-notes',
              is_favorite: true,
              source_attribution: 'Pixel camera'
            }
          ]
        });
      }
      if (url.startsWith('/api/v1/personal-os/notifications/config') && method === 'GET') {
        return jsonResponse({
          workspace_id: 'ws-test',
          sandbox_mode: false,
          quiet_hours: { enabled: true, start_hour: 23, end_hour: 7, timezone: 'Asia/Kolkata' },
          enabled_channels: ['in_app', 'webhook'],
          min_severity: 'urgent'
        });
      }
      return new Response(JSON.stringify({ error: `unexpected ${method} ${url}` }), { status: 404 });
    }) as typeof fetch;

    try {
      const mod = await import('./personal-os.svelte.ts');
      const store = mod.createPersonalOSStore(mockFetch);

      const savedPolicy = await store.saveWorkspacePolicyRemote({
        workspace_id: 'ws-test',
        workspace_paused: true,
        paused_platforms: ['x']
      });
      expect(savedPolicy.workspace_paused).toBe(true);
      expect(store.workspacePolicy.paused_platforms).toEqual(['x']);

      await store.loadCadenceRulesRemote('ws-test');
      expect(store.cadenceRules).toHaveLength(1);
      expect(store.cadenceRules[0].maxPostsPerWeek).toBe(3);

      await store.saveCadenceRuleRemote({
        workspace_id: 'ws-test',
        platform: 'linkedin',
        enabled: true,
        max_posts_per_week: 5,
        min_hours_between_posts: 18,
        preferred_start_hour: 9,
        preferred_end_hour: 21,
        timezone: 'Asia/Kolkata'
      });
      expect(store.cadenceRules[0].maxPostsPerWeek).toBe(5);
      const cadencePost = calls.find((c) => c.method === 'POST' && c.url.includes('/cadence/rules'));
      expect(cadencePost?.callerHeader).toBe('human_web');
      expect(cadencePost?.credentials).toBe('include');

      await store.loadTemplatesRemote('ws-test');
      expect(store.templates).toHaveLength(1);
      expect(store.templates[0].name).toBe('weekly-build');
      expect(store.templates[0].requiredVariables).toEqual(['feature']);

      await store.loadMediaAssetsRemote('ws-test');
      expect(store.mediaLibrary).toHaveLength(1);
      expect(store.mediaLibrary[0].filename).toBe('sunrise.jpg');

      await store.loadNotificationConfigRemote('ws-test');
      expect(store.notificationConfig.workspace_id).toBe('ws-test');
      expect(store.notificationConfig.sandbox_mode).toBe(false);
      expect(store.notificationConfig.enabled_channels).toEqual(['in_app', 'webhook']);
      expect(store.notificationConfig.min_severity).toBe('urgent');
      expect(store.notificationConfig.quiet_hours.start_hour).toBe(23);
    } finally {
      if (prevState === undefined) delete g.$state;
      else g.$state = prevState;
      if (prevDerived === undefined) delete g.$derived;
      else g.$derived = prevDerived;
    }
  });
});
