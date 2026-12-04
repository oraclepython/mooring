<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import { idPath } from '../../../lib/api/paths';
	import type { components } from '../../../lib/api/schema';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import DefForm from '../../../lib/components/DefForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';

	type Def = components['schemas']['OptionDefinition'];
	const st = stepState();
	const own = entityStep(st);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await api.POST('/v1/ids', { body: { kind: 'option-def' } });
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new option definition' };
		})();
	});
	let spaces = $state<string[]>([]);
	$effect(() => {
		void (async () => {
			const { data } = await api.GET('/v1/option-spaces');
			spaces = (data?.option_spaces ?? []).map((s) => s.name ?? '').filter(Boolean);
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/option-definitions', { params: { header: { 'If-Match': etag } }, body: body as Def });
		if (!data?.id) return problemOf(response, error);
		await goto(`/option-defs/${idPath(data.id)}`);
		return null;
	}
	const form = '/option-defs/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/option-definitions', body: { ...body, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`/option-defs/${idPath(id)}`);
	};
</script>

<nav class="crumb"><a href="/option-defs">Option defs</a> › <span>New definition</span></nav>
<h1>New option definition</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
<DefForm initial={null} step={own} {spaces} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id} />

<style>
	.crumb { color: var(--muted); }
</style>
