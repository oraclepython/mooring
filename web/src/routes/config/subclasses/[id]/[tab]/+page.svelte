<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import SubclassForm from '../../../../../lib/components/SubclassForm.svelte';
	import { idPath } from '../../../../../lib/api/paths';

	const title = (e: Entity | null, c: Record<string, unknown> | null) => {
		const v = (e ?? c)?.data;
		return typeof v === 'string' ? v : '';
	};
	const tabs = ['general', 'options', 'statements', 'blocks', 'other', 'history'];
</script>

<EntityPage collection="subclasses" uiBase="/config/subclasses" noun="subclass" {tabs} scope="subclass" {title} deleteTo={(e) => (e && typeof e.class === 'string' && e.class ? `/config/classes/${idPath(e.class)}/subclasses` : '/config/classes')}>
	{#snippet crumb(e)}<a href="/config/classes">Classes</a> › {#if e && typeof e.class === 'string' && e.class}<a href={`/config/classes/${idPath(e.class)}/general`}>{String(e.class_name ?? e.class)}</a> › {/if}{/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<SubclassForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp}>
				{@render ctx.deleteControls()}
			</SubclassForm>
		{:else if ctx.created}
			<SubclassForm initial={{ id: '', class: String(ctx.created.class ?? ''), data: String(ctx.created.data ?? ''), comments: [] } as never} onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>
