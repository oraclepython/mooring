<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import DefForm from '../../../../../lib/components/DefForm.svelte';

	const title = (e: Entity | null, c: Record<string, unknown> | null) =>
		e && typeof e.key === 'string' ? e.key : c ? `${String(c.space ?? 'dhcp')}.${String(c.name ?? '')}` : '';
	const tabs = ['general', 'history'];
</script>

<EntityPage collection="option-definitions" uiBase="/config/option-defs" noun="option definition" {tabs} {title} deleteTo={() => '/config/option-defs'}>
	{#snippet crumb()}<a href="/config/option-defs">Option definitions</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<DefForm step={ctx.step} initial={ctx.entity as never} spaces={typeof ctx.entity.space === 'string' ? [ctx.entity.space] : []} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</DefForm>
		{:else if ctx.created}
			<DefForm initial={{ space: String(ctx.created.space ?? 'dhcp'), name: String(ctx.created.name ?? ''), code: Number(ctx.created.code ?? 0), format: String(ctx.created.format ?? ''), comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>
