<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from '../../../../../lib/components/EntityPage.svelte';
	import SharedNetworkForm from '../../../../../lib/components/SharedNetworkForm.svelte';
	import { api, problemOf } from '../../../../../lib/api/client';
	import { idPath } from '../../../../../lib/api/paths';
	import ProblemList from '../../../../../lib/components/ProblemList.svelte';

	const title = (e: Entity | null, c: Record<string, unknown> | null) => {
		const v = (e ?? c)?.name;
		return typeof v === 'string' ? v : '';
	};
	const tabs = ['general', 'subnets', 'options', 'statements', 'blocks', 'other', 'history'];

	type Sub = { id: string; network?: string };
	async function loadSubnets(id: string) {
		const { data, response, error } = await api.GET('/v1/shared-networks/{id}/subnets' as never, { params: { path: { id } } } as never);
		return { problem: problemOf(response, error), rows: ((data as { subnets?: Sub[] } | undefined)?.subnets ?? []) as Sub[] };
	}
</script>

<EntityPage collection="shared-networks" uiBase="/network/shared-networks" noun="shared network" {tabs} scope="shared-network" {title} deleteTo={() => '/network/shared-networks'}>
	{#snippet crumb()}<a href="/network/shared-networks">Shared networks</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<SharedNetworkForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</SharedNetworkForm>
		{:else if ctx.created}
			<SharedNetworkForm initial={{ id: '', name: String(ctx.created.name ?? ''), parent: String(ctx.created.parent ?? '') || 'global', comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
	{#snippet tab(t: TabCtx)}
		{#if t.tab === 'subnets' && t.entity}
			{#await loadSubnets(t.entity.id) then r}
				{#if r.problem}
					<ProblemList problem={r.problem} />
				{:else if r.rows.length === 0}
					<p class="muted">No subnets</p>
				{:else}
					<table>
						<thead><tr><th>Network</th></tr></thead>
						<tbody>
							{#each r.rows as s}
								<tr><td><a href={`/network/subnets/${idPath(s.id)}/general`}>{s.network || s.id}</a></td></tr>
							{/each}
						</tbody>
					</table>
				{/if}
			{/await}
		{/if}
	{/snippet}
</EntityPage>

<style>
	.muted { color: var(--muted); }
</style>
