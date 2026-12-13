<script lang="ts">
	import { personalOSStore } from '#lib/stores/personal-os.svelte.ts';
	import { evaluateFrontendPreflight, type TargetPlatform } from '#lib/stores/personal-os.logic.ts';

	interface Props {
		store?: ReturnType<typeof import('#lib/stores/personal-os.svelte.ts').createPersonalOSStore>;
		workspaceId?: string;
		publicationId?: string;
		platform?: TargetPlatform;
		caption?: string;
		hasAuthenticMedia?: boolean;
	}

	let {
		store = personalOSStore,
		workspaceId = 'ws-default',
		publicationId = '',
		platform = 'instagram',
		caption = '',
		hasAuthenticMedia = false
	}: Props = $props();

	let preflightResult = $state<{
		passed: boolean;
		recommendSkip: boolean;
		reasons: string[];
	} | null>(null);
	let geminiPreview = $state<{
		model: string;
		executionMode: string;
		totalTokens: number;
		costUsd: number;
		fallbackReason?: string;
		variants: Record<string, string>;
	} | null>(null);
	let busyPreflight = $state(false);
	let busyVariants = $state(false);
	let busyApproval = $state(false);
	let approvalFeedback = $state<string | null>(null);
	let lastLoadedApprovalKey = '';

	const displayedApprovalState = $derived(
		(publicationId.trim()
			? store.approvals.find((a) => a.publicationId === publicationId.trim())?.state
			: undefined) ?? store.approvalState
	);

	$effect(() => {
		const pubId = publicationId.trim();
		const wsId = workspaceId.trim();
		if (!pubId || !wsId || wsId === 'ws-default') return;
		const key = `${wsId}:${pubId}`;
		if (key === lastLoadedApprovalKey) return;
		lastLoadedApprovalKey = key;
		void store.loadApprovalsRemote(wsId).catch(() => {
			// Offline/static fallback keeps local approval state
		});
	});

	async function approveFromComposer() {
		const pubId = publicationId.trim();
		if (!pubId) {
			store.approve();
			approvalFeedback = 'Approved locally (save draft first to persist publication approval).';
			return;
		}
		busyApproval = true;
		approvalFeedback = null;
		try {
			await store.approvePostRemote(pubId, workspaceId, 'human-reviewer', 'Approved in composer');
			approvalFeedback = `Persisted human approval for ${pubId}.`;
		} catch (err) {
			const msg = err instanceof Error ? err.message : String(err);
			if (msg.includes('failed (')) {
				approvalFeedback = `Could not persist approval: ${msg}`;
			} else {
				store.approve();
				approvalFeedback = 'Approved locally (server unreachable).';
			}
		} finally {
			busyApproval = false;
		}
	}

	async function rejectFromComposer() {
		const pubId = publicationId.trim();
		if (!pubId) {
			store.reject();
			approvalFeedback = 'Rejected locally (save draft first to persist publication rejection).';
			return;
		}
		busyApproval = true;
		approvalFeedback = null;
		try {
			await store.rejectPostRemote(pubId, workspaceId, 'human-reviewer', 'Rejected in composer');
			approvalFeedback = `Persisted human rejection for ${pubId}.`;
		} catch (err) {
			const msg = err instanceof Error ? err.message : String(err);
			if (msg.includes('failed (')) {
				approvalFeedback = `Could not persist rejection: ${msg}`;
			} else {
				store.reject();
				approvalFeedback = 'Rejected locally (server unreachable).';
			}
		} finally {
			busyApproval = false;
		}
	}

	async function runLivePreflight() {
		busyPreflight = true;
		try {
			const media = hasAuthenticMedia
				? [{ original_filename: 'authentic-upload.jpg', mime_type: 'image/jpeg', provenance: 'user_original', is_immutable: true }]
				: [];
			const res = await fetch('/api/v1/personal-os/preflight', {
				method: 'POST',
				credentials: 'include',
				headers: { 'Content-Type': 'application/json', 'X-OpenPost-Caller': 'human_web' },
				body: JSON.stringify({ workspace_id: workspaceId, platform, caption, media })
			});
			if (res.ok) {
				const data = await res.json();
				preflightResult = {
					passed: Boolean(data.passed),
					recommendSkip: Boolean(data.recommend_skip),
					reasons: Array.isArray(data.blocking_reasons) ? data.blocking_reasons : []
				};
				return;
			}
		} catch {
			// Fall back to deterministic frontend preflight when offline
		} finally {
			busyPreflight = false;
		}
		const local = evaluateFrontendPreflight(
			platform,
			caption,
			hasAuthenticMedia ? [{ id: 'local-1', filename: 'authentic-upload.jpg', provenance: 'user_original', immutable: true }] : []
		);
		preflightResult = {
			passed: local.passed,
			recommendSkip: local.recommendSkip,
			reasons: local.reasons
		};
	}

	async function draftGeminiVariants() {
		busyVariants = true;
		try {
			const data = await store.requestAIVariants({
				workspace_id: workspaceId,
				source_title: caption.trim() || 'Authentic personal update',
				source_notes: caption.trim() || 'Share concise update without filler.',
				platforms: [platform, 'linkedin'],
				has_authentic_media: hasAuthenticMedia
			});
			if (data && data.usage) {
				const usage = data.usage as unknown as Record<string, unknown>;
				const promptTok = Number(usage.prompt_tokens ?? 0);
				const outTok = Number(usage.output_tokens ?? 0);
				geminiPreview = {
					model: String(usage.model ?? 'gemini-2.5-flash'),
					executionMode: String(usage.execution_mode ?? 'deterministic_fallback'),
					totalTokens: promptTok + outTok,
					costUsd: Number(usage.estimated_cost_usd ?? 0),
					fallbackReason: usage.fallback_reason ? String(usage.fallback_reason) : undefined,
					variants: (data.variants as Record<string, string>) || {}
				};
			}
		} catch {
			geminiPreview = {
				model: 'gemini-2.5-flash',
				executionMode: 'deterministic_fallback',
				totalTokens: 0,
				costUsd: 0,
				fallbackReason: 'offline_fallback',
				variants: { [platform]: caption.trim() || 'Authentic personal update' }
			};
		} finally {
			busyVariants = false;
		}
	}
</script>

<div class="mb-2 rounded-md border bg-card/80 p-2.5 text-xs space-y-2" data-testid="personal-os-guardrail-panel">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<span class="font-semibold">Personal Social OS</span>
		<span class="text-muted-foreground">
			Approval: <strong>{displayedApprovalState}</strong> · Gemini: ${store.usageSummary.totalCostUsd.toFixed(4)}
		</span>
	</div>
	{#if store.pendingReconciliation.length > 0}
		<p class="text-amber-700 dark:text-amber-400">
			{store.pendingReconciliation.length} delivery awaiting manual timeout reconciliation.
		</p>
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<button type="button" class="rounded border px-2 py-0.5 font-medium" disabled={busyApproval} onclick={approveFromComposer}>
			{busyApproval ? 'Saving...' : 'Approve'}
		</button>
		<button type="button" class="rounded border px-2 py-0.5 text-destructive" disabled={busyApproval} onclick={rejectFromComposer}>
			Reject
		</button>
		<button type="button" class="rounded border px-2 py-0.5" onclick={() => store.skipSlot()}>
			Skip slot
		</button>
		<button type="button" class="rounded border px-2 py-0.5" disabled={busyPreflight} onclick={runLivePreflight}>
			{busyPreflight ? 'Checking...' : 'Run preflight'}
		</button>
		<button type="button" class="rounded border px-2 py-0.5" disabled={busyVariants} onclick={draftGeminiVariants}>
			{busyVariants ? 'Drafting...' : 'Draft Gemini variants'}
		</button>
		<button type="button" class="rounded border px-2 py-0.5 text-destructive" onclick={() => store.revokeAutopilot()}>
			Revoke autopilot
		</button>
		<a class="ml-auto underline" href="/personal-os">Open Personal OS</a>
	</div>

	{#if approvalFeedback}
		<div class="rounded border bg-background/60 px-2 py-1 text-muted-foreground" data-testid="composer-approval-feedback">
			{approvalFeedback}
		</div>
	{/if}

	{#if preflightResult}
		<div class="rounded border bg-background/60 px-2 py-1.5" data-testid="composer-preflight-result">
			<span class="font-medium">
				Preflight ({platform}): {preflightResult.passed ? 'Passed' : 'Blocked'}
				{#if preflightResult.recommendSkip} · recommend_skip{/if}
			</span>
			{#if preflightResult.reasons.length > 0}
				<p class="text-amber-700 dark:text-amber-400 mt-0.5">{preflightResult.reasons.join(' · ')}</p>
			{/if}
		</div>
	{/if}

	{#if geminiPreview}
		<div class="rounded border bg-background/60 px-2 py-1.5 space-y-1" data-testid="composer-gemini-result">
			<div class="flex flex-wrap items-center justify-between gap-2 text-muted-foreground">
				<span>
					<strong>{geminiPreview.model}</strong> · {geminiPreview.totalTokens} tok · ${geminiPreview.costUsd.toFixed(4)}
				</span>
				{#if geminiPreview.executionMode === 'deterministic_fallback'}
					<span class="rounded border px-1.5 py-0.5 text-amber-700 dark:text-amber-400">
						fallback{geminiPreview.fallbackReason ? `: ${geminiPreview.fallbackReason}` : ''}
					</span>
				{/if}
			</div>
			{#each Object.entries(geminiPreview.variants) as [plat, text] (plat)}
				<p class="truncate"><strong>{plat}:</strong> {text}</p>
			{/each}
		</div>
	{/if}
</div>
