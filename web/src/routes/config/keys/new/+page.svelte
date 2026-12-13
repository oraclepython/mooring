<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import KeyForm from '../../../../lib/components/KeyForm.svelte';
</script>

<NewEntity collection="keys" kind="key" uiBase="/config/keys" noun="key">
	{#snippet crumb()}<a href="/config/keys">Keys</a>{/snippet}
	{#snippet form(ctx)}
		<KeyForm initial={null} step={ctx.step} applyLabel="Create in draft" onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
