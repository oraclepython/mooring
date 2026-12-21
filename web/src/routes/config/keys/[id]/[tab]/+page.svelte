<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import KeyForm from '../../../../../lib/components/KeyForm.svelte';

	const title = (e: Entity | null, c: Record<string, unknown> | null) => (e && typeof e.name === 'string' ? e.name : typeof c?.name === 'string' ? c.name : '');
	const tabs = ['general', 'history'];
</script>

<EntityPage collection="keys" uiBase="/config/keys" noun="key" {tabs} {title} deleteTo={() => '/config/keys'}>
	{#snippet crumb()}<a href="/config/keys">Keys</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<!-- The form starts again after an apply (EntityPage keys it), so the typed secret is gone; a queued secret stays in memory (stores/secrets.ts). -->
			<KeyForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</KeyForm>
		{:else if ctx.created}
			<KeyForm initial={{ name: String(ctx.created.name ?? ''), algorithm: (String(ctx.created.algorithm ?? '') || 'hmac-sha256') as never, parent: 'global', comments: [] }} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>
