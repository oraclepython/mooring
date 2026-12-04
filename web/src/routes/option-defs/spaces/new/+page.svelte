<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { idPath } from '../../../../lib/api/paths';
	import type { components } from '../../../../lib/api/schema';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import SpaceForm from '../../../../lib/components/SpaceForm.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';

	type Space = components['schemas']['OptionSpace'];
	const st = stepState();
	const own = entityStep(st);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await api.POST('/v1/ids', { body: { kind: 'option-space' } });
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new option space' };
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/option-spaces', { params: { header: { 'If-Match': etag } }, body: body as Space });
		if (!data?.id) return problemOf(response, error);
		await goto(`/option-defs/spaces/${idPath(data.id)}`);
		return null;
	}
	const form = '/option-defs/spaces/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/option-spaces', body: { ...body, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`/option-defs/spaces/${idPath(id)}`);
	};
</script>

<nav class="crumb"><a href="/option-defs">Option defs</a> › <span>New space</span></nav>
<h1>New option space</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
<SpaceForm initial={null} step={own} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id} />

<style>
	.crumb { color: var(--muted); }
</style>
