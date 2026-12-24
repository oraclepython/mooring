<script lang="ts">
	import { page } from '$app/state';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { api, problemOf, type Problem } from '../api/client';
	import { refreshDrift } from '../stores/drift';
	import { draftEtag } from '../api/etag';
	import { listFrom } from '../listquery';
	import type { components } from '../api/schema';
	import Confirm from './Confirm.svelte';
	import DeploymentChangesTab from './DeploymentChangesTab.svelte';
	import DeploymentFileTab from './DeploymentFileTab.svelte';
	import DeployResult from './DeployResult.svelte';
	import ProblemList from './ProblemList.svelte';
	import StatusChip from './StatusChip.svelte';
	import Tabs from './Tabs.svelte';

	type Deployment = components['schemas']['Deployment'] & { older?: string; newer?: string };
	let { id, tab }: { id: string; tab: string } = $props();
	let dep = $state<Deployment | null>(null);
	let problem = $state<Problem | null>(null);
	let gone = $state(false); // the read answered 404
	let confirming = $state(false);
	let pending = false;
	let busy = $state(false);
	let result = $state<Deployment | null>(null);
	let failure = $state<Problem | null>(null);
	let lost = $state(false);

	const listHref = $derived('/operations/deployments' + listFrom(page.url, ['q'], $mooring?.settings.page_size ?? 25));
	const when = $derived(dep ? fmtTime(dep.started, $mooring) : id);
	// What the links keep of the address, parsed and written again.
	const query = $derived.by(() => {
		const q = new URLSearchParams();
		const from = listFrom(page.url, ['q'], $mooring?.settings.page_size ?? 25).slice(1);
		if (from) q.set('from', from);
		if (page.url.searchParams.get('against') === 'live') q.set('against', 'live');
		if (page.url.searchParams.get('show') === 'all') q.set('show', 'all');
		return q.size ? '?' + q : '';
	});
	const href = (other: string, t: string) => `/operations/deployments/${other}/${t}${query}`;
	const tabs = $derived(['details', 'changes', 'file'].map((t) => ({ label: t[0].toUpperCase() + t.slice(1), href: href(id, t) })));
	const TONES = { applied: 'ok', running: 'info', interrupted: 'warn', restored: 'warn', failed: 'error', restore_failed: 'error' } as const;
	const status = $derived(dep ? dep.status + (dep.record_only ? ' (record only)' : '') : '');
	// why Restore is off; '' when the status allows it
	const reason = $derived(
		!dep || dep.status === 'applied' ? '' : dep.status === 'running' ? 'It is still running.' : 'Only an applied deployment can be restored.'
	);

	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		const i = id;
		void result; // a finished restore is a new deployment: newer changes
		const mine = ++seq;
		void api.GET('/v1/deployments/{id}', { params: { path: { id: i } } }).then(({ data, response, error }) => {
			if (mine !== seq) return;
			if (data) dep = data;
			else if (response.status === 404) gone = true;
			else problem = problemOf(response, error);
		});
	});

	async function restore() {
		confirming = false;
		if (pending) return;
		pending = true;
		busy = true;
		const target = id; // the one confirmed, also if the user moves on meanwhile
		const etag = await draftEtag(); // a failed read is a normal problem, not a lost answer
		if (!etag) {
			failure = { status: 0, title: 'The draft ETag could not be read' };
			busy = false;
			pending = false;
			return;
		}
		try {
			const { data, response, error } = await api.POST('/v1/deployments/{id}/restore', {
				params: { path: { id: target }, header: { 'If-Match': etag } }
			});
			if (data && response.status === 201) {
				result = data;
				void refreshDrift();
			}
			else failure = problemOf(response, error);
		} catch {
			lost = true; // answer lost: the restore may have run; stay locked
			return;
		}
		busy = false;
		pending = false;
	}
	// back clears a failure that was not a lost answer and re-enables Restore (the next restore reads a fresh ETag).
	function back() {
		failure = null;
		busy = false;
		pending = false;
	}
</script>

<!-- No way on while a restore runs or its answer is lost: another deployment starts afresh and would offer Restore again. -->
{#snippet step(other: string | undefined, label: string)}
	{#if other && !busy && !lost}<a href={href(other, tab)}>{label}</a>{:else}<span class="muted" aria-disabled="true">{label}</span>{/if}
{/snippet}

<div class="top">
	<nav class="crumb" aria-label="Path"><a href={listHref}>Deployments</a> › {when}</nav>
	{#if dep}<div class="steps">{@render step(dep.older, '‹ older')}{@render step(dep.newer, 'newer ›')}</div>{/if}
</div>
<div class="head">
	<h1>{#if dep}Deployment of {when}{:else}Deployment <code>{id}</code>{/if}</h1>
	{#if dep}
		<StatusChip tone={TONES[dep.status]}>{status}</StatusChip>
		<div class="restore">
			{#if reason}<span class="muted" id="restore-reason">{reason}</span>{/if}
			<button disabled={!!reason || busy || lost} aria-describedby={reason ? 'restore-reason' : undefined} onclick={() => (confirming = true)}>Restore</button>
		</div>
	{/if}
</div>
{#if confirming}
	<Confirm message={`Restore the state deployment ${id} installed? This deploys it again.`} onconfirm={restore} oncancel={() => (confirming = false)} />
{/if}
<DeployResult deployment={result} problem={failure} {lost} />
{#if failure && !lost}<button onclick={back}>Back</button>{/if}
<ProblemList {problem} />
{#if gone}
	<p>Removed by retention, or never existed.</p>
	<p><a href={listHref}>All deployments</a></p>
{/if}
{#if dep}
	<Tabs items={tabs} active={href(id, tab)} />
	{#if tab === 'details'}
		<dl>
			<dt>Id</dt><dd><code>{dep.id}</code></dd>
			<dt>Status</dt><dd>{status}</dd>
			<dt>Revision</dt><dd><code>{dep.revision_id}</code></dd>
			<dt>Started</dt><dd>{fmtTime(dep.started, $mooring)}</dd>
			{#if dep.finished}<dt>Finished</dt><dd>{fmtTime(dep.finished, $mooring)}</dd>{/if}
			<dt>Backup</dt><dd><code>{dep.backup ?? ''}</code></dd>
			<dt>Rendered SHA-256</dt><dd><code>{dep.rendered_sha256}</code></dd>
		</dl>
		{#if dep.problems.length}<div class="problems"><pre>{dep.problems.join('\n')}</pre></div>{/if}
	{:else if tab === 'changes'}
		<DeploymentChangesTab {id} status={dep.status} after={result} />
	{:else}
		<DeploymentFileTab {id} status={dep.status} after={result} />
	{/if}
{/if}

<style>
	.crumb, .muted { color: var(--muted); }
	.top, .head, .steps, .restore { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
	.top { justify-content: space-between; }
	h1 { min-width: 0; overflow-wrap: anywhere; }
	.restore { margin-left: auto; }
	dd { overflow-wrap: anywhere; }
</style>
