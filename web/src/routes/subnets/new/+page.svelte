<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import { subnetKey } from '../../../lib/api/paths';
	import type { components } from '../../../lib/api/schema';
	import SubnetForm from '../../../lib/components/SubnetForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';

	type Subnet = components['schemas']['Subnet'];
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/subnets', { params: { header: { 'If-Match': etag } }, body: body as Subnet });
		if (!data) return problemOf(response, error);
		await goto(`/subnets/${encodeURIComponent(subnetKey({ network: data.network ?? String(body.network), netmask: data.netmask }))}`);
		return null;
	}
	const st = stepState();
	const form = '/subnets/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/subnets', body });
</script>

<nav class="crumb"><a href="/subnets">Subnets</a> › <span>New</span></nav>
<h1>New subnet</h1>
<StepBanner {st} />
<SubnetForm initial={null} step={entityStep(st)} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
