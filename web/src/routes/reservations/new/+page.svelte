<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import { idPath } from '../../../lib/api/paths';
	import type { components } from '../../../lib/api/schema';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import ReservationForm from '../../../lib/components/ReservationForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';

	type Reservation = components['schemas']['Reservation'];
	const st = stepState();
	const own = entityStep(st);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await api.POST('/v1/ids', { body: { kind: 'host' } });
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new reservation' };
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/reservations', { params: { header: { 'If-Match': etag } }, body: body as Reservation });
		if (!data?.id) return problemOf(response, error);
		await goto(`/reservations/${idPath(data.id)}`);
		return null;
	}

	// A clicked grid cell opens the form with its IP filled in and the subnet as parent (not when a queued step is being edited).
	const address = own ? null : page.url.searchParams.get('address');
	const parent = own ? null : page.url.searchParams.get('parent');
	const prefill = address ? { fixed_addresses: [address], ...(parent ? { parent } : {}) } : null;
	let outside = $state(false);
	$effect(() => {
		if (!address || !parent || !/^subnet=[0-9a-f-]+$/.test(parent)) return;
		void api.GET('/v1/subnets/{id}/grid', { params: { path: { id: parent } } }).then(({ data }) => {
			outside = !!data?.cells.find((c) => c.address === address)?.flags.includes('static-range');
		});
	});
	const form = '/reservations/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/reservations', body: { ...body, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`/reservations/${idPath(id)}`);
	};
</script>

<nav class="crumb"><a href="/reservations">Reservations</a> › <span>New</span></nav>
<h1>New reservation</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
{#if outside}<p class="warn" role="status">outside the reservation range</p>{/if}
<ReservationForm initial={null} step={own} {prefill} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id} />

<style>
	.crumb { color: var(--muted); }
	.warn { color: var(--warn-text); background: var(--warn-bg); padding: 0.25rem 0.5rem; }
</style>
