<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, problemOf, type Problem } from '../../../../../lib/api/client';
	import { draftEtag } from '../../../../../lib/api/etag';
	import { subnetPath } from '../../../../../lib/api/paths';
	import type { components } from '../../../../../lib/api/schema';
	import PoolForm from '../../../../../lib/components/PoolForm.svelte';
	import type { BatchOp } from '../../../../../lib/stores/batch';

	type Pool = components['schemas']['Pool'];
	const net = $derived(page.params.net ?? '');
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		// CONCERN: openapi.json lists no If-Match header parameter on this POST (it documents 412/428); the cast keeps the typed client from dropping it.
		const params = { path: { net }, header: { 'If-Match': etag } } as unknown as { path: { net: string } };
		const { data, response, error } = await api.POST('/v1/subnets/{net}/pools', { params, body: body as Pool });
		if (!data) return problemOf(response, error);
		await goto(`/subnets/${encodeURIComponent(net)}/pools/${encodeURIComponent(data.key ?? '')}`);
		return null;
	}
	const op = (body: Record<string, unknown>): BatchOp => ({ method: 'POST', path: `${subnetPath(net)}/pools`, body });
</script>

<nav class="crumb"><a href="/subnets">Subnets</a> › <a href={`/subnets/${encodeURIComponent(net)}`}>{net}</a> › <span>New pool</span></nav>
<h1>New pool</h1>
<PoolForm initial={null} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
