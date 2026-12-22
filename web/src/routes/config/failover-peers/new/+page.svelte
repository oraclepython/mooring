<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import PeerForm from '../../../../lib/components/PeerForm.svelte';
</script>

<NewEntity collection="failover-peers" kind="failover-peer" uiBase="/config/failover-peers" noun="failover peer">
	{#snippet crumb()}<a href="/config/failover-peers">Failover peers</a>{/snippet}
	{#snippet form(ctx)}
		<PeerForm initial={null} step={ctx.step} applyLabel="Create in draft" batchOnly onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
