<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { idPath } from '../../../../lib/api/paths';
	import type { components } from '../../../../lib/api/schema';
	import AddToBatch from '../../../../lib/components/AddToBatch.svelte';
	import Confirm from '../../../../lib/components/Confirm.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import SpaceForm from '../../../../lib/components/SpaceForm.svelte';
	import WriteAnswer from '../../../../lib/components/WriteAnswer.svelte';
	import { batch, type BatchOp } from '../../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';
	import BatchOnly from '../../../../lib/components/BatchOnly.svelte';

	type Space = components['schemas']['OptionSpace'];
	type Written = Space & components['schemas']['WriteResult'];

	const id = $derived(page.params.id ?? '');
	const base = $derived(`/v1/option-spaces/${idPath(id)}`);
	let item = $state<Space | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<components['schemas']['WriteResult'] | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/option-spaces/{id}', { params: { path: { id } } });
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
		const r = await api.PATCH('/v1/option-spaces/{id}', { params: { path: { id }, header: { 'If-Match': etag } }, body: body as Space });
		const data = r.data as Written | undefined;
		if (!data) return problemOf(r.response, r.error);
		item = data;
		result = data;
		reloads++;
		return null;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await api.DELETE('/v1/option-spaces/{id}', { params: { path: { id }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto('/option-defs');
	}
	const st = stepState();
	const own = entityStep(st);
	const form = $derived(`/option-defs/spaces/${idPath(id)}`);
	// A option space created by a queued step (POST with this id) has no GET yet; the page edits it through further steps.
	const created = $derived.by(() => {
		const n = $batch.findIndex((o) => o.method === 'POST' && o.path === '/v1/option-spaces' && (o.body as { id?: unknown } | undefined)?.id === id);
		return n < 0 ? null : { n, body: $batch[n].body as Record<string, unknown> };
	});
	const title = $derived(item?.name ?? (created?.body.name as string | undefined) ?? id);
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
</script>

<nav class="crumb"><a href="/option-defs">Option defs</a> › <span>{title}</span></nav>
<h1>{title}</h1>
<StepBanner {st} />
<ProblemList problem={(st.kind === 'edit' || created) && loadProblem?.status === 404 ? null : loadProblem} />
{#if st.kind === 'edit' && loadProblem?.status === 404}<BatchOnly />{/if}
{#if !item && !own && loadProblem?.status === 404 && created}
	<p class="muted" role="status">This option space exists only in the batch (step {created.n + 1}); steps queued here apply after it</p>
	<SpaceForm initial={{ name: String(created.body.name ?? ''), code_width: Number(created.body.code_width ?? 1), length_width: Number(created.body.length_width ?? 1), hash_size: Number(created.body.hash_size ?? 0), comments: [] }} batchOnly onapply={apply} onqueue={patchOp} />
{/if}
{#if item}
	{#key reloads}
		<SpaceForm step={own} initial={item} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</SpaceForm>
	{/key}
	{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
	<WriteAnswer {result} />
{/if}
{#if confirming}
	<Confirm message={`Delete option space ${title}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}

<style>
	.crumb { color: var(--muted); }
	.danger { color: var(--error); }
</style>
