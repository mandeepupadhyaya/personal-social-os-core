/**
 * Personal Social OS TypeScript API contract declarations (all 37 Huma v2 operations across 29 paths).
 */

export type PersonalOSPlatform = 'instagram' | 'facebook' | 'threads' | 'x' | 'linkedin';

export type PersonalOSApprovalState = 'pending_approval' | 'approved' | 'rejected' | 'skipped';

export type PersonalOSDeliveryState =
  | 'pending_approval'
  | 'scheduled'
  | 'dispatching'
  | 'published'
  | 'failed_confirmed'
  | 'uncertain_timeout'
  | 'skipped';

export type PersonalOSMediaProvenance = 'user_original' | 'ai_generated' | 'stock_media';

export interface PersonalOSApprovalRecord {
  PublicationID: string;
  WorkspaceID: string;
  State: PersonalOSApprovalState;
  ApprovedByUserID?: string;
  ApprovedAt?: string;
  Reason?: string;
}

export interface PersonalOSOfficialMetricSnapshot {
  WorkspaceID: string;
  PublicationID: string;
  Platform: PersonalOSPlatform;
  ExternalPostID: string;
  Source: 'official_api';
  Impressions: number;
  Likes: number;
  Comments: number;
  Shares: number;
  CollectedAt: string;
}

export interface PersonalOSAutopilotGrant {
  WorkspaceID: string;
  Platform: PersonalOSPlatform;
  Enabled: boolean;
  AllowedCategories: string[];
  MaxAutoPerDay: number;
  MaxAutoPerWeek: number;
  RevokedAt?: string | null;
}

export interface PersonalOSAutopilotAuditEntry {
  WorkspaceID: string;
  PublicationID: string;
  Platform: string;
  Category: string;
  Allowed: boolean;
  DecisionReason: string;
  DecidedAt: string;
}

export interface PersonalOSSandboxDryRunResult {
  sandbox_mode: boolean;
  external_network_calls: number;
  preflight: PersonalOSPreflightResult;
  approval_allowed: boolean;
  approval_error?: string;
  cadence: Record<string, unknown>;
  dispatched: boolean;
  external_post_id?: string;
  notification_preview: {
    redacted_title: string;
    redacted_body: string;
    sent_count: number;
    suppressed: boolean;
  };
}

export interface PersonalOSMediaLibraryAsset {
  id: string;
  workspace_id: string;
  media_id: string;
  content_sha256: string;
  provenance: PersonalOSMediaProvenance;
  is_immutable: boolean;
  original_filename: string;
  mime_type: string;
  byte_size: number;
  tags: string[];
  collection_name: string;
  is_favorite: boolean;
  source_attribution: string;
  updated_at: string;
}

export interface PersonalOSNotificationConfig {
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

export interface PersonalOSNotificationTestResult {
  dry_run: boolean;
  sent_count: number;
  suppressed: boolean;
  redacted_title: string;
  redacted_body: string;
  channels: string[];
}

export interface PersonalOSWorkspacePolicy {
  workspace_id: string;
  human_approval_required: boolean;
  allow_synthetic_media: boolean;
  workspace_paused: boolean;
  paused_platforms: string[];
  updated_at: string;
}

export interface PersonalOSCadenceRule {
  platform: PersonalOSPlatform;
  enabled: boolean;
  max_posts_per_week: number;
  min_hours_between_posts: number;
  allowed_weekdays?: number[];
  preferred_start_hour: number;
  preferred_end_hour: number;
  timezone?: string;
  rate_limited_until?: string;
}

export interface PersonalOSPreflightResult {
  platform: PersonalOSPlatform;
  passed: boolean;
  recommend_skip: boolean;
  blocking_reasons: string[];
}

export interface PersonalOSPaths {
  '/personal-os/summary': { get: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/policy': {
    get: { responses: { 200: { content: { 'application/json': PersonalOSWorkspacePolicy } } } };
    post: { responses: { 200: { content: { 'application/json': PersonalOSWorkspacePolicy } } } };
  };
  '/personal-os/preflight': { post: { responses: { 200: { content: { 'application/json': PersonalOSPreflightResult } } } } };
  '/personal-os/cadence/evaluate': { post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/cadence/rules': {
    get: { responses: { 200: { content: { 'application/json': { rules: PersonalOSCadenceRule[]; total: number } } } } };
    post: { responses: { 200: { content: { 'application/json': PersonalOSCadenceRule } } } };
  };
  '/personal-os/providers/health': { post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/ai/variants': { post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/approvals': { get: { responses: { 200: { content: { 'application/json': { approvals: PersonalOSApprovalRecord[]; total: number } } } } } };
  '/personal-os/posts/{id}/approve': { post: { parameters: { path: { id: string } }; responses: { 200: { content: { 'application/json': PersonalOSApprovalRecord } } } } };
  '/personal-os/posts/{id}/reject': { post: { parameters: { path: { id: string } }; responses: { 200: { content: { 'application/json': PersonalOSApprovalRecord } } } } };
  '/personal-os/deliveries': { get: { responses: { 200: { content: { 'application/json': { deliveries: Record<string, unknown>[]; total: number } } } } } };
  '/personal-os/deliveries/{id}/reconcile': { post: { parameters: { path: { id: string } }; responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/deliveries/{id}/retry-failed': { post: { parameters: { path: { id: string } }; responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/templates': {
    get: { responses: { 200: { content: { 'application/json': { templates: Record<string, unknown>[]; total: number } } } } };
    post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } };
  };
  '/personal-os/templates/render': { post: { responses: { 200: { content: { 'application/json': { rendered: string } } } } } };
  '/personal-os/hashtags': {
    get: { responses: { 200: { content: { 'application/json': { groups: Record<string, unknown>[]; total: number } } } } };
    post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } };
  };
  '/personal-os/pillars': {
    get: { responses: { 200: { content: { 'application/json': { slots: Record<string, unknown>[]; total: number } } } } };
    post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } };
  };
  '/personal-os/pillars/slots/{id}/skip': { post: { parameters: { path: { id: string } }; responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/media/assets': {
    get: { responses: { 200: { content: { 'application/json': { assets: PersonalOSMediaLibraryAsset[]; total: number } } } } };
    post: { responses: { 200: { content: { 'application/json': PersonalOSMediaLibraryAsset } } } };
  };
  '/personal-os/media/assets/{id}/organize': {
    patch: { parameters: { path: { id: string } }; responses: { 200: { content: { 'application/json': PersonalOSMediaLibraryAsset } } } };
  };
  '/personal-os/notifications/config': {
    get: { responses: { 200: { content: { 'application/json': PersonalOSNotificationConfig } } } };
    post: { responses: { 200: { content: { 'application/json': PersonalOSNotificationConfig } } } };
  };
  '/personal-os/notifications/test-dispatch': {
    post: { responses: { 200: { content: { 'application/json': PersonalOSNotificationTestResult } } } };
  };
  '/personal-os/analytics/ingest': { post: { responses: { 200: { content: { 'application/json': PersonalOSOfficialMetricSnapshot } } } } };
  '/personal-os/analytics/metrics': {
    get: { responses: { 200: { content: { 'application/json': { metrics: PersonalOSOfficialMetricSnapshot[]; total: number; summaries: Record<string, unknown> } } } } };
  };
  '/personal-os/recommendations': { post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/autopilot/grants': {
    get: { responses: { 200: { content: { 'application/json': { grants: PersonalOSAutopilotGrant[]; total: number } } } } };
    post: { responses: { 200: { content: { 'application/json': PersonalOSAutopilotGrant } } } };
  };
  '/personal-os/autopilot/audit': {
    get: { responses: { 200: { content: { 'application/json': { entries: PersonalOSAutopilotAuditEntry[]; total: number } } } } };
  };
  '/personal-os/autopilot/revoke': { post: { responses: { 200: { content: { 'application/json': Record<string, unknown> } } } } };
  '/personal-os/sandbox/publish-dry-run': { post: { responses: { 200: { content: { 'application/json': PersonalOSSandboxDryRunResult } } } } };
}
