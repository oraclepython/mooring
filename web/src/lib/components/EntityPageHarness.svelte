<script lang="ts">
	import EntityPage from './EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from './EntityPage.svelte';
	import ProblemList from './ProblemList.svelte';
	import type { Problem } from '../api/client';
	import type { Scope } from '../stores/catalogue';
	let { tabs = ['general', 'options', 'statements', 'blocks', 'other', 'history'], scope = 'group', extras = false }: { tabs?: string[]; scope?: Scope | null; extras?: boolean } = $props();
	let typed = $state('');
	let problem = $state<Problem | null>(null);
	const title = (e: Entity | null, c: Record<string, unknown> | null) => (typeof e?.name === 'string' ? e.name : typeof c?.name === 'string' ? c.name : '');
</script>

{#snippet chip(e: Entity)}<em>chip {e.name}</em>{/snippet}
{#snippet line(e: Entity)}<p>line {e.name}</p>{/snippet}
{#snippet tabBody(ctx: TabCtx)}<button type="button" onclick={() => ctx.refresh()}>Refresh</button>{/snippet}

<EntityPage
	collection="groups"
	uiBase="/config/groups"
	noun="group"
	{tabs}
	scope={scope ?? undefined}
	{title}
	deleteTo={() => '/config/groups'}
	badge={extras ? chip : undefined}
	subtitle={extras ? line : undefined}
	headerDelete={extras}
	editsQueued={extras}
	count={extras ? (t) => (t === 'history' ? 7 : undefined) : undefined}
	tab={extras ? tabBody : undefined}
>
	{#snippet crumb()}<a href="/config/groups">Groups</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		<form>
			<input aria-label="typed" bind:value={typed} />
			{#if extras}<span>step {ctx.step ? 'yes' : 'no'}</span><span>created {String(ctx.created?.name ?? '')}</span>{/if}
			<output aria-label="parent">{String(ctx.entity?.parent ?? '')}</output>
			<button type="button" onclick={async () => (problem = await ctx.apply({ name: 'x' }))}>Save</button>
			<button type="button" onclick={() => ctx.reload()}>Reload</button>
			{#if !extras}{@render ctx.deleteControls()}{/if}
		</form>
		<ProblemList {problem} />
	{/snippet}
</EntityPage>
