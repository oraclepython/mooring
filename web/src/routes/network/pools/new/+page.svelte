<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { idPath } from '../../../../lib/api/paths';
	import type { components } from '../../../../lib/api/schema';
	import PoolForm from '../../../../lib/components/PoolForm.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import { batch, type BatchOp } from '../../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';

	type Pool = components['schemas']['Pool'];
	const st = stepState();
	const own = entityStep(st);

	// The subnet comes in the URL as its id (?subnet=subnet=...), shown by its label.
	const subnet = $derived(page.url.searchParams.get('subnet') ?? '');
	let label = $state('');
	$effect(() => {
		const sid = subnet;
		label = '';
		if (!sid) return;
		void (async () => {
			const r = await api.GET('/v1/subnets/{id}', { params: { path: { id: sid } } });
			if (r.data?.network) label = r.data.network.replace('/', '_');
		})();
	});
	// A subnet that exists only in the batch has no GET: its queued network names it.
	const queuedNet = $derived($batch.find((o) => o.method === 'POST' && o.path === '/v1/subnets' && (o.body as { id?: unknown } | undefined)?.id === subnet)?.body as { network?: string } | undefined);
	const subnetLabel = $derived(label || queuedNet?.network?.replace('/', '_') || subnet);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await answered(api.POST('/v1/ids', { body: { kind: 'pool' } }), noRead);
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new pool' };
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await answered(api.POST('/v1/pools', { params: { header: { 'If-Match': etag } }, body: { ...body, subnet } as Pool }));
		if (!data?.id) return problemOf(response, error);
		await goto(`/network/pools/${idPath(data.id)}/general`);
		return null;
	}
	const form = $derived(`/network/pools/new?subnet=${subnet}`);
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/pools', body: { ...body, subnet, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`/network/pools/${idPath(id)}/general`);
	};
</script>

<nav class="crumb"><a href="/network/subnets">Subnets</a>{#if subnet} › <a href={`/network/subnets/${idPath(subnet)}/general`}>{subnetLabel}</a>{/if} › <span>New pool</span></nav>
<h1>New pool</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
{#if !subnet}<p role="alert">A new pool needs a subnet: open this page from a subnet's page (+ Pool)</p>{/if}
<PoolForm initial={null} step={own} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id || !subnet} />

<style>
	.crumb { color: var(--muted); }
</style>
