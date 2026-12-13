export type TargetPlatform = 'instagram' | 'facebook' | 'threads' | 'x' | 'linkedin';
export type ApprovalState = 'pending_approval' | 'approved' | 'rejected' | 'skipped';
export type DeliveryState =
  | 'pending_approval'
  | 'scheduled'
  | 'dispatching'
  | 'published'
  | 'failed_confirmed'
  | 'uncertain_timeout'
  | 'skipped';

export interface MediaAssetRef {
  id: string;
  filename: string;
  provenance: 'user_original' | 'ai_generated' | 'stock_media';
  immutable: boolean;
}

export interface MediaLibraryItem extends MediaAssetRef {
  contentSha256: string;
  tags: string[];
  collectionName: string;
  isFavorite: boolean;
  sourceAttribution: string;
}

export interface GeminiUsageEntry {
  model: string;
  executionMode: 'live' | 'deterministic_fallback';
  promptTokens: number;
  outputTokens: number;
  estimatedCostUsd: number;
}

export interface DestinationRecord {
  id: string;
  platform: TargetPlatform;
  state: DeliveryState;
  externalPostId?: string;
  reconciliationRequired: boolean;
}

export interface ApprovalRecord {
  publicationId: string;
  workspaceId: string;
  state: ApprovalState;
  approvedByUserId?: string;
  reason?: string;
}

export interface OfficialAnalyticsEntry {
  publicationId: string;
  platform: TargetPlatform;
  externalPostId: string;
  source: string;
  impressions: number;
  likes: number;
  comments: number;
  shares: number;
}

export interface AutopilotGrantRecord {
  platform: TargetPlatform;
  enabled: boolean;
  allowedCategories: string[];
  maxAutoPerDay: number;
  maxAutoPerWeek: number;
  revokedAt?: string | null;
}

export interface AutopilotAuditRecord {
  publicationId: string;
  platform: string;
  category: string;
  allowed: boolean;
  decisionReason: string;
  decidedAt: string;
}

export interface SandboxDryRunSummary {
  sandboxMode: boolean;
  externalNetworkCalls: number;
  dispatched: boolean;
  blockedStages: string[];
}

export interface AutopilotState {
  enabledByPlatform: Record<TargetPlatform, boolean>;
  revokedAt: string | null;
}

export interface PreflightEvaluation {
  passed: boolean;
  recommendSkip: boolean;
  reasons: string[];
}

const MAX_CHARS: Record<TargetPlatform, number> = {
  instagram: 2200,
  facebook: 63206,
  threads: 500,
  x: 280,
  linkedin: 3000
};

export function evaluateFrontendPreflight(
  platform: TargetPlatform,
  caption: string,
  media: MediaAssetRef[]
): PreflightEvaluation {
  const reasons: string[] = [];
  let recommendSkip = false;
  const trimmed = caption.trim();

  if (!trimmed) {
    reasons.push(`Caption is empty for ${platform}.`);
    recommendSkip = true;
  }
  if (trimmed.length > MAX_CHARS[platform]) {
    reasons.push(`Caption exceeds ${platform} limit of ${MAX_CHARS[platform]} characters.`);
  }
  if (media.some(m => m.provenance === 'ai_generated')) {
    reasons.push('Synthetic AI images are blocked for ordinary personal posts.');
  }

  const authenticCount = media.filter(m => m.provenance === 'user_original' && m.immutable).length;
  if (platform === 'instagram' && authenticCount === 0) {
    reasons.push('Instagram requires authentic user media. Attach an original file or skip this slot.');
    recommendSkip = true;
  }

  return { passed: reasons.length === 0, recommendSkip, reasons };
}

export function summarizeGeminiUsage(entries: GeminiUsageEntry[]) {
  const totalTokens = entries.reduce((sum, e) => sum + e.promptTokens + e.outputTokens, 0);
  const totalCostUsd = Number(entries.reduce((sum, e) => sum + e.estimatedCostUsd, 0).toFixed(6));
  const fallbackCount = entries.filter(e => e.executionMode === 'deterministic_fallback').length;
  return { calls: entries.length, totalTokens, totalCostUsd, fallbackCount };
}

export function reconcileDeliveryRecord(
  record: DestinationRecord,
  resolution: { confirmedExternalPostId?: string; markSkipped?: boolean }
): DestinationRecord {
  if (record.state !== 'uncertain_timeout') {
    throw new Error(`Delivery ${record.id} is not awaiting timeout reconciliation.`);
  }
  if (resolution.confirmedExternalPostId) {
    return {
      ...record,
      state: 'published',
      externalPostId: resolution.confirmedExternalPostId,
      reconciliationRequired: false
    };
  }
  if (resolution.markSkipped) {
    return {
      ...record,
      state: 'skipped',
      reconciliationRequired: false
    };
  }
  throw new Error('Provide confirmedExternalPostId or set markSkipped=true.');
}

export function revokeAllAutopilot(state: AutopilotState, nowIso: string): AutopilotState {
  return {
    enabledByPlatform: {
      instagram: false,
      facebook: false,
      threads: false,
      x: false,
      linkedin: false
    },
    revokedAt: nowIso
  };
}

export function filterMediaLibraryAssets(
  items: MediaLibraryItem[],
  filter: { tag?: string; collection?: string; favoriteOnly?: boolean }
): MediaLibraryItem[] {
  const wantTag = (filter.tag ?? '').trim().replace(/^#/, '').toLowerCase();
  const wantCol = (filter.collection ?? '').trim().toLowerCase();
  return items.filter(item => {
    if (filter.favoriteOnly && !item.isFavorite) return false;
    if (wantCol && item.collectionName.toLowerCase() !== wantCol) return false;
    if (wantTag && !item.tags.some(t => t.toLowerCase() === wantTag)) return false;
    return true;
  });
}

export function previewSecretRedaction(input: string): string {
  return input
    .replace(/AIza[0-9A-Za-z_-]{20,}/g, '[REDACTED]')
    .replace(/Bearer\s+[A-Za-z0-9\-._~+/]+=*/gi, '[REDACTED]')
    .replace(/(api[_-]?key|access[_-]?token|secret|password)\s*[:=]\s*[^\s,;"]+/gi, '$1=[REDACTED]');
}

export function summarizeOfficialAnalytics(entries: OfficialAnalyticsEntry[]) {
  const verified = entries.filter(e => e.source === 'official_api');
  const rejectedCount = entries.length - verified.length;
  const totalImpressions = verified.reduce((sum, e) => sum + e.impressions, 0);
  const totalEngagements = verified.reduce((sum, e) => sum + e.likes + e.comments + e.shares, 0);
  return {
    verifiedCount: verified.length,
    rejectedCount,
    totalImpressions,
    totalEngagements
  };
}

export function partitionDeliveriesForAction(records: DestinationRecord[]) {
  return {
    needsHumanReconciliation: records.filter(d => d.state === 'uncertain_timeout' || d.reconciliationRequired),
    retryableConfirmedFailures: records.filter(d => d.state === 'failed_confirmed' && !d.reconciliationRequired),
    published: records.filter(d => d.state === 'published')
  };
}

export function validateAutopilotGrantDraft(grant: AutopilotGrantRecord): { valid: boolean; errors: string[] } {
  const errors: string[] = [];
  if (grant.maxAutoPerDay < 0 || grant.maxAutoPerWeek < 0) {
    errors.push('Autopilot caps cannot be negative.');
  }
  if (grant.enabled) {
    if (grant.allowedCategories.filter(c => c.trim().length > 0).length === 0) {
      errors.push('Enabling bounded autopilot requires at least one allowed category.');
    }
    if (grant.maxAutoPerDay <= 0 || grant.maxAutoPerWeek <= 0) {
      errors.push('Enabling bounded autopilot requires positive daily and weekly caps.');
    }
  }
  return { valid: errors.length === 0, errors };
}

export function summarizeSandboxDryRun(result: {
  sandbox_mode: boolean;
  external_network_calls: number;
  preflight: { passed: boolean };
  approval_allowed: boolean;
  cadence: { decision?: string; Decision?: string };
  dispatched: boolean;
}): SandboxDryRunSummary {
  const blockedStages: string[] = [];
  if (!result.preflight.passed) blockedStages.push('preflight');
  if (!result.approval_allowed) blockedStages.push('approval');
  const cadenceDecision = result.cadence.decision ?? result.cadence.Decision ?? '';
  if (cadenceDecision && cadenceDecision !== 'publish') blockedStages.push('cadence');
  return {
    sandboxMode: result.sandbox_mode,
    externalNetworkCalls: result.external_network_calls,
    dispatched: result.dispatched,
    blockedStages
  };
}

export interface ComposerGuardrailBadge {
  preflightStatus: 'passed' | 'blocked_skip' | 'blocked';
  geminiSummary: string;
  usedFallback: boolean;
}

export function formatComposerGuardrailBadge(
  preflight: { passed: boolean; recommendSkip: boolean },
  usage: { model: string; executionMode: 'live' | 'deterministic_fallback'; promptTokens: number; outputTokens: number; estimatedCostUsd: number; fallbackReason?: string }
): ComposerGuardrailBadge {
  const preflightStatus = preflight.passed
    ? 'passed'
    : preflight.recommendSkip
      ? 'blocked_skip'
      : 'blocked';
  const totalTokens = usage.promptTokens + usage.outputTokens;
  const usedFallback = usage.executionMode === 'deterministic_fallback';
  const geminiSummary = usedFallback
    ? `${usage.model} · fallback (${usage.fallbackReason || 'deterministic_fallback'}) · 0 tok · $0.0000`
    : `${usage.model} · ${totalTokens} tok · $${usage.estimatedCostUsd.toFixed(4)}`;
  return { preflightStatus, geminiSummary, usedFallback };
}

const VALID_PERSONAL_OS_PLATFORMS = new Set<TargetPlatform>([
  'instagram',
  'facebook',
  'threads',
  'x',
  'linkedin'
]);

export function normalizePersonalOSPlatform(raw: unknown): TargetPlatform {
  const normalized = String(raw ?? '').trim().toLowerCase();
  if (normalized === 'twitter') return 'x';
  if (VALID_PERSONAL_OS_PLATFORMS.has(normalized as TargetPlatform)) {
    return normalized as TargetPlatform;
  }
  return 'instagram';
}

export function resolvePersonalOSWorkspaceId(search: string, fallback = 'ws-default'): string {
  const query = search.startsWith('?') ? search.slice(1) : search;
  const params = new URLSearchParams(query);
  const fromWorkspace = (params.get('workspace') ?? '').trim();
  if (fromWorkspace.length > 0) return fromWorkspace;
  const fromWorkspaceId = (params.get('workspace_id') ?? '').trim();
  if (fromWorkspaceId.length > 0) return fromWorkspaceId;
  return fallback;
}
