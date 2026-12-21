<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import SharedNetworkForm from '../../../../lib/components/SharedNetworkForm.svelte';
</script>

<NewEntity collection="shared-networks" kind="shared-network" uiBase="/network/shared-networks" noun="shared network">
	{#snippet crumb()}<a href="/network/shared-networks">Shared networks</a>{/snippet}
	{#snippet form(ctx)}
		<SharedNetworkForm initial={null} step={ctx.step} applyLabel="Create in draft" batchOnly onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
