<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import type { components } from '../../../../lib/api/schema';
	import AddToBatch from '../../../../lib/components/AddToBatch.svelte';
	import Confirm from '../../../../lib/components/Confirm.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import SpaceForm from '../../../../lib/components/SpaceForm.svelte';
	import WriteAnswer from '../../../../lib/components/WriteAnswer.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';
	import BatchOnly from '../../../../lib/components/BatchOnly.svelte';

	type Space = components['schemas']['OptionSpace'];
	type Written = Space & components['schemas']['WriteResult'];

	const name = $derived(page.params.name ?? '');
	const base = $derived(`/v1/option-spaces/${encodeURIComponent(name)}`);
	let item = $state<Space | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<components['schemas']['WriteResult'] | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/option-spaces/{name}', { params: { path: { name } } });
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
		const r = await api.PATCH('/v1/option-spaces/{name}', { params: { path: { name }, header: { 'If-Match': etag } }, body: body as Space });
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
		const r = await api.DELETE('/v1/option-spaces/{name}', { params: { path: { name }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto('/option-defs');
	}
	const st = stepState();
	const own = entityStep(st);
	const form = $derived(`/option-defs/spaces/${encodeURIComponent(name)}`);
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
</script>

<nav class="crumb"><a href="/option-defs">Option defs</a> › <span>{name}</span></nav>
<h1>{name}</h1>
<StepBanner {st} />
<ProblemList problem={st.kind === 'edit' && loadProblem?.status === 404 ? null : loadProblem} />
{#if st.kind === 'edit' && loadProblem?.status === 404}<BatchOnly />{/if}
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
	<Confirm message={`Delete option space ${name}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}

<style>
	.crumb { color: var(--muted); }
	.danger { color: var(--error); }
</style>
