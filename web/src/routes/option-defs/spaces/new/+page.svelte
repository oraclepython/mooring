<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import type { components } from '../../../../lib/api/schema';
	import SpaceForm from '../../../../lib/components/SpaceForm.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';

	type Space = components['schemas']['OptionSpace'];
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/option-spaces', { params: { header: { 'If-Match': etag } }, body: body as Space });
		if (!data) return problemOf(response, error);
		await goto(`/option-defs/spaces/${encodeURIComponent(data.name ?? String(body.name))}`);
		return null;
	}
	const st = stepState();
	const form = '/option-defs/spaces/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/option-spaces', body });
</script>

<nav class="crumb"><a href="/option-defs">Option defs</a> › <span>New space</span></nav>
<h1>New option space</h1>
<StepBanner {st} />
<SpaceForm initial={null} step={entityStep(st)} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
