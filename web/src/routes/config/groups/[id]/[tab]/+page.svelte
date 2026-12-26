<script lang="ts">
	import AddToBatch from '../../../../../lib/components/AddToBatch.svelte';
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from '../../../../../lib/components/EntityPage.svelte';
	import GroupForm from '../../../../../lib/components/GroupForm.svelte';
	import LocalPages from '../../../../../lib/components/LocalPages.svelte';
	import { idPath } from '../../../../../lib/api/paths';

	type Member = { kind: 'host' | 'subnet' | 'shared-network' | 'group'; id: string; name: string };
	const href = (m: Member) => {
		const i = idPath(m.id);
		switch (m.kind) {
			case 'host': return `/network/reservations/${i}/general`;
			case 'subnet': return `/network/subnets/${i}/general`;
			case 'shared-network': return `/network/shared-networks/${i}/general`;
			default: return `/config/groups/${i}/general`;
		}
	};
	const title = (e: Entity | null, c: Record<string, unknown> | null) => {
		const g = e ?? c;
		return g ? (typeof g.name === 'string' && g.name ? g.name : '(anonymous group)') : '';
	};
	const tabs = ['general', 'members', 'options', 'statements', 'blocks', 'other', 'history'];
</script>

<EntityPage collection="groups" uiBase="/config/groups" noun="group" {tabs} scope="group" {title} deleteTo={() => '/config/groups'}>
	{#snippet crumb()}<a href="/config/groups">Groups</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<GroupForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</GroupForm>
		{:else if ctx.created}
			<GroupForm initial={{ id: '', name: String(ctx.created.name ?? ''), parent: String(ctx.created.parent ?? '') || 'global', comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
	{#snippet tab(t: TabCtx)}
		{#if t.tab === 'members'}
			{@const members = ((t.entity?.members ?? []) as Member[])}
			<p class="muted">Members move by their own Parent field</p>
			{#if members.length === 0}
				<p class="muted">No members</p>
			{:else}
				<LocalPages rows={members}>
					{#snippet children(page: Member[])}
						<table>
							<thead><tr><th>Kind</th><th>Name</th></tr></thead>
							<tbody>
								{#each page as m}
									<tr><td>{m.kind}</td><td><a href={href(m)}>{m.name || m.id}</a></td></tr>
								{/each}
							</tbody>
						</table>
					{/snippet}
				</LocalPages>
			{/if}
		{/if}
	{/snippet}
</EntityPage>

<style>
	.muted { color: var(--muted); }
</style>
