<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { onMount } from 'svelte';
	import { api, problemOf, type Problem } from '../api/client';
	import { draftEtag } from '../api/etag';
	import type { components } from '../api/schema';
	import { refreshDraft } from '../stores/draft';
	import Confirm from './Confirm.svelte';
	import ProblemList from './ProblemList.svelte';

	type Entry = components['schemas']['HistoryEntry'];
	type Gap = components['schemas']['HistoryGap'];
	let { entity }: { entity?: string } = $props();

	const LIMIT = 100;
	let q = $state('');
	let by = $state('');
	let cause = $state('');
	let since = $state('');
	let until = $state('');
	let items = $state<Entry[]>([]);
	let next = $state('');
	let gaps = $state<Gap[]>([]);
	let backfilling = $state(false);
	// The query of the last Apply; Load more pages with it, not with edited inputs.
	let applied: ReturnType<typeof build> = { limit: LIMIT };
	let problem = $state<Problem | null>(null);
	let open = $state<Record<string, boolean>>({});
	let confirming = $state<Entry | null>(null);
	let restored = $state<Record<string, { newId: boolean; comments: boolean }>>({});
	let restoreProblem = $state<Record<string, Problem | null>>({});
	// Bumped by every load; an answer to an older request is dropped.
	let gen = 0;

	const day = (s: string, plus: number) => {
		const [y, m, d] = s.split('-').map(Number);
		return new Date(y, m - 1, d + plus).toISOString();
	};
	function build() {
		const p: { q?: string; entity?: string; by?: 'manual' | 'automatic'; cause?: 'deploy' | 'restore' | 'reconcile'; since?: string; until?: string; before?: string; limit: number } = { limit: LIMIT };
		if (entity) p.entity = entity;
		else if (q.trim()) p.q = q.trim();
		if (by) p.by = by as 'manual' | 'automatic';
		if (cause) p.cause = cause as 'deploy' | 'restore' | 'reconcile';
		if (since) p.since = day(since, 0);
		if (until) p.until = day(until, 1);
		return p;
	}
	async function load(before?: string) {
		const mine = ++gen;
		if (!before) applied = build();
		let r;
		try {
			r = await api.GET('/v1/history', { params: { query: before ? { ...applied, before } : applied } });
		} catch {
			if (mine === gen) {
				problem = { status: 0, title: 'The history could not be read', detail: 'The request failed; check the connection and reload.' };
				if (!before) { items = []; next = ''; gaps = []; backfilling = false; }
			}
			return;
		}
		if (mine !== gen) return;
		problem = problemOf(r.response, r.error);
		if (!r.data) {
			if (!before) { items = []; next = ''; gaps = []; backfilling = false; }
			return;
		}
		items = before ? [...items, ...r.data.items] : r.data.items;
		next = r.data.next;
		if (!before) { gaps = r.data.gaps ?? []; backfilling = !!r.data.backfilling; }
	}
	const apply = () => void load();
	onMount(apply);

	const local = (t: string) => (t ? fmtTime(t, $mooring) : '');
	const actorOf = (e: Entry) => (e.reason.startsWith('recorded before the change history existed') ? 'before history' : e.actor);
	const gapText = (g: Gap) =>
		g.kind === 'backfill-failed' ? 'the changes from before the history existed could not be filled in'
		: g.kind === 'hook-failed' ? 'the changes of this deployment were not recorded'
		: 'the changes may not have been recorded (Mooring stopped before recording them)';
	const restorable = (e: Entry) => e.kind === 'host' && (e.action === 'deleted' || e.action === 'changed');

	async function restore(e: Entry) {
		confirming = null;
		restoreProblem[e.id] = null;
		const etag = await draftEtag();
		if (!etag) {
			restoreProblem[e.id] = { status: 0, title: 'The draft ETag could not be read; reload the page' };
			return;
		}
		let r;
		try {
			r = await api.POST('/v1/history/{id}/restore', { params: { path: { id: e.id }, header: { 'If-Match': etag } } });
		} catch {
			restoreProblem[e.id] = { status: 0, title: 'The restore request failed', detail: 'The request failed; check the connection and try again.' };
			return;
		}
		const p = problemOf(r.response, r.error);
		if (p || !r.data) {
			restoreProblem[e.id] = p ?? { status: 0, title: 'The restore failed' };
			return;
		}
		const d = r.data as { new_id?: boolean; not_restored?: string[] };
		restored[e.id] = { newId: !!d.new_id, comments: !!d.not_restored?.includes('comments') };
		void refreshDraft();
	}
</script>

<form class="filters" onsubmit={(ev) => { ev.preventDefault(); apply(); }}>
	{#if !entity}<label>Search name, IP or MAC <input bind:value={q} /></label>{/if}
	<label>By
		<select bind:value={by}><option value="">All</option><option value="manual">manual</option><option value="automatic">automatic</option></select>
	</label>
	<label>Cause
		<select bind:value={cause}><option value="">All</option><option value="deploy">deploy</option><option value="restore">restore</option><option value="reconcile">reconcile</option></select>
	</label>
	<label>Since <input type="date" bind:value={since} /></label>
	<label>Until <input type="date" bind:value={until} /></label>
	<button type="submit">Apply</button>
</form>
<ProblemList {problem} />
{#if backfilling}<p role="status" class="muted">Earlier changes are still being filled in; reload in a minute.</p>{/if}
{#if gaps.length}
	<div role="alert" class="gaps">
		<p>The change history may be incomplete:</p>
		<ul>
			{#each gaps as g (g.id)}
				<li>{local(g.time)}: {gapText(g)}{#if g.deployment_id} (<a href={`/operations/deployments/${g.deployment_id}`}>deployment</a>){/if}{#if g.detail} <span class="muted">{g.detail}</span>{/if}</li>
			{/each}
		</ul>
	</div>
{/if}
<table>
	<thead><tr><th></th><th>Time</th><th>Actor</th><th>Cause</th><th>Action</th><th>Kind</th><th>Name</th><th>IPs</th><th>MAC</th><th></th></tr></thead>
	<tbody>
		{#each items as e (e.id)}
			<tr>
				<td><button type="button" aria-expanded={!!open[e.id]} aria-label={`Show changes for ${e.name}`} onclick={() => (open[e.id] = !open[e.id])}>{open[e.id] ? '▾' : '▸'}</button></td>
				<td>{local(e.time)}</td>
				<td>{actorOf(e)}</td>
				<td>{e.cause}</td>
				<td>{e.action}</td>
				<td>{e.kind}</td>
				<td>{e.name}</td>
				<td>{e.ips.join(', ')}</td>
				<td>{e.mac}</td>
				<td>
					{#if restorable(e)}<button type="button" onclick={() => (confirming = e)}>Restore as draft</button>{/if}
				</td>
			</tr>
			{#if open[e.id]}
				<tr class="sub"><td></td><td colspan="9">
					{#if e.changes.length === 0}<span class="muted">No field changes</span>{/if}
					<ul>
						{#each e.changes as c}<li><code>{c.path}</code> {c.kind}: {c.before} → {c.after}</li>{/each}
					</ul>
				</td></tr>
			{/if}
			{#if restored[e.id] || restoreProblem[e.id]}
				<tr class="sub"><td></td><td colspan="9">
					{#if restored[e.id]}
						<p role="status">Restored into the draft{restored[e.id].newId ? ' (restored with a new id)' : ''}. <a href="/operations/draft/diff">Review the draft diff</a></p>
						{#if restored[e.id].comments}<p role="status">Its comments are not restored: add them again under <a href="/config/comments">Comments</a>.</p>{/if}
					{/if}
					<ProblemList problem={restoreProblem[e.id] ?? null} />
				</td></tr>
			{/if}
		{/each}
	</tbody>
</table>
{#if next}<button type="button" onclick={() => void load(next)}>Load more</button>{/if}
{#if confirming}
	{@const c = confirming}
	<Confirm message={`Restore ${c.name} into the draft?`} confirmLabel="Restore" onconfirm={() => void restore(c)} oncancel={() => (confirming = null)} />
{/if}

<style>
	.muted { color: var(--muted); }
	.gaps { color: var(--warn-text); background: var(--warn-bg); padding: 0.3rem 0.6rem; margin-bottom: 0.6rem; }
	.filters { display: flex; flex-wrap: wrap; gap: 0.6rem; align-items: end; margin-bottom: 0.6rem; }
</style>
