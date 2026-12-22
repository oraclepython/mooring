<script lang="ts">
	import { goto } from '$app/navigation';
	import { answered, api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { idPath } from '../../../../lib/api/paths';
	import type { components } from '../../../../lib/api/schema';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import SubnetForm from '../../../../lib/components/SubnetForm.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';

	type Subnet = components['schemas']['Subnet'];
	const st = stepState();
	const own = entityStep(st);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await answered(api.POST('/v1/ids', { body: { kind: 'subnet' } }), noRead);
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new subnet' };
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await answered(api.POST('/v1/subnets', { params: { header: { 'If-Match': etag } }, body: body as Subnet }));
		if (!data?.id) return problemOf(response, error);
		await goto(`/network/subnets/${idPath(data.id)}/general`);
		return null;
	}
	const form = '/network/subnets/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/subnets', body: { ...body, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`/network/subnets/${idPath(id)}/general`);
	};
</script>

<nav class="crumb"><a href="/network/subnets">Subnets</a> › <span>New</span></nav>
<h1>New subnet</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
<SubnetForm initial={null} step={own} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id} />

<style>
	.crumb { color: var(--muted); }
</style>
