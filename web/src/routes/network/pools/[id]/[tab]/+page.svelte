<script lang="ts">
	import Subject from '../../../../../lib/components/Subject.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, problemOf, type Problem } from '../../../../../lib/api/client';
	import { draftEtag } from '../../../../../lib/api/etag';
	import { idPath } from '../../../../../lib/api/paths';
	import type { components } from '../../../../../lib/api/schema';
	import HandMark from '../../../../../lib/components/HandMark.svelte';
	import Confirm from '../../../../../lib/components/Confirm.svelte';
	import OptionsEditor from '../../../../../lib/components/OptionsEditor.svelte';
	import type { OptionBody } from '../../../../../lib/components/OptionsEditor.svelte';
	import PoolForm from '../../../../../lib/components/PoolForm.svelte';
	import ProblemList from '../../../../../lib/components/ProblemList.svelte';
	import StatementsEditor from '../../../../../lib/components/StatementsEditor.svelte';
	import type { StatementBody } from '../../../../../lib/components/StatementsEditor.svelte';
	import AddToBatch from '../../../../../lib/components/AddToBatch.svelte';
	import { batch, type BatchOp } from '../../../../../lib/stores/batch';
	import { bodyOf, entityStep, rowStep, stepState } from '../../../../../lib/stepedit';
	import StepBanner from '../../../../../lib/components/StepBanner.svelte';
	import BatchOnly from '../../../../../lib/components/BatchOnly.svelte';
	import HistoryList from '../../../../../lib/components/HistoryList.svelte';
	import Tabs from '../../../../../lib/components/Tabs.svelte';
	import BlocksView from '../../../../../lib/components/BlocksView.svelte';

	type Pool = components['schemas']['Pool'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Block = components['schemas']['Block'];
	type Written = Pool & components['schemas']['WriteResult'];

	const id = $derived(page.params.id ?? '');
	const base = $derived(`/v1/pools/${idPath(id)}`);
	let pool = $state<Pool | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<{ effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	const tab = $derived(page.params.tab ?? 'general');
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/pools/{id}', { params: { path: { id } } });
		loadProblem = problemOf(response, error);
		if (data) pool = data;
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

	function take(data: Written | undefined, response: Response, error: unknown): Problem | null {
		if (!data) return problemOf(response, error);
		pool = data;
		result = { effects: data.effects, warnings: data.warnings };
		return null;
	}
	async function apply(body: Record<string, unknown>) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.PATCH('/v1/pools/{id}', { params: { path: { id }, header: { 'If-Match': etag } }, body: body as Pool }));
		const p = take(r.data, r.response, r.error);
		if (!p) reloads++; // the form shows the stored values again (the id is stable, a changed first range stays on this page)
		return p;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await answered(api.DELETE('/v1/pools/{id}', { params: { path: { id }, header: { 'If-Match': etag } } }));
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto(pool?.subnet ? `/network/subnets/${idPath(pool.subnet)}/general` : '/network/subnets');
	}
	async function setOption(name: string, body: OptionBody) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.PUT('/v1/pools/{id}/options/{name}', { params: { path: { id, name }, header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error);
	}
	async function deleteOption(name: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.DELETE('/v1/pools/{id}/options/{name}', { params: { path: { id, name }, header: { 'If-Match': etag } } }));
		return take(r.data, r.response, r.error);
	}
	async function addStatement(body: StatementBody, replace?: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.POST('/v1/pools/{id}/statements', { params: { path: { id }, header: { 'If-Match': etag } }, body: { ...body, ...(replace ? { replace } : {}) } }));
		return take(r.data, r.response, r.error);
	}
	async function deleteStatement(body: StatementBody) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.DELETE('/v1/pools/{id}/statements', { params: { path: { id }, header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error);
	}

	// Blocks are read when their tab is shown.
	let blocks = $state<Block[] | null>(null);
	let tabProblem = $state<Problem | null>(null);
	$effect(() => {
		const t = tab;
		const pid = id;
		tabProblem = null;
		if (t === 'blocks') {
			void api.GET('/v1/pools/{id}/blocks', { params: { path: { id: pid } } }).then(({ data, response, error }) => {
				tabProblem = problemOf(response, error);
				if (data) blocks = data.blocks ?? [];
			});
		}
	});
	const tabItems = $derived(
		(['general', 'options', 'statements', 'blocks', 'history'] as const).map((t) => ({
			label: t[0].toUpperCase() + t.slice(1),
			href: `/network/pools/${id}/${t}`,
			...(t === 'options' ? { count: pool?.options?.length ?? 0 } : t === 'statements' ? { count: pool?.statements?.length ?? 0 } : {})
		}))
	);

	const st = $derived(stepState());
	const own = $derived(entityStep(st));
	const row = $derived(rowStep(st));
	const form = $derived(`/network/pools/${idPath(id)}/general`);
	// A pool created by a queued step (POST with this id) has no GET yet; the page edits it through further steps.
	const created = $derived.by(() => {
		const n = $batch.findIndex((o) => o.method === 'POST' && o.path === '/v1/pools' && (o.body as { id?: unknown } | undefined)?.id === id);
		return n < 0 ? null : { n, body: $batch[n].body as Record<string, unknown> };
	});
	const key = $derived(pool?.key ?? firstRange(created?.body) ?? id);
	// The pool's subnet: the stored one, else the subnet id the queued create names (shown by its queued network when that is queued too).
	const subnetId = $derived(pool?.subnet ?? (typeof created?.body.subnet === 'string' ? created.body.subnet : ''));
	const queuedNet = $derived($batch.find((o) => o.method === 'POST' && o.path === '/v1/subnets' && (o.body as { id?: unknown } | undefined)?.id === subnetId)?.body as { network?: string } | undefined);
	const subnetLabel = $derived(pool?.subnet_label ?? queuedNet?.network?.replace('/', '_') ?? subnetId);
	function firstRange(b: Record<string, unknown> | undefined): string | undefined {
		const r = (b?.ranges as { low?: string; high?: string }[] | undefined)?.[0];
		return r?.low ? `${r.low}-${r.high || r.low}` : undefined;
	}
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
	function optionOp(kind: 'set' | 'delete', name: string, body?: OptionBody): BatchOp {
		const path = `${base}/options/${encodeURIComponent(name)}`;
		return kind === 'set' ? { method: 'PUT', path, body: { ...body }, form: `/network/pools/${idPath(id)}/options?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', body: StatementBody, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: `${base}/statements`, body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body, ...(kind === 'add' ? { form: `/network/pools/${idPath(id)}/statements?edit=statement` } : {}) };
	}
</script>

<nav class="crumb"><a href="/network/subnets">Subnets</a>{#if subnetId} › <a href={`/network/subnets/${idPath(subnetId)}/general`}>{subnetLabel}</a>{/if} › <span>{key}</span></nav>
<h1>{key} <HandMark change={pool?.last_change} href={`/network/pools/${idPath(id)}/history`} /></h1>
<Tabs label="Sections" items={tabItems} active={`/network/pools/${id}/${tab}`} />
<ProblemList problem={tabProblem} />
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
{#if tab === 'blocks'}
	<BlocksView blocks={blocks ?? []} />
{:else if tab === 'history'}
	{#key id}<HistoryList entity={id} />{/key}
{:else if tab === 'options' && pool}
	{#key reloads}
		<StepBanner {st} />
		<OptionsEditor scope="pool" options={pool.options ?? []} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
	{/key}
{:else if tab === 'statements' && pool}
	{#key reloads}
		<StepBanner {st} />
		<StatementsEditor scope="pool" statements={pool.statements ?? []} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
	{/key}
{/if}
<!-- The details stay mounted (only hidden) so unsaved edits survive a look at another tab. -->
<div hidden={tab !== 'general'}>
{#if !row}<StepBanner {st} />{/if}
<!-- A step on a pool that exists only in the batch: the GET is a 404, the form is filled from the queued body. -->
<ProblemList problem={(st.kind === 'edit' || created) && loadProblem?.status === 404 ? null : loadProblem} />
{#if st.kind === 'edit' && loadProblem?.status === 404}<BatchOnly />{/if}
{#if !pool && !own && !row && loadProblem?.status === 404 && created}
	<p class="muted" role="status">This pool exists only in the batch (step {created.n + 1}); steps queued here apply after it</p>
	<PoolForm initial={{ ranges: (created.body.ranges as Pool['ranges']) ?? [], permits: (created.body.permits as Pool['permits']) ?? [], failover_peer: (created.body.failover_peer as string) ?? '' }} batchOnly onapply={apply} onqueue={patchOp} />
{/if}
{#if pool}
	{#key reloads}
		{#if !row}
		<PoolForm step={own} initial={pool} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</PoolForm>
		{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
		{/if}
	{/key}
	<section>
		<h2>Parent</h2>
		<p><code>{pool.parent ?? ''}</code></p>
	</section>
	<section class="other">
		<h2>Other</h2>
		<p class="muted">Not edited by Mooring</p>
		<ul class="rows muted">
			{#each pool.other ?? [] as o}
				<li><code>{o.kind}</code> <code class="mono">{o.text}</code></li>
			{/each}
		</ul>
	</section>
{/if}
{#if confirming}
	<Confirm message={`Delete pool ${key}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}
</div>

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb, .muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
	.danger { color: var(--error); }
</style>
