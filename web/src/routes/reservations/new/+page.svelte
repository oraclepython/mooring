<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import ReservationForm from '../../../lib/components/ReservationForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';

	type Reservation = components['schemas']['Reservation'];
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/reservations', { params: { header: { 'If-Match': etag } }, body: body as Reservation });
		if (!data) return problemOf(response, error);
		await goto(`/reservations/${encodeURIComponent(data.name ?? String(body.name))}`);
		return null;
	}
	const st = stepState();
	const form = '/reservations/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/reservations', body });
</script>

<nav class="crumb"><a href="/reservations">Reservations</a> › <span>New</span></nav>
<h1>New reservation</h1>
<StepBanner {st} />
<ReservationForm initial={null} step={entityStep(st)} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
