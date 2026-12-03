<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import AddToBatch from '../../../lib/components/AddToBatch.svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import ZoneForm from '../../../lib/components/ZoneForm.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';

	type Zone = components['schemas']['Zone'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Written = Zone & components['schemas']['WriteResult'];

	const name = $derived(page.params.name ?? '');
	const base = $derived(`/v1/zones/${encodeURIComponent(name)}`);
	let item = $state<Zone | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<{ effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/zones/{name}', { params: { path: { name } } });
		loadProblem = problemOf(response, error);
		if (data) item = data;
	}
	$effect(() => {
		void name;
		void load();
	});
	function reload() {
		result = null;
		reloads++;
		void load();
	}
	const noEtag: Problem = { status: 0, title: 'The draft ETag could not be read; reload the page' };

	async function apply(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.PATCH('/v1/zones/{name}', { params: { path: { name }, header: { 'If-Match': etag } }, body: body as Zone });
		const data = r.data as Written | undefined;
		if (!data) return problemOf(r.response, r.error);
		item = data;
		result = { effects: data.effects, warnings: data.warnings };
		reloads++; // the form starts again,
		return null;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await api.DELETE('/v1/zones/{name}', { params: { path: { name }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto('/keys');
	}
	// A body holding a secret is never queued (the batch queue is persisted); the form withholds the button.
	const st = stepState();
	const own = entityStep(st);
	const form = $derived(`/zones/${encodeURIComponent(name)}`);
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
</script>

<nav class="crumb"><a href="/keys">Keys · Zones</a> › <span>{name}</span></nav>
<h1>{name}</h1>
<StepBanner {st} />
<ProblemList problem={own && loadProblem?.status === 404 ? null : loadProblem} />
{#if !item && own && loadProblem?.status === 404}
	<ZoneForm initial={null} step={{ ...own, op: { ...own.op, body: { name, ...bodyOf(own) } } }} onapply={apply} onqueue={patchOp} />
{/if}
{#if item}
	{#key reloads}
		<ZoneForm step={own} initial={item} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</ZoneForm>
	{/key}
	{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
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
		<p><code>{item.parent ?? ''}</code></p>
	</section>
{/if}
{#if confirming}
	<Confirm message={`Delete zone ${name}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb { color: var(--muted); }
	.danger { color: var(--error); }
</style>
