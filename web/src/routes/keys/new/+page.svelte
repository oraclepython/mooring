<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import KeyForm from '../../../lib/components/KeyForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';

	type Key = components['schemas']['Key'];
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/keys', { params: { header: { 'If-Match': etag } }, body: body as Key });
		if (!data) return problemOf(response, error);
		await goto(`/keys/${encodeURIComponent(data.name ?? String(body.name))}`);
		return null;
	}
	const op = (body: Record<string, unknown>): BatchOp => ({ method: 'POST', path: '/v1/keys', body });
</script>

<nav class="crumb"><a href="/keys">Keys · Zones</a> › <span>New key</span></nav>
<h1>New key</h1>
<KeyForm initial={null} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
