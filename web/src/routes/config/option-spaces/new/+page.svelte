<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import SpaceForm from '../../../../lib/components/SpaceForm.svelte';
</script>

<NewEntity collection="option-spaces" kind="option-space" uiBase="/config/option-spaces" noun="option space">
	{#snippet crumb()}<a href="/config/option-spaces">Option spaces</a>{/snippet}
	{#snippet form(ctx)}
		<SpaceForm initial={null} step={ctx.step} applyLabel="Create in draft" onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
