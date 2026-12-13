<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import ZoneForm from '../../../../../lib/components/ZoneForm.svelte';

	const title = (e: Entity | null, c: Record<string, unknown> | null) => (e && typeof e.name === 'string' ? e.name : typeof c?.name === 'string' ? c.name : '');
	const tabs = ['general', 'history'];
</script>

<EntityPage collection="zones" uiBase="/config/zones" noun="zone" {tabs} {title} deleteTo={() => '/config/zones'}>
	{#snippet crumb()}<a href="/config/zones">Zones</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<ZoneForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</ZoneForm>
		{:else if ctx.created}
			<ZoneForm initial={{ name: String(ctx.created.name ?? ''), primary: (ctx.created.primary as string[] | undefined) ?? [], secondary: (ctx.created.secondary as string[] | undefined) ?? [], key: typeof ctx.created.key === 'string' ? ctx.created.key : null, parent: 'global', comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>
