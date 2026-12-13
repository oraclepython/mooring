<script lang="ts">
	import NewEntity from './NewEntity.svelte';
	import type { NewCtx } from './NewEntity.svelte';
	import AddToBatch from './AddToBatch.svelte';
	import type { Problem } from '../api/client';
	let problem = $state<Problem | null>(null);
</script>

<NewEntity collection="groups" kind="group" uiBase="/config/groups" noun="group">
	{#snippet crumb()}<a href="/config/groups">Groups</a>{/snippet}
	{#snippet form(ctx: NewCtx)}
		<button type="button" disabled={ctx.disabled} onclick={async () => (problem = await ctx.create({ name: 'g' }))}>Create</button>
		<AddToBatch op={() => ctx.op({ name: 'g' })} disabled={ctx.disabled} onadded={ctx.added} />
		{#if problem}<p>{problem.title}</p>{/if}
	{/snippet}
</NewEntity>
