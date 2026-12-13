<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import ClassForm from '../../../../lib/components/ClassForm.svelte';
</script>

<NewEntity collection="classes" kind="class" uiBase="/config/classes" noun="class">
	{#snippet crumb()}<a href="/config/classes">Classes</a>{/snippet}
	{#snippet form(ctx)}
		<ClassForm initial={null} step={ctx.step} applyLabel="Create in draft" onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
