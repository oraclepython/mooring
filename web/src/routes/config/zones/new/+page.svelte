<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import ZoneForm from '../../../../lib/components/ZoneForm.svelte';
</script>

<NewEntity collection="zones" kind="zone" uiBase="/config/zones" noun="zone">
	{#snippet crumb()}<a href="/config/zones">Zones</a>{/snippet}
	{#snippet form(ctx)}
		<ZoneForm initial={null} step={ctx.step} applyLabel="Create in draft" onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
