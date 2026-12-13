import {
  evaluateFrontendPreflight,
  summarizeGeminiUsage,
  reconcileDeliveryRecord,
  revokeAllAutopilot,
  summarizeOfficialAnalytics,
  partitionDeliveriesForAction,
  type ApprovalRecord,
  type ApprovalState,
  type AutopilotAuditRecord,
  type AutopilotGrantRecord,
  type AutopilotState,
  type DestinationRecord,
  type GeminiUsageEntry,
  type MediaAssetRef,
  type MediaLibraryItem,
  type OfficialAnalyticsEntry,
  type TargetPlatform
} from './personal-os.logic';

export interface SavedTemplateEntry {
  name: string;
  body: string;
  pillarLabel?: string;
  requiredVariables: string[];
}

export interface SavedHashtagGroupEntry {
  platform: TargetPlatform;
  name: string;
  tags: string[];
}

export interface DraftPillarSlotEntry {
  id: string;
  pillarLabel: string;
  topicPrompt: string;
  targetPlatforms: TargetPlatform[];
  status: 'draft_queued' | 'draft_created' | 'skipped';
}

export interface CadenceRuleEntry {
  platform: string;
  enabled: boolean;
  maxPostsPerWeek: number;
  minHoursBetweenPosts: number;
  preferredStartHour: number;
  preferredEndHour: number;
  timezone: string;
}

export interface WorkspacePolicyState {
  workspace_id: string;
  human_approval_required: boolean;
  allow_synthetic_media: boolean;
  workspace_paused: boolean;
  paused_platforms: string[];
}

export interface NotificationConfigState {
  workspace_id: string;
  sandbox_mode: boolean;
  quiet_hours: {
    enabled: boolean;
    start_hour: number;
    end_hour: number;
    timezone: string;
  };
  enabled_channels: string[];
  min_severity: 'info' | 'warning' | 'urgent';
}

async function requestPersonalOS<T>(
  method: 'GET' | 'POST' | 'PATCH',
  path: string,
  body?: unknown,
  fetchFn: typeof fetch = fetch
): Promise<T> {
  const res = await fetchFn(`/api/v1/personal-os${path}`, {
    method,
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', 'X-OpenPost-Caller': 'human_web' },
    body: body === undefined ? undefined : JSON.stringify(body)
  });
  if (!res.ok) {
    throw new Error(`Personal OS request ${method} ${path} failed (${res.status})`);
  }
  return (await res.json()) as T;
}

export function createPersonalOSStore(fetchFn: typeof fetch = fetch) {
  let approvalState = $state<ApprovalState>('pending_approval');
  let approvals = $state<ApprovalRecord[]>([]);
  let geminiUsage = $state<GeminiUsageEntry[]>([]);
  let deliveries = $state<DestinationRecord[]>([]);
  let analyticsMetrics = $state<OfficialAnalyticsEntry[]>([]);
  let cadenceRules = $state<CadenceRuleEntry[]>([]);
  let autopilotGrants = $state<AutopilotGrantRecord[]>([]);
  let autopilotAudit = $state<AutopilotAuditRecord[]>([]);
  let templates = $state<SavedTemplateEntry[]>([]);
  let hashtagGroups = $state<SavedHashtagGroupEntry[]>([]);
  let pillarSlots = $state<DraftPillarSlotEntry[]>([]);
  let mediaLibrary = $state<MediaLibraryItem[]>([]);
  let workspacePolicy = $state<WorkspacePolicyState>({
    workspace_id: 'ws-default',
    human_approval_required: true,
    allow_synthetic_media: false,
    workspace_paused: false,
    paused_platforms: []
  });
  let notificationConfig = $state<NotificationConfigState>({
    workspace_id: 'ws-default',
    sandbox_mode: true,
    quiet_hours: { enabled: true, start_hour: 22, end_hour: 8, timezone: 'Asia/Kolkata' },
    enabled_channels: ['in_app'],
    min_severity: 'warning'
  });
  let autopilot = $state<AutopilotState>({
    enabledByPlatform: {
      instagram: false,
      facebook: false,
      threads: false,
      x: false,
      linkedin: false
    },
    revokedAt: null
  });

  const usageSummary = $derived(summarizeGeminiUsage(geminiUsage));
  const deliveryPartitions = $derived(partitionDeliveriesForAction(deliveries));
  const pendingReconciliation = $derived(deliveryPartitions.needsHumanReconciliation);
  const analyticsSummary = $derived(summarizeOfficialAnalytics(analyticsMetrics));
  const hasActiveAutopilot = $derived(Object.values(autopilot.enabledByPlatform).some(Boolean));

  async function loadCadenceRulesRemote(workspaceId: string) {
    try {
      const data = await requestPersonalOS<{ rules?: Array<Record<string, unknown>> }>(
        'GET',
        `/cadence/rules?workspace_id=${encodeURIComponent(workspaceId)}`,
        undefined,
        fetchFn
      );
      if (Array.isArray(data.rules)) {
        cadenceRules = data.rules.map((r) => ({
          platform: String(r.Platform ?? r.platform ?? ''),
          enabled: Boolean(r.Enabled ?? r.enabled ?? true),
          maxPostsPerWeek: Number(r.MaxPostsPerWeek ?? r.max_posts_per_week ?? 3),
          minHoursBetweenPosts: Number(r.MinHoursBetweenPosts ?? r.min_hours_between_posts ?? 18),
          preferredStartHour: Number(r.PreferredStartHour ?? r.preferred_start_hour ?? 9),
          preferredEndHour: Number(r.PreferredEndHour ?? r.preferred_end_hour ?? 21),
          timezone: String(r.Timezone ?? r.timezone ?? 'Asia/Kolkata')
        }));
      }
      return data;
    } catch {
      return null;
    }
  }

  return {
    get approvalState() { return approvalState; },
    get approvals() { return approvals; },
    get geminiUsage() { return geminiUsage; },
    get usageSummary() { return usageSummary; },
    get deliveries() { return deliveries; },
    get deliveryPartitions() { return deliveryPartitions; },
    get pendingReconciliation() { return pendingReconciliation; },
    get analyticsMetrics() { return analyticsMetrics; },
    get analyticsSummary() { return analyticsSummary; },
    get cadenceRules() { return cadenceRules; },
    get autopilotGrants() { return autopilotGrants; },
    get autopilotAudit() { return autopilotAudit; },
    get autopilot() { return autopilot; },
    get hasActiveAutopilot() { return hasActiveAutopilot; },
    get templates() { return templates; },
    get hashtagGroups() { return hashtagGroups; },
    get pillarSlots() { return pillarSlots; },
    get mediaLibrary() { return mediaLibrary; },
    get workspacePolicy() { return workspacePolicy; },
    get notificationConfig() { return notificationConfig; },

    approve() {
      approvalState = 'approved';
    },
    reject() {
      approvalState = 'rejected';
    },
    skipSlot() {
      approvalState = 'skipped';
    },
    recordGeminiUsage(entry: GeminiUsageEntry) {
      geminiUsage = [entry, ...geminiUsage];
    },
    checkPreflight(platform: TargetPlatform, caption: string, media: MediaAssetRef[]) {
      return evaluateFrontendPreflight(platform, caption, media);
    },
    setDeliveries(next: DestinationRecord[]) {
      deliveries = next;
    },
    reconcile(deliveryId: string, resolution: { confirmedExternalPostId?: string; markSkipped?: boolean }) {
      deliveries = deliveries.map(d => (d.id === deliveryId ? reconcileDeliveryRecord(d, resolution) : d));
    },
    revokeAutopilot(nowIso = new Date().toISOString()) {
      autopilot = revokeAllAutopilot(autopilot, nowIso);
    },

    async requestAIVariants(payload: Record<string, unknown>) {
      const data = await requestPersonalOS<{ variants: Record<string, string>; usage: GeminiUsageEntry }>('POST', '/ai/variants', payload, fetchFn);
      if (data.usage) {
        geminiUsage = [data.usage, ...geminiUsage];
      }
      return data;
    },
    async loadApprovalsRemote(workspaceId: string, stateFilter = '') {
      const qs = new URLSearchParams({ workspace_id: workspaceId });
      if (stateFilter) qs.set('state', stateFilter);
      const data = await requestPersonalOS<{ approvals: Array<Record<string, unknown>>; total: number }>('GET', `/approvals?${qs.toString()}`, undefined, fetchFn);
      approvals = (data.approvals || []).map(a => ({
        publicationId: String(a.PublicationID || a.publication_id || ''),
        workspaceId: String(a.WorkspaceID || a.workspace_id || workspaceId),
        state: String(a.State || a.state || 'pending_approval') as ApprovalState,
        approvedByUserId: String(a.ApprovedByUserID || a.approved_by_user_id || ''),
        reason: String(a.Reason || a.reason || '')
      }));
      return data;
    },
    async approvePostRemote(postId: string, workspaceId: string, userId: string, reason: string) {
      const data = await requestPersonalOS<Record<string, unknown>>('POST', `/posts/${postId}/approve`, { workspace_id: workspaceId, user_id: userId, reason }, fetchFn);
      approvalState = 'approved';
      approvals = [
        { publicationId: postId, workspaceId, state: 'approved', approvedByUserId: userId, reason },
        ...approvals.filter(a => a.publicationId !== postId)
      ];
      return data;
    },
    async rejectPostRemote(postId: string, workspaceId: string, userId: string, reason: string) {
      const data = await requestPersonalOS<Record<string, unknown>>('POST', `/posts/${postId}/reject`, { workspace_id: workspaceId, user_id: userId, reason }, fetchFn);
      approvalState = 'rejected';
      approvals = [
        { publicationId: postId, workspaceId, state: 'rejected', approvedByUserId: userId, reason },
        ...approvals.filter(a => a.publicationId !== postId)
      ];
      return data;
    },
    async loadDeliveriesRemote(workspaceId: string, stateFilter = '') {
      const qs = new URLSearchParams({ workspace_id: workspaceId });
      if (stateFilter) qs.set('state', stateFilter);
      const data = await requestPersonalOS<{ deliveries: Array<Record<string, unknown>>; total: number }>('GET', `/deliveries?${qs.toString()}`, undefined, fetchFn);
      deliveries = (data.deliveries || []).map(d => ({
        id: String(d.ID || d.id || ''),
        platform: String(d.Platform || d.platform || 'linkedin') as TargetPlatform,
        state: String(d.State || d.state || 'scheduled') as DestinationRecord['state'],
        externalPostId: String(d.ExternalPostID || d.external_post_id || ''),
        reconciliationRequired: Boolean(d.ReconciliationRequired ?? d.reconciliation_required ?? false)
      }));
      return data;
    },
    async reconcileDeliveryRemote(deliveryId: string, payload: Record<string, unknown>) {
      return requestPersonalOS<Record<string, unknown>>('POST', `/deliveries/${deliveryId}/reconcile`, payload, fetchFn);
    },
    async retryFailedDeliveryRemote(deliveryId: string, payload: Record<string, unknown>) {
      return requestPersonalOS<Record<string, unknown>>('POST', `/deliveries/${deliveryId}/retry-failed`, payload, fetchFn);
    },
    async saveTemplateRemote(payload: { workspace_id: string; name: string; body: string; pillar_label?: string }) {
      const data = await requestPersonalOS<{ Name: string; Body: string; PillarLabel?: string; RequiredVariables?: string[] }>('POST', '/templates', payload, fetchFn);
      const entry: SavedTemplateEntry = {
        name: data.Name || payload.name,
        body: data.Body || payload.body,
        pillarLabel: data.PillarLabel || payload.pillar_label,
        requiredVariables: data.RequiredVariables || []
      };
      templates = [entry, ...templates.filter(t => t.name !== entry.name)];
      return data;
    },
    async renderTemplateRemote(payload: Record<string, unknown>) {
      return requestPersonalOS<{ rendered: string }>('POST', '/templates/render', payload, fetchFn);
    },
    async saveHashtagGroupRemote(payload: { workspace_id: string; platform: TargetPlatform; name: string; tags: string[] }) {
      const data = await requestPersonalOS<{ group: { Platform: TargetPlatform; Name: string; Tags: string[] }; formatted: string }>('POST', '/hashtags', payload, fetchFn);
      const entry: SavedHashtagGroupEntry = {
        platform: data.group?.Platform || payload.platform,
        name: data.group?.Name || payload.name,
        tags: data.group?.Tags || payload.tags
      };
      hashtagGroups = [entry, ...hashtagGroups.filter(g => !(g.platform === entry.platform && g.name === entry.name))];
      return data;
    },
    async enqueuePillarSlotRemote(payload: {
      id?: string;
      workspace_id: string;
      pillar_label: string;
      topic_prompt: string;
      target_platforms: TargetPlatform[];
    }) {
      const data = await requestPersonalOS<{
        ID: string;
        PillarLabel: string;
        TopicPrompt: string;
        TargetPlatforms: TargetPlatform[];
        Status: 'draft_queued' | 'draft_created' | 'skipped';
      }>('POST', '/pillars', payload, fetchFn);
      const entry: DraftPillarSlotEntry = {
        id: data.ID || payload.id || `slot-${Date.now()}`,
        pillarLabel: data.PillarLabel || payload.pillar_label,
        topicPrompt: data.TopicPrompt || payload.topic_prompt,
        targetPlatforms: data.TargetPlatforms || payload.target_platforms,
        status: data.Status || 'draft_queued'
      };
      pillarSlots = [entry, ...pillarSlots];
      return data;
    },
    async skipPillarSlotRemote(slotId: string, workspaceId: string, reason = 'skipped by user') {
      const data = await requestPersonalOS<{ id: string; status: string }>('POST', `/pillars/slots/${slotId}/skip`, { workspace_id: workspaceId, reason }, fetchFn);
      pillarSlots = pillarSlots.map(s => (s.id === slotId ? { ...s, status: 'skipped' } : s));
      return data;
    },
    async registerMediaAssetRemote(payload: {
      workspace_id: string;
      content_sha256: string;
      original_filename: string;
      mime_type: string;
      tags: string[];
      collection_name: string;
      is_favorite: boolean;
      source_attribution: string;
    }) {
      const data = await requestPersonalOS<Record<string, unknown>>('POST', '/media/assets', { ...payload, provenance: 'user_original', is_immutable: true }, fetchFn);
      const item: MediaLibraryItem = {
        id: String(data.id || `asset-${Date.now()}`),
        filename: payload.original_filename,
        provenance: 'user_original',
        immutable: true,
        contentSha256: payload.content_sha256,
        tags: payload.tags,
        collectionName: payload.collection_name,
        isFavorite: payload.is_favorite,
        sourceAttribution: payload.source_attribution
      };
      mediaLibrary = [item, ...mediaLibrary.filter(m => m.contentSha256 !== item.contentSha256)];
      return data;
    },
    async organizeMediaAssetRemote(
      assetId: string,
      payload: { workspace_id: string; tags: string[]; collection_name: string; is_favorite: boolean; source_attribution: string }
    ) {
      const data = await requestPersonalOS<Record<string, unknown>>('PATCH', `/media/assets/${assetId}/organize`, payload, fetchFn);
      mediaLibrary = mediaLibrary.map(m =>
        m.id === assetId
          ? {
              ...m,
              tags: payload.tags,
              collectionName: payload.collection_name,
              isFavorite: payload.is_favorite,
              sourceAttribution: payload.source_attribution
            }
          : m
      );
      return data;
    },
    async saveNotificationConfigRemote(cfg: NotificationConfigState) {
      const data = await requestPersonalOS<NotificationConfigState>('POST', '/notifications/config', cfg, fetchFn);
      notificationConfig = data;
      return data;
    },
    async testNotificationDispatchRemote(payload: { workspace_id: string; title: string; body: string; urgent?: boolean }) {
      return requestPersonalOS<{
        dry_run: boolean;
        sent_count: number;
        suppressed: boolean;
        redacted_title: string;
        redacted_body: string;
        channels: string[];
      }>('POST', '/notifications/test-dispatch', payload, fetchFn);
    },
    async ingestOfficialAnalyticsRemote(payload: {
      workspace_id: string;
      publication_id: string;
      platform: TargetPlatform;
      external_post_id: string;
      impressions: number;
      likes: number;
      comments: number;
      shares: number;
    }) {
      const data = await requestPersonalOS<Record<string, unknown>>(
        'POST',
        '/analytics/ingest',
        { ...payload, source: 'official_api' },
        fetchFn
      );
      analyticsMetrics = [
        {
          publicationId: payload.publication_id,
          platform: payload.platform,
          externalPostId: payload.external_post_id,
          source: 'official_api',
          impressions: payload.impressions,
          likes: payload.likes,
          comments: payload.comments,
          shares: payload.shares
        },
        ...analyticsMetrics
      ];
      return data;
    },
    async loadAnalyticsMetricsRemote(workspaceId: string, platform = '') {
      const qs = new URLSearchParams({ workspace_id: workspaceId });
      if (platform) qs.set('platform', platform);
      const data = await requestPersonalOS<{ metrics: Array<Record<string, unknown>>; total: number; summaries: Record<string, unknown> }>(
        'GET',
        `/analytics/metrics?${qs.toString()}`,
        undefined,
        fetchFn
      );
      analyticsMetrics = (data.metrics || []).map(m => ({
        publicationId: String(m.PublicationID || m.publication_id || ''),
        platform: String(m.Platform || m.platform || 'linkedin') as TargetPlatform,
        externalPostId: String(m.ExternalPostID || m.external_post_id || ''),
        source: String(m.Source || m.source || 'official_api'),
        impressions: Number(m.Impressions || m.impressions || 0),
        likes: Number(m.Likes || m.likes || 0),
        comments: Number(m.Comments || m.comments || 0),
        shares: Number(m.Shares || m.shares || 0)
      }));
      return data;
    },
    async fetchRecommendationsRemote(payload: Record<string, unknown>) {
      return requestPersonalOS<Record<string, unknown>>('POST', '/recommendations', payload, fetchFn);
    },
    async loadAutopilotGrantsRemote(workspaceId: string) {
      const qs = new URLSearchParams({ workspace_id: workspaceId });
      const data = await requestPersonalOS<{ grants: Array<Record<string, unknown>>; total: number }>('GET', `/autopilot/grants?${qs.toString()}`, undefined, fetchFn);
      autopilotGrants = (data.grants || []).map(g => ({
        platform: String(g.Platform || g.platform || 'linkedin') as TargetPlatform,
        enabled: Boolean(g.Enabled ?? g.enabled ?? false),
        allowedCategories: (g.AllowedCategories || g.allowed_categories || []) as string[],
        maxAutoPerDay: Number(g.MaxAutoPerDay ?? g.max_auto_per_day ?? 1),
        maxAutoPerWeek: Number(g.MaxAutoPerWeek ?? g.max_auto_per_week ?? 3),
        revokedAt: (g.RevokedAt || g.revoked_at || null) as string | null
      }));
      const nextMap = { ...autopilot.enabledByPlatform };
      for (const g of autopilotGrants) {
        nextMap[g.platform] = g.enabled;
      }
      autopilot = { ...autopilot, enabledByPlatform: nextMap };
      return data;
    },
    async saveAutopilotGrantRemote(payload: {
      workspace_id: string;
      platform: TargetPlatform;
      enabled: boolean;
      allowed_categories: string[];
      max_auto_per_day: number;
      max_auto_per_week: number;
      reason?: string;
    }) {
      const data = await requestPersonalOS<Record<string, unknown>>('POST', '/autopilot/grants', payload, fetchFn);
      const entry: AutopilotGrantRecord = {
        platform: payload.platform,
        enabled: payload.enabled,
        allowedCategories: payload.allowed_categories,
        maxAutoPerDay: payload.max_auto_per_day,
        maxAutoPerWeek: payload.max_auto_per_week,
        revokedAt: null
      };
      autopilotGrants = [entry, ...autopilotGrants.filter(g => g.platform !== entry.platform)];
      autopilot = {
        ...autopilot,
        enabledByPlatform: { ...autopilot.enabledByPlatform, [payload.platform]: payload.enabled }
      };
      return data;
    },
    async loadAutopilotAuditRemote(workspaceId: string, platform = '') {
      const qs = new URLSearchParams({ workspace_id: workspaceId });
      if (platform) qs.set('platform', platform);
      const data = await requestPersonalOS<{ entries: Array<Record<string, unknown>>; total: number }>('GET', `/autopilot/audit?${qs.toString()}`, undefined, fetchFn);
      autopilotAudit = (data.entries || []).map(e => ({
        publicationId: String(e.PublicationID || e.publication_id || ''),
        platform: String(e.Platform || e.platform || ''),
        category: String(e.Category || e.category || ''),
        allowed: Boolean(e.Allowed ?? e.allowed ?? false),
        decisionReason: String(e.DecisionReason || e.decision_reason || ''),
        decidedAt: String(e.DecidedAt || e.decided_at || '')
      }));
      return data;
    },
    async revokeAutopilotRemote(workspaceId: string, platform?: TargetPlatform, reason = 'manual revocation') {
      const data = await requestPersonalOS<{ revoked: boolean; revoked_at: string }>('POST', '/autopilot/revoke', { workspace_id: workspaceId, platform, reason }, fetchFn);
      autopilot = revokeAllAutopilot(autopilot, data.revoked_at || new Date().toISOString());
      return data;
    },
    async runSandboxPublishDryRunRemote(payload: {
      workspace_id: string;
      publication_id: string;
      platform: TargetPlatform;
      caption: string;
      approval_state: ApprovalState;
      notify_body?: string;
    }) {
      return requestPersonalOS<Record<string, unknown>>('POST', '/sandbox/publish-dry-run', payload, fetchFn);
    },
    async loadWorkspacePolicyRemote(workspaceId: string) {
      const data = await requestPersonalOS<WorkspacePolicyState>(
        'GET',
        `/policy?workspace_id=${encodeURIComponent(workspaceId)}`,
        undefined,
        fetchFn
      );
      workspacePolicy = {
        workspace_id: data.workspace_id || workspaceId,
        human_approval_required: Boolean(data.human_approval_required),
        allow_synthetic_media: Boolean(data.allow_synthetic_media),
        workspace_paused: Boolean(data.workspace_paused),
        paused_platforms: Array.isArray(data.paused_platforms) ? data.paused_platforms : []
      };
      return workspacePolicy;
    },
    async saveWorkspacePolicyRemote(payload: {
      workspace_id: string;
      human_approval_required?: boolean;
      allow_synthetic_media?: boolean;
      workspace_paused?: boolean;
      paused_platforms?: string[];
    }) {
      const data = await requestPersonalOS<WorkspacePolicyState>('POST', '/policy', payload, fetchFn);
      workspacePolicy = {
        workspace_id: data.workspace_id || payload.workspace_id,
        human_approval_required: Boolean(data.human_approval_required),
        allow_synthetic_media: Boolean(data.allow_synthetic_media),
        workspace_paused: Boolean(data.workspace_paused),
        paused_platforms: Array.isArray(data.paused_platforms) ? data.paused_platforms : []
      };
      return workspacePolicy;
    },
    async loadTemplatesRemote(workspaceId: string) {
      try {
        const data = await requestPersonalOS<{ templates?: Array<Record<string, unknown>> }>(
          'GET',
          `/templates?workspace_id=${encodeURIComponent(workspaceId)}`,
          undefined,
          fetchFn
        );
        if (Array.isArray(data.templates)) {
          templates = data.templates.map((t) => ({
            name: String(t.name ?? t.Name ?? ''),
            body: String(t.body ?? t.Body ?? ''),
            pillarLabel: String(t.pillar_label ?? t.PillarLabel ?? ''),
            requiredVariables: Array.isArray(t.required_variables)
              ? (t.required_variables as string[])
              : Array.isArray(t.RequiredVariables)
                ? (t.RequiredVariables as string[])
                : []
          }));
        }
        return data;
      } catch {
        return null;
      }
    },
    async loadHashtagGroupsRemote(workspaceId: string, platform = '') {
      try {
        const qs = new URLSearchParams({ workspace_id: workspaceId });
        if (platform) qs.set('platform', platform);
        const data = await requestPersonalOS<{ groups?: Array<Record<string, unknown>> }>(
          'GET',
          `/hashtags?${qs.toString()}`,
          undefined,
          fetchFn
        );
        if (Array.isArray(data.groups)) {
          hashtagGroups = data.groups.map((g) => ({
            platform: String(g.platform ?? g.Platform ?? 'linkedin') as TargetPlatform,
            name: String(g.name ?? g.Name ?? ''),
            tags: Array.isArray(g.tags)
              ? (g.tags as string[])
              : Array.isArray(g.Tags)
                ? (g.Tags as string[])
                : []
          }));
        }
        return data;
      } catch {
        return null;
      }
    },
    async loadPillarSlotsRemote(workspaceId: string, status = '') {
      try {
        const qs = new URLSearchParams({ workspace_id: workspaceId });
        if (status) qs.set('status', status);
        const data = await requestPersonalOS<{ slots?: Array<Record<string, unknown>> }>(
          'GET',
          `/pillars?${qs.toString()}`,
          undefined,
          fetchFn
        );
        if (Array.isArray(data.slots)) {
          pillarSlots = data.slots.map((s) => ({
            id: String(s.id ?? s.ID ?? ''),
            pillarLabel: String(s.pillar_label ?? s.PillarLabel ?? ''),
            topicPrompt: String(s.topic_prompt ?? s.TopicPrompt ?? ''),
            targetPlatforms: (Array.isArray(s.target_platforms)
              ? s.target_platforms
              : Array.isArray(s.TargetPlatforms)
                ? s.TargetPlatforms
                : []) as TargetPlatform[],
            status: String(s.status ?? s.Status ?? 'draft_queued') as DraftPillarSlotEntry['status']
          }));
        }
        return data;
      } catch {
        return null;
      }
    },
    loadCadenceRulesRemote,
    async saveCadenceRuleRemote(payload: {
      workspace_id: string;
      platform: string;
      enabled: boolean;
      max_posts_per_week: number;
      min_hours_between_posts: number;
      preferred_start_hour: number;
      preferred_end_hour: number;
      timezone: string;
    }) {
      try {
        const saved = await requestPersonalOS<Record<string, unknown>>(
          'POST',
          '/cadence/rules',
          payload,
          fetchFn
        );
        await loadCadenceRulesRemote(payload.workspace_id);
        return saved;
      } catch {
        return null;
      }
    },
    async loadMediaAssetsRemote(workspaceId: string) {
      try {
        const data = await requestPersonalOS<{ assets?: Array<Record<string, unknown>> }>(
          'GET',
          `/media/assets?workspace_id=${encodeURIComponent(workspaceId)}`,
          undefined,
          fetchFn
        );
        if (Array.isArray(data.assets)) {
          mediaLibrary = data.assets.map((a) => ({
            id: String(a.id ?? ''),
            filename: String(a.original_filename ?? a.filename ?? ''),
            provenance: (a.provenance as 'user_original' | 'ai_generated') || 'user_original',
            immutable: Boolean(a.is_immutable ?? a.immutable ?? true),
            contentSha256: String(a.content_sha256 ?? ''),
            tags: Array.isArray(a.tags) ? (a.tags as string[]) : [],
            collectionName: String(a.collection_name ?? ''),
            isFavorite: Boolean(a.is_favorite ?? false),
            sourceAttribution: String(a.source_attribution ?? '')
          }));
        }
        return data;
      } catch {
        return null;
      }
    },
    async loadNotificationConfigRemote(workspaceId: string) {
      try {
        const data = await requestPersonalOS<Record<string, unknown>>(
          'GET',
          `/notifications/config?workspace_id=${encodeURIComponent(workspaceId)}`,
          undefined,
          fetchFn
        );
        if (data && typeof data === 'object') {
          const qh = (data.quiet_hours && typeof data.quiet_hours === 'object'
            ? data.quiet_hours
            : {}) as Record<string, unknown>;
          notificationConfig = {
            workspace_id: String(data.workspace_id ?? workspaceId),
            sandbox_mode: Boolean(data.sandbox_mode ?? true),
            quiet_hours: {
              enabled: Boolean(qh.enabled ?? true),
              start_hour: Number(qh.start_hour ?? 22),
              end_hour: Number(qh.end_hour ?? 8),
              timezone: String(qh.timezone ?? 'Asia/Kolkata')
            },
            enabled_channels: Array.isArray(data.enabled_channels)
              ? (data.enabled_channels as string[])
              : ['in_app'],
            min_severity: (data.min_severity as 'info' | 'warning' | 'urgent') || 'warning'
          };
        }
        return data;
      } catch {
        return null;
      }
    }
  };
}

export const personalOSStore = createPersonalOSStore();
