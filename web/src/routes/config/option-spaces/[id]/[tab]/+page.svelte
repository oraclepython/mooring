<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from '../../../../../lib/components/EntityPage.svelte';
	import SpaceForm from '../../../../../lib/components/SpaceForm.svelte';
	import SpaceDefinitions from '../../../../../lib/components/SpaceDefinitions.svelte';

	const title = (e: Entity | null, c: Record<string, unknown> | null) => (e && typeof e.name === 'string' ? e.name : typeof c?.name === 'string' ? c.name : '');
	const tabs = ['general', 'definitions', 'history'];
</script>

<EntityPage collection="option-spaces" uiBase="/config/option-spaces" noun="option space" {tabs} {title} deleteTo={() => '/config/option-spaces'}>
	{#snippet crumb()}<a href="/config/option-spaces">Option spaces</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<SpaceForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</SpaceForm>
		{:else if ctx.created}
			<SpaceForm initial={{ name: String(ctx.created.name ?? ''), code_width: Number(ctx.created.code_width ?? 1), length_width: Number(ctx.created.length_width ?? 1), hash_size: Number(ctx.created.hash_size ?? 0), comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
	{#snippet tab(t: TabCtx)}
		{#if t.tab === 'definitions'}<SpaceDefinitions spaceId={t.entity?.id ?? ''} />{/if}
	{/snippet}
</EntityPage>
