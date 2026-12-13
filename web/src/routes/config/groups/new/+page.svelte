<script lang="ts">
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import GroupForm from '../../../../lib/components/GroupForm.svelte';
</script>

<NewEntity collection="groups" kind="group" uiBase="/config/groups" noun="group">
	{#snippet crumb()}<a href="/config/groups">Groups</a>{/snippet}
	{#snippet form(ctx)}
		<GroupForm initial={null} step={ctx.step} applyLabel="Create in draft" onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
