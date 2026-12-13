<script lang="ts">
	import EntityPage from './EntityPage.svelte';
	import type { Entity, GeneralCtx } from './EntityPage.svelte';
	import ProblemList from './ProblemList.svelte';
	import type { Problem } from '../api/client';
	let problem = $state<Problem | null>(null);
	const title = (e: Entity | null) => (typeof e?.name === 'string' ? e.name : '');
</script>

<EntityPage
	collection="groups"
	uiBase="/config/groups"
	noun="group"
	tabs={['general', 'options', 'statements', 'blocks', 'other', 'history']}
	scope="group"
	{title}
	deleteTo={() => '/config/groups'}
>
	{#snippet crumb()}<a href="/config/groups">Groups</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		<form>
			<output aria-label="parent">{String(ctx.entity?.parent ?? '')}</output>
			<button type="button" onclick={async () => (problem = await ctx.apply({ name: 'x' }))}>Save</button>
			{@render ctx.deleteControls()}
		</form>
		<ProblemList {problem} />
	{/snippet}
</EntityPage>
