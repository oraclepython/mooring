<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import DefForm from '../../../lib/components/DefForm.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { entityStep, stepState } from '../../../lib/stepedit';
	import StepBanner from '../../../lib/components/StepBanner.svelte';

	type Def = components['schemas']['OptionDefinition'];
	let spaces = $state<string[]>([]);
	$effect(() => {
		void (async () => {
			const { data } = await api.GET('/v1/option-spaces');
			spaces = (data?.option_spaces ?? []).map((s) => s.name ?? '').filter(Boolean);
		})();
	});
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await api.POST('/v1/option-definitions', { params: { header: { 'If-Match': etag } }, body: body as Def });
		if (!data) return problemOf(response, error);
		await goto(`/option-defs/${encodeURIComponent(data.key ?? `${body.space}.${body.name}`)}`);
		return null;
	}
	const st = stepState();
	const form = '/option-defs/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/option-definitions', body });
</script>

<nav class="crumb"><a href="/option-defs">Option defs</a> › <span>New definition</span></nav>
<h1>New option definition</h1>
<StepBanner {st} />
<DefForm initial={null} step={entityStep(st)} {spaces} applyLabel="Create in draft" onapply={create} onqueue={op} />

<style>
	.crumb { color: var(--muted); }
</style>
