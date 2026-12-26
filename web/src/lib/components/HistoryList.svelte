<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { untrack } from 'svelte';
	import { api, problemOf, type Problem } from '../api/client';
	import { draftEtag } from '../api/etag';
	import { followed } from '../follow.svelte';
	import type { ListQuery } from '../listquery';
	import { pagedList, type PageAnswer } from '../paged.svelte';
	import type { components } from '../api/schema';
	import { refreshDraft } from '../stores/draft';
	import Confirm from './Confirm.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	type Entry = components['schemas']['HistoryEntry'];
	type Gap = components['schemas']['HistoryGap'];
	let { entity }: { entity?: string } = $props();

	// The component is keyed by the entity where it is used, so the names are those of its set up.
	const names = untrack(() => (entity ? ['by', 'cause', 'since', 'until'] : ['q', 'by', 'cause', 'since', 'until']));
	let gaps = $state<Gap[]>([]);
	let backfilling = $state(false);
	// Gaps and backfilling of an older answer are dropped, like its rows.
	let gen = 0;

	let open = $state<Record<string, boolean>>({});
	let confirming = $state<Entry | null>(null);
	let restored = $state<Record<string, { newId: boolean; comments: boolean }>>({});
	let restoreProblem = $state<Record<string, Problem | null>>({});
	const day = (s: string | undefined, plus: number) => {
		if (!s || !/^\d{4}-\d{2}-\d{2}$/.test(s)) return undefined;
		const [y, m, d] = s.split('-').map(Number);
		return new Date(y, m - 1, d + plus).toISOString();
	};
	async function load({ filters: f, offset, limit }: ListQuery): Promise<PageAnswer<Entry>> {
		const mine = ++gen;
		const r = await api.GET('/v1/history', {
			params: {
				query: {
					...(entity ? { entity } : f.q && { q: f.q }),
					...(f.by && { by: f.by as 'manual' | 'automatic' }),
					...(f.cause && { cause: f.cause as 'deploy' | 'restore' | 'reconcile' }),
					since: day(f.since, 0),
					until: day(f.until, 1),
					limit,
					offset
				}
			}
		});
		if (!r.data) return { rows: [], total: 0, problem: problemOf(r.response, r.error) };
		if (mine === gen) {
			gaps = r.data.gaps ?? [];
			backfilling = !!r.data.backfilling;
		}
		return { rows: r.data.items, total: r.data.page?.total ?? r.data.items.length, problem: null };
	}
	const list = pagedList<Entry>({ names: () => names, keep: untrack(() => (entity ? ['from'] : [])), load });
	const form = followed(() => {
		const f = list.query.filters;
		return { q: f.q ?? '', by: f.by ?? '', cause: f.cause ?? '', since: f.since ?? '', until: f.until ?? '' };
	});
	function apply() {
		const values = { ...form.inputs, q: form.inputs.q.trim() };
		form.apply(values);
		list.go(entity ? { ...values, q: '' } : values, 0, list.query.limit);
	}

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
	{#if !entity}<label>Search name, IP or MAC <input bind:value={form.inputs.q} /></label>{/if}
	<label>By
		<select bind:value={form.inputs.by}><option value="">All</option><option value="manual">manual</option><option value="automatic">automatic</option></select>
	</label>
	<label>Cause
		<select bind:value={form.inputs.cause}><option value="">All</option><option value="deploy">deploy</option><option value="restore">restore</option><option value="reconcile">reconcile</option></select>
	</label>
	<label>Since <input type="date" bind:value={form.inputs.since} /></label>
	<label>Until <input type="date" bind:value={form.inputs.until} /></label>
	<button type="submit">Apply</button>
</form>
<ProblemList problem={list.problem} />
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
		{#each list.rows as e (e.id)}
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
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />
{#if confirming}
	{@const c = confirming}
	<Confirm message={`Restore ${c.name} into the draft?`} confirmLabel="Restore" onconfirm={() => void restore(c)} oncancel={() => (confirming = null)} />
{/if}

<style>
	.muted { color: var(--muted); }
	.gaps { color: var(--warn-text); background: var(--warn-bg); padding: 0.3rem 0.6rem; margin-bottom: 0.6rem; }
	.filters { display: flex; flex-wrap: wrap; gap: 0.6rem; align-items: end; margin-bottom: 0.6rem; }
</style>
