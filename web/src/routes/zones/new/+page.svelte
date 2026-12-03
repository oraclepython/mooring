<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import ZoneForm from '../../../lib/components/ZoneForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';

	type Zone = components['schemas']['Zone'];
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/zones', { params: { header: { 'If-Match': etag } }, body: body as Zone });
		if (!data) return problemOf(response, error);
		await goto(`/zones/${encodeURIComponent(data.name ?? String(body.name))}`);
		return null;
	}
	const op = (body: Record<string, unknown>): BatchOp => ({ method: 'POST', path: '/v1/zones', body });
</script>

<nav class="crumb"><a href="/keys">Keys · Zones</a> › <span>New zone</span></nav>
<h1>New zone</h1>
<ZoneForm initial={null} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
