<script lang="ts">
	import Subject from '../../../lib/components/Subject.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import OptionsEditor from '../../../lib/components/OptionsEditor.svelte';
	import type { OptionBody } from '../../../lib/components/OptionsEditor.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import ReservationForm from '../../../lib/components/ReservationForm.svelte';
	import StatementsEditor from '../../../lib/components/StatementsEditor.svelte';
	import type { StatementBody } from '../../../lib/components/StatementsEditor.svelte';
	import AddToBatch from '../../../lib/components/AddToBatch.svelte';
	import { batch, type BatchOp } from '../../../lib/stores/batch';
	import { bodyOf, entityStep, rowStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';
	import HistoryList from '../../../lib/components/HistoryList.svelte';
	import LifecycleBlock from '../../../lib/components/LifecycleBlock.svelte';
	import type { LifecycleStatus } from '../../../lib/stores/lifecycle';
	import BatchOnly from '../../../lib/components/BatchOnly.svelte';

	type Reservation = components['schemas']['Reservation'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Written = Reservation & components['schemas']['WriteResult'];

	const id = $derived(page.params.id ?? '');
	const base = $derived(`/v1/reservations/${idPath(id)}`);
	let res = $state<Reservation | null>(null);
	let lifecycle = $state<LifecycleStatus | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<{ effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let tab = $state<'details' | 'history'>('details');
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/reservations/{id}', { params: { path: { id } } });
		loadProblem = problemOf(response, error);
		if (data) {
			res = data;
			lifecycle = data.lifecycle ?? null;
		}
	}
	$effect(() => {
		void id;
		void load();
	});
	function reload() {
		result = null;
		reloads++;
		void load();
	}
	const noEtag: Problem = { status: 0, title: 'The draft ETag could not be read; reload the page' };

	// take applies a write's answer: the page shows the API's new state, warnings and effects.
	function take(data: Written | undefined, response: Response, error: unknown): Problem | null {
		if (!data) return problemOf(response, error);
		res = data;
		result = { effects: data.effects, warnings: data.warnings };
		return null;
	}
	async function apply(body: Record<string, unknown>) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.PATCH('/v1/reservations/{id}', { params: { path: { id }, header: { 'If-Match': etag } }, body: body as Reservation });
		const p = take(r.data, r.response, r.error);
		if (!p) reloads++; // the form shows the stored values again (the id is stable, a rename stays on this page)
		return p;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await api.DELETE('/v1/reservations/{id}', { params: { path: { id }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto('/network/reservations');
	}
	async function setOption(name: string, body: OptionBody) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.PUT('/v1/reservations/{id}/options/{name}', { params: { path: { id, name }, header: { 'If-Match': etag } }, body });
		return take(r.data, r.response, r.error);
	}
	async function deleteOption(name: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.DELETE('/v1/reservations/{id}/options/{name}', { params: { path: { id, name }, header: { 'If-Match': etag } } });
		return take(r.data, r.response, r.error);
	}
	async function addStatement(body: StatementBody, replace?: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.POST('/v1/reservations/{id}/statements', { params: { path: { id }, header: { 'If-Match': etag } }, body: { ...body, ...(replace ? { replace } : {}) } });
		return take(r.data, r.response, r.error);
	}
	async function deleteStatement(body: StatementBody) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.DELETE('/v1/reservations/{id}/statements', { params: { path: { id }, header: { 'If-Match': etag } }, body });
		return take(r.data, r.response, r.error);
	}

	// The queued ops are exactly what Apply would send alone (ruling 10c-1).
	const st = stepState();
	const own = entityStep(st);
	const row = rowStep(st);
	const form = $derived(`/reservations/${idPath(id)}`);
	// A reservation created by a queued step (POST with this id) has no GET yet; the page edits it through further steps.
	const created = $derived.by(() => {
		const n = $batch.findIndex((o) => o.method === 'POST' && o.path === '/v1/reservations' && (o.body as { id?: unknown } | undefined)?.id === id);
		return n < 0 ? null : { n, body: $batch[n].body as Record<string, unknown> };
	});
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
	function optionOp(kind: 'set' | 'delete', name: string, body?: OptionBody): BatchOp {
		const path = `${base}/options/${encodeURIComponent(name)}`;
		return kind === 'set' ? { method: 'PUT', path, body: { ...body }, form: `${form}?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', body: StatementBody, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: `${base}/statements`, body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body, ...(kind === 'add' ? { form: `${form}?edit=statement` } : {}) };
	}
</script>

<nav class="crumb"><a href="/network/reservations">Reservations</a> › <span>{res?.name ?? id}</span></nav>
<h1>{res?.name ?? id}</h1>
<div role="tablist" class="tabs">
	<button type="button" role="tab" aria-selected={tab === 'details'} onclick={() => (tab = 'details')}>Details</button>
	<button type="button" role="tab" aria-selected={tab === 'history'} onclick={() => (tab = 'history')}>History</button>
</div>
{#if tab === 'history'}
	{#key id}<HistoryList entity={id} />{/key}
{/if}
<!-- The details stay mounted (only hidden) so unsaved edits survive a look at History. -->
<div hidden={tab !== 'details'}>
<StepBanner {st} />
<!-- A PATCH step on a host that exists only in the batch: the GET is a 404, the form is filled from the queued body. -->
<ProblemList problem={st.kind === 'edit' && loadProblem?.status === 404 ? null : loadProblem} />
{#if row && loadProblem?.status === 404}<BatchOnly />{/if}
{#if !res && own && loadProblem?.status === 404}
	<ReservationForm initial={null} step={{ ...own, op: { ...own.op, body: { ...(created?.body.name ? { name: created.body.name } : {}), ...bodyOf(own) } } }} onapply={apply} onqueue={patchOp} />
{/if}
{#if !res && !own && !row && loadProblem?.status === 404 && created}
	<p class="muted" role="status">This reservation exists only in the batch (step {created.n + 1}); steps queued here apply after it</p>
	<ReservationForm initial={null} seed={created.body} onapply={apply} onqueue={patchOp} />
{/if}
{#if res}
	{#if lifecycle}<LifecycleBlock hostId={id} name={res.name ?? id} status={lifecycle} onchange={() => void load()} />{/if}
	{#key reloads}
		{#if !row}
		<ReservationForm step={own} initial={res} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</ReservationForm>
		{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
		{/if}
		<OptionsEditor scope="host" options={res.options ?? []} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
		<StatementsEditor scope="host" statements={res.statements ?? []} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
	{/key}
	{#if result && (result.warnings.length || result.effects.length)}
		<section class="answer" role="status">
			{#if result.warnings.length}
				<ul class="warn">
					{#each result.warnings as w}<li>{w.check} · <Subject id={w.id} text={w.subject} />: {w.message}</li>{/each}
				</ul>
			{/if}
			{#if result.effects.length}
				<ul class="effects">
					{#each result.effects as e}<li><Subject id={e.id} text={e.subject} /> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}
				</ul>
			{/if}
		</section>
	{/if}
	<section>
		<h2>Parent</h2>
		<p><code>{res.parent ?? ''}</code></p>
	</section>
	<section class="other">
		<h2>Other</h2>
		<p class="muted">Not edited by Mooring</p>
		<ul class="rows muted">
			{#each res.other ?? [] as o}
				<li><code>{o.kind}</code> <code class="mono">{o.text}</code></li>
			{/each}
		</ul>
	</section>
{/if}
{#if confirming}
	<Confirm message={`Delete reservation ${res?.name ?? id}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}
</div>

<style>
	.tabs { display: flex; gap: 0.4rem; margin-bottom: 0.6rem; }
	.tabs [aria-selected='true'] { font-weight: bold; }
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb, .muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
	.danger { color: var(--error); }
</style>
