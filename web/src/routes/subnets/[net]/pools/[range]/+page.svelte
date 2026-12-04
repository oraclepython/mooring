<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../../../lib/api/client';
	import { draftEtag } from '../../../../../lib/api/etag';
	import { poolPath } from '../../../../../lib/api/paths';
	import type { components } from '../../../../../lib/api/schema';
	import Confirm from '../../../../../lib/components/Confirm.svelte';
	import OptionsEditor from '../../../../../lib/components/OptionsEditor.svelte';
	import PoolForm from '../../../../../lib/components/PoolForm.svelte';
	import ProblemList from '../../../../../lib/components/ProblemList.svelte';
	import StatementsEditor from '../../../../../lib/components/StatementsEditor.svelte';
	import AddToBatch from '../../../../../lib/components/AddToBatch.svelte';
	import type { BatchOp } from '../../../../../lib/stores/batch';
	import { entityStep, rowStep, stepState } from '../../../../../lib/stepedit';
	import StepBanner from '../../../../../lib/components/StepBanner.svelte';
	import BatchOnly from '../../../../../lib/components/BatchOnly.svelte';

	type Pool = components['schemas']['Pool'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Written = Pool & components['schemas']['WriteResult'];

	const net = $derived(page.params.net ?? '');
	const range = $derived(page.params.range ?? '');
	const base = $derived(poolPath(net, range));
	let pool = $state<Pool | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<{ effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/subnets/{net}/pools/{range}', { params: { path: { net, range } } });
		loadProblem = problemOf(response, error);
		if (data) pool = data;
	}
	$effect(() => {
		void net;
		void range;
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
		const r = await api.PATCH('/v1/subnets/{net}/pools/{range}', { params: { path: { net, range }, header: { 'If-Match': etag } }, body: body as Pool });
		const p = take(r.data, r.response, r.error);
		// The key is the first range: a changed first range is a new address for the page.
		if (!p && r.data && r.data.key && r.data.key !== range) await goto(`/subnets/${encodeURIComponent(net)}/pools/${encodeURIComponent(r.data.key)}`);
		else if (!p) reloads++;
		return p;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await api.DELETE('/v1/subnets/{net}/pools/{range}', { params: { path: { net, range }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto(`/subnets/${encodeURIComponent(net)}`);
	}
	async function setOption(name: string, value: string, op?: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.PUT('/v1/subnets/{net}/pools/{range}/options/{name}', { params: { path: { net, range, name }, header: { 'If-Match': etag } }, body: { value, ...(op ? { op } : {}) } });
		return take(r.data, r.response, r.error);
	}
	async function deleteOption(name: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.DELETE('/v1/subnets/{net}/pools/{range}/options/{name}', { params: { path: { net, range, name }, header: { 'If-Match': etag } } });
		return take(r.data, r.response, r.error);
	}
	async function addStatement(statement: string, replace?: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.POST('/v1/subnets/{net}/pools/{range}/statements', { params: { path: { net, range }, header: { 'If-Match': etag } }, body: { statement, ...(replace ? { replace } : {}) } });
		return take(r.data, r.response, r.error);
	}
	async function deleteStatement(statement: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.DELETE('/v1/subnets/{net}/pools/{range}/statements', { params: { path: { net, range }, header: { 'If-Match': etag } }, body: { statement } });
		return take(r.data, r.response, r.error);
	}

	const st = stepState();
	const own = entityStep(st);
	const row = rowStep(st);
	const form = $derived(`/subnets/${encodeURIComponent(net)}/pools/${encodeURIComponent(range)}`);
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
	function optionOp(kind: 'set' | 'delete', name: string, value?: string, op?: string): BatchOp {
		const path = `${base}/options/${encodeURIComponent(name)}`;
		return kind === 'set' ? { method: 'PUT', path, body: { value, ...(op ? { op } : {}) }, form: `${form}?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', statement: string, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: `${base}/statements`, body: kind === 'add' ? { statement, ...(replace ? { replace } : {}) } : { statement }, ...(kind === 'add' ? { form: `${form}?edit=statement` } : {}) };
	}
</script>

<nav class="crumb"><a href="/subnets">Subnets</a> › <a href={`/subnets/${encodeURIComponent(net)}`}>{net}</a> › <span>{range}</span></nav>
<h1>{range}</h1>
<StepBanner {st} />
<ProblemList problem={st.kind === 'edit' && loadProblem?.status === 404 ? null : loadProblem} />
{#if st.kind === 'edit' && loadProblem?.status === 404}<BatchOnly />{/if}
{#if pool}
	{#key reloads}
		{#if !row}
		<PoolForm step={own} initial={pool} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</PoolForm>
		{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
		{/if}
		<OptionsEditor options={pool.options ?? []} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
		<StatementsEditor statements={pool.statements ?? []} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
	{/key}
	{#if result && (result.warnings.length || result.effects.length)}
		<section class="answer" role="status">
			{#if result.warnings.length}
				<ul class="warn">
					{#each result.warnings as w}<li>{w.check} · <code>{w.subject}</code>: {w.message}</li>{/each}
				</ul>
			{/if}
			{#if result.effects.length}
				<ul class="effects">
					{#each result.effects as e}<li><code>{e.subject}</code> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}
				</ul>
			{/if}
		</section>
	{/if}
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
	<Confirm message={`Delete pool ${range}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb, .muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
	.danger { color: var(--error); }
</style>
