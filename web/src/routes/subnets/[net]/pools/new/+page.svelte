<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../../../lib/api/client';
	import { draftEtag } from '../../../../../lib/api/etag';
	import { subnetPath } from '../../../../../lib/api/paths';
	import type { components } from '../../../../../lib/api/schema';
	import PoolForm from '../../../../../lib/components/PoolForm.svelte';
	import type { BatchOp } from '../../../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../../../lib/stepedit';
	import StepBanner from '../../../../../lib/components/StepBanner.svelte';

	type Pool = components['schemas']['Pool'];
	const net = $derived(page.params.net ?? '');
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/subnets/{net}/pools', { params: { path: { net }, header: { 'If-Match': etag } }, body: body as Pool });
		if (!data) return problemOf(response, error);
		await goto(`/subnets/${encodeURIComponent(net)}/pools/${encodeURIComponent(data.key ?? '')}`);
		return null;
	}
	const st = stepState();
	const form = $derived(`/subnets/${encodeURIComponent(net)}/pools/new`);
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: `${subnetPath(net)}/pools`, body });
</script>

<nav class="crumb"><a href="/subnets">Subnets</a> › <a href={`/subnets/${encodeURIComponent(net)}`}>{net}</a> › <span>New pool</span></nav>
<h1>New pool</h1>
<StepBanner {st} />
<PoolForm initial={null} step={entityStep(st)} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
