<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import PeerForm from '../../../../../lib/components/PeerForm.svelte';

	const title = (e: Entity | null) => (e && typeof e.name === 'string' ? e.name : '');
	const tabs = ['general', 'history'];
</script>

<EntityPage collection="failover-peers" uiBase="/config/failover-peers" noun="failover peer" {tabs} {title} deleteTo={() => '/config/failover-peers'}>
	{#snippet crumb()}<a href="/config/failover-peers">Failover peers</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<PeerForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</PeerForm>
		{/if}
	{/snippet}
</EntityPage>
