<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from '../../../../../lib/components/EntityPage.svelte';
	import ClassForm from '../../../../../lib/components/ClassForm.svelte';
	import LocalPages from '../../../../../lib/components/LocalPages.svelte';
	import { idPath } from '../../../../../lib/api/paths';

	type Sub = { id: string; data: string };
	const title = (e: Entity | null, c: Record<string, unknown> | null) => {
		const v = (e ?? c)?.name;
		return typeof v === 'string' ? v : '';
	};
	const tabs = ['general', 'subclasses', 'options', 'statements', 'blocks', 'other', 'history'];
</script>

<EntityPage collection="classes" uiBase="/config/classes" noun="class" {tabs} scope="class" {title} deleteTo={() => '/config/classes'}>
	{#snippet crumb()}<a href="/config/classes">Classes</a> › {/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<ClassForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</ClassForm>
		{:else if ctx.created}
			<ClassForm initial={{ id: '', name: String(ctx.created.name ?? ''), keyword: String(ctx.created.keyword ?? '') || 'class', comments: [] } as never} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
	{#snippet tab(t: TabCtx)}
		{#if t.tab === 'subclasses'}
			{@const subs = ((t.entity?.subclasses ?? []) as Sub[])}
			{#if subs.length === 0}
				<p class="muted">No subclasses</p>
			{:else}
				<LocalPages rows={subs}>
					{#snippet children(page: Sub[])}
						<table>
							<thead><tr><th>Data</th></tr></thead>
							<tbody>
								{#each page as s}
									<tr><td><a class="mono" href={`/config/subclasses/${idPath(s.id)}/general`}>{s.data}</a></td></tr>
								{/each}
							</tbody>
						</table>
					{/snippet}
				</LocalPages>
			{/if}
			{#if t.entity}<p><a href={`/config/subclasses/new?class=${idPath(t.entity.id)}`}>New subclass</a></p>{/if}
		{/if}
	{/snippet}
</EntityPage>

<style>
	.muted { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
</style>
