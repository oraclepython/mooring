<script lang="ts">
	import Subject from '../../../lib/components/Subject.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import { idPath } from '../../../lib/api/paths';
	import type { components } from '../../../lib/api/schema';
	import AddToBatch from '../../../lib/components/AddToBatch.svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import KeyForm from '../../../lib/components/KeyForm.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { batch, type BatchOp } from '../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';
	import BatchOnly from '../../../lib/components/BatchOnly.svelte';

	type Key = components['schemas']['Key'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Written = Key & components['schemas']['WriteResult'];

	const id = $derived(page.params.id ?? '');
	const base = $derived(`/v1/keys/${idPath(id)}`);
	let item = $state<Key | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<{ effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/keys/{id}', { params: { path: { id } } });
		loadProblem = problemOf(response, error);
		if (data) item = data;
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

	async function apply(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await api.PATCH('/v1/keys/{id}', { params: { path: { id }, header: { 'If-Match': etag } }, body: body as Key });
		const data = r.data as Written | undefined;
		if (!data) return problemOf(r.response, r.error);
		item = data;
		result = { effects: data.effects, warnings: data.warnings };
		reloads++; // the form starts again, with an empty secret
		return null;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await api.DELETE('/v1/keys/{id}', { params: { path: { id }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto('/keys');
	}
	// A body holding a secret is never queued (the batch queue is persisted); the form withholds the button.
	const st = stepState();
	const own = entityStep(st);
	const form = $derived(`/keys/${idPath(id)}`);
	// A key created by a queued step (POST with this id) has no GET yet; the page edits it through further steps.
	const created = $derived.by(() => {
		const n = $batch.findIndex((o) => o.method === 'POST' && o.path === '/v1/keys' && (o.body as { id?: unknown } | undefined)?.id === id);
		return n < 0 ? null : { n, body: $batch[n].body as Record<string, unknown> };
	});
	const title = $derived(item?.name ?? (created?.body.name as string | undefined) ?? id);
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
</script>

<nav class="crumb"><a href="/keys">Keys · Zones</a> › <span>{title}</span></nav>
<h1>{title}</h1>
<StepBanner {st} />
<ProblemList problem={(st.kind === 'edit' || created) && loadProblem?.status === 404 ? null : loadProblem} />
{#if st.kind === 'edit' && loadProblem?.status === 404}<BatchOnly />{/if}
{#if !item && !own && loadProblem?.status === 404 && created}
	<p class="muted" role="status">This key exists only in the batch (step {created.n + 1}); steps queued here apply after it</p>
	<KeyForm initial={{ name: String(created.body.name ?? ''), algorithm: (String(created.body.algorithm ?? '') || 'hmac-sha256') as Key['algorithm'], parent: 'global', comments: [] }} batchOnly onapply={apply} onqueue={patchOp} />
{/if}
{#if item}
	{#key reloads}
		<KeyForm step={own} initial={item} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</KeyForm>
	{/key}
	{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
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
		<p><code>{item.parent ?? ''}</code></p>
	</section>
{/if}
{#if confirming}
	<Confirm message={`Delete key ${title}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb { color: var(--muted); }
	.danger { color: var(--error); }
</style>
