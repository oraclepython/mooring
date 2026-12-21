<script lang="ts">
	import EntityPage from './EntityPage.svelte';
	import type { Entity, GeneralCtx } from './EntityPage.svelte';
	import ProblemList from './ProblemList.svelte';
	import type { Problem } from '../api/client';
	import type { Scope } from '../stores/catalogue';
	let { tabs = ['general', 'options', 'statements', 'blocks', 'other', 'history'], scope = 'group' }: { tabs?: string[]; scope?: Scope | null } = $props();
	let problem = $state<Problem | null>(null);
	const title = (e: Entity | null) => (typeof e?.name === 'string' ? e.name : '');
</script>

<EntityPage
	collection="groups"
	uiBase="/config/groups"
	noun="group"
	{tabs}
	scope={scope ?? undefined}
	{title}
	deleteTo={() => '/config/groups'}
>
	{#snippet crumb()}<a href="/config/groups">Groups</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		<form>
			<output aria-label="parent">{String(ctx.entity?.parent ?? '')}</output>
			<button type="button" onclick={async () => (problem = await ctx.apply({ name: 'x' }))}>Save</button>
			<button type="button" onclick={() => ctx.reload()}>Reload</button>
			{@render ctx.deleteControls()}
		</form>
		<ProblemList {problem} />
	{/snippet}
</EntityPage>
