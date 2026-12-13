<script lang="ts">
	import { onMount } from 'svelte';
	import { createPersonalOSStore } from '#lib/stores/personal-os.svelte.ts';
	import { resolvePersonalOSWorkspaceId, type ApprovalState, type TargetPlatform } from '#lib/stores/personal-os.logic.ts';

	const store = createPersonalOSStore();
	let workspaceId = $state(
		typeof window !== 'undefined' ? resolvePersonalOSWorkspaceId(window.location.search) : 'ws-default'
	);

	let summary = $state<Record<string, unknown> | null>(null);
	let reviewPostId = $state('pub-current');
	let rejectReason = $state('Needs stronger authentic context');
	let templateName = $state('weekly-build');
	let templateBody = $state('Shipped {{feature}} for {{audience}}.');
	let templateFeature = $state('Personal Social OS guardrails');
	let templateAudience = $state('self-hosted creators');
	let renderedPreview = $state('');
	let hashtagPlatform = $state<TargetPlatform>('linkedin');
	let hashtagGroupName = $state('engineering');
	let hashtagTagsRaw = $state('golang, openpost');
	let pillarLabel = $state('build-in-public');
	let pillarPrompt = $state('Share authentic weekly progress without filler.');
	let pillarPlatform = $state<TargetPlatform>('linkedin');
	let mediaFilename = $state('assam-morning.jpg');
	let mediaCollection = $state('field-notes');
	let mediaTagsRaw = $state('assam, travel');
	let mediaAttribution = $state('Original camera upload');
	let notifyChannelsRaw = $state('in_app, email');
	let notifySeverity = $state<'info' | 'warning' | 'urgent'>('warning');
	let notifyTestOutput = $state<Record<string, unknown> | null>(null);
	let analyticsPlatform = $state<TargetPlatform>('linkedin');
	let analyticsExternalPostId = $state('li-post-101');
	let analyticsImpressions = $state(1200);
	let analyticsLikes = $state(48);
	let analyticsComments = $state(9);
	let analyticsShares = $state(5);
	let grantPlatform = $state<TargetPlatform>('linkedin');
	let grantEnabled = $state(false);
	let grantCategoriesRaw = $state('build-in-public');
	let grantMaxDay = $state(1);
	let grantMaxWeek = $state(3);
	let sandboxPlatform = $state<TargetPlatform>('linkedin');
	let sandboxCaption = $state('Authentic weekly progress update from Personal Social OS.');
	let sandboxApprovalState = $state<ApprovalState>('approved');
	let sandboxOutput = $state<Record<string, unknown> | null>(null);
	let recommendations = $state<Record<string, unknown> | null>(null);
	let statusMessage = $state('All personal-first guardrails active.');

	const allPlatforms: TargetPlatform[] = ['instagram', 'facebook', 'threads', 'x', 'linkedin'];
	let policyWorkspacePaused = $state(false);
	let policyHumanApprovalRequired = $state(true);
	let policyPausedPlatforms = $state<Record<string, boolean>>({
		instagram: false,
		facebook: false,
		threads: false,
		x: false,
		linkedin: false
	});

	async function handleSaveWorkspacePolicy() {
		const pausedList = allPlatforms.filter((p) => Boolean(policyPausedPlatforms[p]));
		try {
			await store.saveWorkspacePolicyRemote({
				workspace_id: workspaceId,
				workspace_paused: policyWorkspacePaused,
				human_approval_required: policyHumanApprovalRequired,
				paused_platforms: pausedList
			});
			const res = await fetch(`/api/v1/personal-os/summary?workspace_id=${encodeURIComponent(workspaceId)}`, {
				credentials: 'include',
				headers: { 'X-OpenPost-Caller': 'human_web' }
			});
			if (res.ok) {
				summary = (await res.json()) as Record<string, unknown>;
			}
			statusMessage = `Saved workspace policy (global_paused=${policyWorkspacePaused}, paused_platforms=${pausedList.join(', ') || 'none'}).`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not save workspace policy.';
		}
	}

	let cadencePlatform = $state('linkedin');
	let cadenceEnabled = $state(true);
	let cadenceMaxPerWeek = $state(3);
	let cadenceMinHours = $state(18);
	let cadenceStartHour = $state(9);
	let cadenceEndHour = $state(21);
	let cadenceTimezone = $state('Asia/Kolkata');

	async function saveCadenceRule() {
		await store.saveCadenceRuleRemote({
			workspace_id: workspaceId,
			platform: cadencePlatform,
			enabled: cadenceEnabled,
			max_posts_per_week: Number(cadenceMaxPerWeek),
			min_hours_between_posts: Number(cadenceMinHours),
			preferred_start_hour: Number(cadenceStartHour),
			preferred_end_hour: Number(cadenceEndHour),
			timezone: cadenceTimezone
		});
	}

	onMount(async () => {
		if (typeof window !== 'undefined') {
			workspaceId = resolvePersonalOSWorkspaceId(window.location.search);
		}
		try {
			const res = await fetch(`/api/v1/personal-os/summary?workspace_id=${encodeURIComponent(workspaceId)}`, {
				credentials: 'include',
				headers: { 'X-OpenPost-Caller': 'human_web' }
			});
			if (res.ok) {
				summary = (await res.json()) as Record<string, unknown>;
			}
			await Promise.allSettled([
				store.loadApprovalsRemote(workspaceId),
				store.loadDeliveriesRemote(workspaceId),
				store.loadAnalyticsMetricsRemote(workspaceId),
				store.loadCadenceRulesRemote(workspaceId),
				store.loadTemplatesRemote(workspaceId),
				store.loadHashtagGroupsRemote(workspaceId),
				store.loadPillarSlotsRemote(workspaceId),
				store.loadMediaAssetsRemote(workspaceId),
				store.loadNotificationConfigRemote(workspaceId),
				store.loadAutopilotGrantsRemote(workspaceId),
				store.loadAutopilotAuditRemote(workspaceId),
				store.loadWorkspacePolicyRemote(workspaceId).then((pol) => {
					policyWorkspacePaused = pol.workspace_paused;
					policyHumanApprovalRequired = pol.human_approval_required;
					for (const p of allPlatforms) {
						policyPausedPlatforms[p] = pol.paused_platforms.includes(p);
					}
				})
			]);
		} catch {
			statusMessage = 'Summary endpoint unavailable in static/offline mode; local store ready.';
		}
	});

	async function handleApprove() {
		try {
			await store.approvePostRemote(reviewPostId, workspaceId, 'human-reviewer', 'Reviewed in workspace');
			statusMessage = `Publication ${reviewPostId} approved by human reviewer.`;
		} catch {
			store.approve();
			statusMessage = 'Approved locally (server offline).';
		}
	}

	async function handleReject() {
		try {
			await store.rejectPostRemote(reviewPostId, workspaceId, 'human-reviewer', rejectReason);
			statusMessage = `Publication ${reviewPostId} rejected by human reviewer.`;
		} catch {
			store.reject();
			statusMessage = 'Rejected locally (server offline).';
		}
	}

	async function handleRefreshDeliveries() {
		try {
			await store.loadDeliveriesRemote(workspaceId);
			statusMessage = `Loaded ${store.deliveries.length} destination deliveries.`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not load deliveries.';
		}
	}

	async function handleIngestAnalytics() {
		try {
			await store.ingestOfficialAnalyticsRemote({
				workspace_id: workspaceId,
				publication_id: reviewPostId,
				platform: analyticsPlatform,
				external_post_id: analyticsExternalPostId,
				impressions: Number(analyticsImpressions),
				likes: Number(analyticsLikes),
				comments: Number(analyticsComments),
				shares: Number(analyticsShares)
			});
			statusMessage = `Recorded official_api analytics for ${analyticsPlatform} (${analyticsExternalPostId}).`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not ingest official analytics.';
		}
	}

	async function handleSaveAutopilotGrant() {
		const cats = grantCategoriesRaw.split(',').map((c) => c.trim()).filter(Boolean);
		try {
			await store.saveAutopilotGrantRemote({
				workspace_id: workspaceId,
				platform: grantPlatform,
				enabled: grantEnabled,
				allowed_categories: cats,
				max_auto_per_day: Number(grantMaxDay),
				max_auto_per_week: Number(grantMaxWeek),
				reason: 'Updated via human_web Personal OS workspace'
			});
			await store.loadAutopilotAuditRemote(workspaceId);
			statusMessage = `Updated bounded autopilot grant for ${grantPlatform} (enabled=${grantEnabled}).`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not update autopilot grant.';
		}
	}

	async function handleSandboxDryRun() {
		try {
			sandboxOutput = await store.runSandboxPublishDryRunRemote({
				workspace_id: workspaceId,
				publication_id: reviewPostId,
				platform: sandboxPlatform,
				caption: sandboxCaption,
				approval_state: sandboxApprovalState,
				notify_body: 'Dry-run check with Bearer sample_token_123'
			});
			statusMessage = `Completed sandbox publish dry-run for ${sandboxPlatform} (0 external network calls).`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Sandbox dry-run failed.';
		}
	}

	async function handleSaveTemplate() {
		try {
			await store.saveTemplateRemote({
				workspace_id: workspaceId,
				name: templateName,
				body: templateBody,
				pillar_label: pillarLabel
			});
			statusMessage = `Saved reusable template "${templateName}".`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not save template.';
		}
	}

	async function handleRenderTemplate() {
		try {
			const out = await store.renderTemplateRemote({
				template: { name: templateName, body: templateBody, required_variables: ['feature', 'audience'] },
				values: { feature: templateFeature, audience: templateAudience },
				platform: 'linkedin'
			});
			renderedPreview = out.rendered;
			statusMessage = 'Template rendered with strict variable validation.';
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Template validation failed.';
		}
	}

	async function handleSaveHashtagGroup() {
		const tags = hashtagTagsRaw.split(',').map((t) => t.trim()).filter(Boolean);
		try {
			await store.saveHashtagGroupRemote({
				workspace_id: workspaceId,
				platform: hashtagPlatform,
				name: hashtagGroupName,
				tags
			});
			statusMessage = `Saved hashtag group "${hashtagGroupName}" for ${hashtagPlatform}.`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not save hashtag group.';
		}
	}

	async function handleEnqueuePillarSlot() {
		try {
			await store.enqueuePillarSlotRemote({
				id: `slot-${Date.now()}`,
				workspace_id: workspaceId,
				pillar_label: pillarLabel,
				topic_prompt: pillarPrompt,
				target_platforms: [pillarPlatform]
			});
			statusMessage = `Queued draft-only pillar slot for "${pillarLabel}" (never auto-publishes).`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not enqueue draft pillar slot.';
		}
	}

	async function handleSkipPillarSlot(slotId: string) {
		try {
			await store.skipPillarSlotRemote(slotId, workspaceId, 'Skipped from Personal OS workspace');
			statusMessage = `Skipped draft slot ${slotId}.`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not skip draft slot.';
		}
	}

	async function handleRegisterMedia() {
		const tags = mediaTagsRaw.split(',').map((t) => t.trim()).filter(Boolean);
		const digest = Array.from({ length: 64 }, (_, i) => ((i + mediaFilename.length) % 16).toString(16)).join('');
		try {
			await store.registerMediaAssetRemote({
				workspace_id: workspaceId,
				content_sha256: digest,
				original_filename: mediaFilename,
				mime_type: 'image/jpeg',
				tags,
				collection_name: mediaCollection,
				is_favorite: true,
				source_attribution: mediaAttribution
			});
			statusMessage = `Registered immutable original media "${mediaFilename}" in ${mediaCollection}.`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not register media asset.';
		}
	}

	async function handleSaveNotifyConfig() {
		const channels = notifyChannelsRaw.split(',').map((c) => c.trim()).filter(Boolean);
		try {
			await store.saveNotificationConfigRemote({
				workspace_id: workspaceId,
				sandbox_mode: true,
				quiet_hours: { enabled: true, start_hour: 22, end_hour: 8, timezone: 'Asia/Kolkata' },
				enabled_channels: channels,
				min_severity: notifySeverity
			});
			statusMessage = `Saved notification config (${channels.join(', ')}, min severity: ${notifySeverity}).`;
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not save notification config.';
		}
	}

	async function handleNotifyDryRun() {
		try {
			notifyTestOutput = await store.testNotificationDispatchRemote({
				workspace_id: workspaceId,
				title: 'Dry-run alert check',
				body: 'Verified secret redaction for Bearer sample_token_123',
				urgent: true
			});
			statusMessage = 'Dry-run notification dispatched with secret redaction.';
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Dry-run dispatch failed.';
		}
	}

	async function handleLoadRecommendations() {
		try {
			recommendations = await store.fetchRecommendationsRemote({
				workspace_id: workspaceId,
				platform: analyticsPlatform,
				min_sample: 3
			});
			statusMessage = 'Loaded deterministic official-API recommendations.';
		} catch (err) {
			statusMessage = err instanceof Error ? err.message : 'Could not load recommendations.';
		}
	}

	async function handleRevokeAutopilot() {
		try {
			await store.revokeAutopilotRemote(workspaceId, undefined, 'Revoked from Personal OS workspace');
			await store.loadAutopilotAuditRemote(workspaceId);
			statusMessage = 'Autopilot revoked immediately across all platforms.';
		} catch {
			store.revokeAutopilot();
			statusMessage = 'Autopilot revoked locally.';
		}
	}
</script>

<svelte:head>
	<title>Personal Social OS · Guardrails &amp; Controls</title>
</svelte:head>

<section class="mx-auto max-w-5xl space-y-6 p-6">
	<header class="space-y-1 border-b pb-4">
		<div class="flex flex-wrap items-center justify-between gap-2">
			<p class="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Personal Social OS</p>
			<span class="rounded border px-2 py-0.5 text-xs font-mono text-muted-foreground" data-testid="personal-os-workspace-badge">
				workspace: {workspaceId}
			</span>
		</div>
		<h1 class="text-2xl font-semibold tracking-tight">Guardrails, Approvals, Autopilot &amp; Sandbox Dry-Run</h1>
		<p class="text-sm text-muted-foreground">{statusMessage}</p>
	</header>

	<div class="rounded-lg border bg-card p-4 space-y-3">
		<h2 class="text-base font-semibold">Workspace Pause &amp; Per-Platform Pause Controls (Human-Only)</h2>
		<p class="text-sm text-muted-foreground">
			Persisted in PostgreSQL (<code>personal_os_workspace_policies</code>) and honored live by the publisher hook. MCP and CLI callers receive 403 Forbidden.
		</p>
		<div class="flex flex-wrap items-center gap-4 text-sm">
			<label class="inline-flex items-center gap-2 font-medium">
				<input type="checkbox" bind:checked={policyWorkspacePaused} />
				Pause entire workspace
			</label>
			<label class="inline-flex items-center gap-2">
				<input type="checkbox" bind:checked={policyHumanApprovalRequired} />
				Require human approval before live dispatch
			</label>
		</div>
		<div class="flex flex-wrap items-center gap-3 text-sm">
			<span class="text-muted-foreground">Paused platforms:</span>
			{#each allPlatforms as plat}
				<label class="inline-flex items-center gap-1.5">
					<input type="checkbox" bind:checked={policyPausedPlatforms[plat]} />
					{plat}
				</label>
			{/each}
		</div>
		<div>
			<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleSaveWorkspacePolicy}>
				Save Workspace Policy
			</button>
		</div>
	</div>

	<div class="grid gap-4 md:grid-cols-2">
		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">1. Pending Approvals (Human-Only)</h2>
			<p class="text-sm text-muted-foreground">
				Current state: <strong>{store.approvalState}</strong> · Tracked approvals: <strong>{store.approvals.length}</strong>. MCP and CLI callers cannot approve or reject.
			</p>
			<div class="grid grid-cols-2 gap-2">
				<input class="rounded border px-2 py-1 text-sm" bind:value={reviewPostId} aria-label="Publication ID" />
				<input class="rounded border px-2 py-1 text-sm" bind:value={rejectReason} aria-label="Rejection reason" />
			</div>
			<div class="flex flex-wrap gap-2">
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleApprove}>
					Approve as human
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium text-destructive" onclick={handleReject}>
					Reject with reason
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={() => store.skipSlot()}>
					Skip slot
				</button>
			</div>
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">2. Delivery Reconciliation &amp; Gemini Cost</h2>
			<p class="text-sm text-muted-foreground">
				Needs reconciliation: <strong>{store.pendingReconciliation.length}</strong> · Retryable failures: <strong>{store.deliveryPartitions.retryableConfirmedFailures.length}</strong> · Published: <strong>{store.deliveryPartitions.published.length}</strong>
			</p>
			<p class="text-xs text-muted-foreground">
				Gemini calls: <strong>{store.usageSummary.calls}</strong> · Tokens: <strong>{store.usageSummary.totalTokens}</strong> · Est. USD: <strong>${store.usageSummary.totalCostUsd.toFixed(6)}</strong>
			</p>
			<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={handleRefreshDeliveries}>
				Refresh deliveries
			</button>
			{#if summary}
				<p class="text-xs text-muted-foreground">
					Provider: {summary.ai_provider} ({summary.ai_model}) · Sandbox: {String(summary.sandbox_mode)} · MCP tools: {summary.mcp_tools_count}
				</p>
			{/if}
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">3. Opt-In Bounded Autopilot &amp; Audit Trail</h2>
			<p class="text-sm text-muted-foreground">
				Active: <strong>{store.hasActiveAutopilot ? 'Yes (bounded)' : 'Off (default)'}</strong> · Audit entries: <strong>{store.autopilotAudit.length}</strong>. Human-only; MCP/CLI blocked.
			</p>
			<div class="grid grid-cols-2 gap-2">
				<select class="rounded border px-2 py-1 text-sm" bind:value={grantPlatform} aria-label="Autopilot platform">
					<option value="linkedin">linkedin</option>
					<option value="x">x</option>
					<option value="instagram">instagram</option>
					<option value="facebook">facebook</option>
					<option value="threads">threads</option>
				</select>
				<label class="flex items-center gap-2 text-sm">
					<input type="checkbox" bind:checked={grantEnabled} />
					<span>Opt-in enabled</span>
				</label>
			</div>
			<input class="w-full rounded border px-2 py-1 text-sm" bind:value={grantCategoriesRaw} aria-label="Allowed categories" />
			<div class="grid grid-cols-2 gap-2">
				<input type="number" class="rounded border px-2 py-1 text-xs" bind:value={grantMaxDay} aria-label="Max per day" />
				<input type="number" class="rounded border px-2 py-1 text-xs" bind:value={grantMaxWeek} aria-label="Max per week" />
			</div>
			<div class="flex flex-wrap gap-2">
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleSaveAutopilotGrant}>
					Save bounded grant
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium text-destructive" onclick={handleRevokeAutopilot}>
					Revoke autopilot now
				</button>
			</div>
			{#if store.autopilotAudit.length > 0}
				<ul class="space-y-1 text-xs text-muted-foreground">
					{#each store.autopilotAudit.slice(0, 4) as entry}
						<li><strong>{entry.platform}</strong> · {entry.allowed ? 'allowed' : 'blocked'} · {entry.decisionReason}</li>
					{/each}
				</ul>
			{/if}
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">4. Sandbox Publish Dry-Run (0 External Calls)</h2>
			<p class="text-sm text-muted-foreground">
				Exercises preflight → approval → cadence → SandboxDispatcher → redacted notification preview locally.
			</p>
			<div class="grid grid-cols-2 gap-2">
				<select class="rounded border px-2 py-1 text-sm" bind:value={sandboxPlatform} aria-label="Sandbox platform">
					<option value="linkedin">linkedin</option>
					<option value="x">x</option>
					<option value="instagram">instagram</option>
					<option value="facebook">facebook</option>
					<option value="threads">threads</option>
				</select>
				<select class="rounded border px-2 py-1 text-sm" bind:value={sandboxApprovalState} aria-label="Sandbox approval state">
					<option value="approved">approved</option>
					<option value="pending_approval">pending_approval</option>
					<option value="rejected">rejected</option>
				</select>
			</div>
			<input class="w-full rounded border px-2 py-1 text-sm" bind:value={sandboxCaption} aria-label="Sandbox caption" />
			<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleSandboxDryRun}>
				Run sandbox publish dry-run
			</button>
			{#if sandboxOutput}
				<pre class="overflow-x-auto rounded bg-muted p-2 text-xs">{JSON.stringify(sandboxOutput, null, 2)}</pre>
			{/if}
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">5. Official-API Analytics &amp; Recommendations</h2>
			<p class="text-sm text-muted-foreground">
				Verified official snapshots: <strong>{store.analyticsSummary.verifiedCount}</strong> · Impressions: <strong>{store.analyticsSummary.totalImpressions}</strong>
			</p>
			<div class="grid grid-cols-2 gap-2">
				<select class="rounded border px-2 py-1 text-sm" bind:value={analyticsPlatform} aria-label="Analytics platform">
					<option value="linkedin">linkedin</option>
					<option value="x">x</option>
					<option value="instagram">instagram</option>
					<option value="facebook">facebook</option>
					<option value="threads">threads</option>
				</select>
				<input class="rounded border px-2 py-1 text-sm" bind:value={analyticsExternalPostId} aria-label="External post ID" />
			</div>
			<div class="grid grid-cols-4 gap-2">
				<input type="number" class="rounded border px-2 py-1 text-xs" bind:value={analyticsImpressions} aria-label="Impressions" />
				<input type="number" class="rounded border px-2 py-1 text-xs" bind:value={analyticsLikes} aria-label="Likes" />
				<input type="number" class="rounded border px-2 py-1 text-xs" bind:value={analyticsComments} aria-label="Comments" />
				<input type="number" class="rounded border px-2 py-1 text-xs" bind:value={analyticsShares} aria-label="Shares" />
			</div>
			<div class="flex flex-wrap gap-2">
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleIngestAnalytics}>
					Ingest official_api snapshot
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={handleLoadRecommendations}>
					Check recommendations
				</button>
			</div>
			{#if recommendations}
				<pre class="overflow-x-auto rounded bg-muted p-2 text-xs">{JSON.stringify(recommendations, null, 2)}</pre>
			{/if}
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">6. Strict Template, Hashtags &amp; Pillars</h2>
			<input class="w-full rounded border px-2 py-1 text-sm" bind:value={templateName} aria-label="Template name" />
			<input class="w-full rounded border px-2 py-1 text-sm" bind:value={templateBody} aria-label="Template body" />
			<div class="grid grid-cols-2 gap-2">
				<input class="rounded border px-2 py-1 text-sm" bind:value={templateFeature} aria-label="Feature variable" />
				<input class="rounded border px-2 py-1 text-sm" bind:value={templateAudience} aria-label="Audience variable" />
			</div>
			<div class="flex flex-wrap gap-2">
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleRenderTemplate}>
					Render template
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={handleSaveTemplate}>
					Save template
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={handleSaveHashtagGroup}>
					Save hashtags
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={handleEnqueuePillarSlot}>
					Queue draft slot
				</button>
			</div>
			{#if renderedPreview}
				<p class="rounded bg-muted p-2 text-sm">{renderedPreview}</p>
			{/if}
			{#if store.pillarSlots.length > 0}
				<ul class="space-y-1 text-xs text-muted-foreground">
					{#each store.pillarSlots as slot}
						<li class="flex items-center justify-between gap-2">
							<span><strong>{slot.pillarLabel}</strong> ({slot.status})</span>
							{#if slot.status !== 'skipped'}
								<button type="button" class="rounded border px-2 py-0.5 text-xs" onclick={() => handleSkipPillarSlot(slot.id)}>
									Skip slot
								</button>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">7. Reusable Media Library (Immutable Originals)</h2>
			<div class="grid grid-cols-2 gap-2">
				<input class="rounded border px-2 py-1 text-sm" bind:value={mediaFilename} aria-label="Media filename" />
				<input class="rounded border px-2 py-1 text-sm" bind:value={mediaCollection} aria-label="Collection name" />
			</div>
			<input class="w-full rounded border px-2 py-1 text-sm" bind:value={mediaTagsRaw} aria-label="Media tags" />
			<input class="w-full rounded border px-2 py-1 text-sm" bind:value={mediaAttribution} aria-label="Source attribution" />
			<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleRegisterMedia}>
				Register authentic original
			</button>
		</div>

		<div class="rounded-lg border bg-card p-4 space-y-3">
			<h2 class="text-base font-semibold">8. Notifications, Quiet Hours &amp; Test Dispatch</h2>
			<div class="grid grid-cols-2 gap-2">
				<input class="rounded border px-2 py-1 text-sm" bind:value={notifyChannelsRaw} aria-label="Notification channels" />
				<select class="rounded border px-2 py-1 text-sm" bind:value={notifySeverity} aria-label="Minimum severity">
					<option value="info">info</option>
					<option value="warning">warning</option>
					<option value="urgent">urgent</option>
				</select>
			</div>
			<div class="flex flex-wrap gap-2">
				<button type="button" class="rounded border px-3 py-1.5 text-sm font-medium" onclick={handleSaveNotifyConfig}>
					Save quiet hours &amp; channels
				</button>
				<button type="button" class="rounded border px-3 py-1.5 text-sm" onclick={handleNotifyDryRun}>
					Run dry-run test
				</button>
			</div>
			{#if notifyTestOutput}
				<pre class="overflow-x-auto rounded bg-muted p-2 text-xs">{JSON.stringify(notifyTestOutput, null, 2)}</pre>
			{/if}
		</div>
	</div>
</section>

	<section class="rounded-lg border p-4 space-y-3" aria-label="Cadence and Preferred Windows">
		<div class="flex items-center justify-between">
			<h2 class="text-base font-semibold">Cadence &amp; Preferred Posting Windows (0077)</h2>
			<span class="text-xs opacity-70">{store.cadenceRules.length} configured</span>
		</div>
		<div class="grid gap-2 sm:grid-cols-3">
			<select class="rounded border px-2 py-1 text-sm" bind:value={cadencePlatform}>
				<option value="linkedin">LinkedIn</option>
				<option value="x">X</option>
				<option value="threads">Threads</option>
				<option value="instagram">Instagram</option>
				<option value="facebook">Facebook</option>
			</select>
			<input class="rounded border px-2 py-1 text-sm" type="number" min="0" bind:value={cadenceMaxPerWeek} placeholder="Max / week" />
			<input class="rounded border px-2 py-1 text-sm" type="number" min="0" bind:value={cadenceMinHours} placeholder="Min hours gap" />
			<input class="rounded border px-2 py-1 text-sm" type="number" min="0" max="23" bind:value={cadenceStartHour} placeholder="Start hour" />
			<input class="rounded border px-2 py-1 text-sm" type="number" min="0" max="23" bind:value={cadenceEndHour} placeholder="End hour" />
			<input class="rounded border px-2 py-1 text-sm" type="text" bind:value={cadenceTimezone} placeholder="Timezone (Asia/Kolkata)" />
		</div>
		<div class="flex items-center gap-3">
			<label class="flex items-center gap-1.5 text-xs">
				<input type="checkbox" bind:checked={cadenceEnabled} /> Enabled
			</label>
			<button type="button" class="rounded border px-3 py-1 text-xs font-medium" onclick={saveCadenceRule}>
				Save cadence rule
			</button>
		</div>
		{#if store.cadenceRules.length > 0}
			<ul class="space-y-1 text-xs">
				{#each store.cadenceRules as rule (rule.platform)}
					<li class="flex justify-between rounded border px-2 py-1">
						<span><strong>{rule.platform}</strong> · {rule.maxPostsPerWeek}/wk · {rule.minHoursBetweenPosts}h gap</span>
						<span>{rule.preferredStartHour}:00–{rule.preferredEndHour}:00 ({rule.timezone}) · {rule.enabled ? 'active' : 'paused'}</span>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
