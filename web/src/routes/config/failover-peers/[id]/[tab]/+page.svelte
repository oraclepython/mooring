<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import PeerForm from '../../../../../lib/components/PeerForm.svelte';

	const title = (e: Entity | null, c: Record<string, unknown> | null) => {
		const v = (e ?? c)?.name;
		return typeof v === 'string' ? v : '';
	};
	const tabs = ['general', 'history'];
</script>

<EntityPage collection="failover-peers" uiBase="/config/failover-peers" noun="failover peer" {tabs} {title} deleteTo={() => '/config/failover-peers'}>
	{#snippet crumb()}<a href="/config/failover-peers">Failover peers</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<PeerForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</PeerForm>
		{:else if ctx.created}
			<PeerForm initial={{ id: '', name: String(ctx.created.name ?? ''), parent: 'global', statements: ((ctx.created.statements ?? []) as { text?: string }[]).map((s) => ({ text: String(s.text ?? '') })), comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>
