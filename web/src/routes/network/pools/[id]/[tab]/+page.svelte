<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx } from '../../../../../lib/components/EntityPage.svelte';
	import OtherItems from '../../../../../lib/components/OtherItems.svelte';
	import PoolForm from '../../../../../lib/components/PoolForm.svelte';
	import { idPath } from '../../../../../lib/api/paths';
	import { batch } from '../../../../../lib/stores/batch';
	import type { components } from '../../../../../lib/api/schema';

	type Pool = components['schemas']['Pool'];
	type Created = Record<string, unknown> | null;
	const tabs = ['general', 'options', 'statements', 'blocks', 'history'];
	const str = (v: unknown) => (typeof v === 'string' ? v : '');
	function firstRange(b: Created): string {
		const r = (b?.ranges as { low?: string; high?: string }[] | undefined)?.[0];
		return r?.low ? `${r.low}-${r.high || r.low}` : '';
	}
	const title = (e: Entity | null, c: Created) => str(e?.key) || firstRange(c);
	// The pool's subnet: the stored one, else the subnet id the queued create names.
	const subnetOf = (e: Entity | null, c: Created) => str(e?.subnet) || str(c?.subnet);
	// A subnet that is only in the batch is named by its queued network.
	const queuedNet = (sid: string) => str(($batch.find((o) => o.method === 'POST' && o.path === '/v1/subnets' && (o.body as { id?: unknown } | undefined)?.id === sid)?.body as { network?: unknown } | undefined)?.network);
</script>

<EntityPage collection="pools" uiBase="/network/pools" noun="pool" scope="pool" {tabs} {title} deleteTo={(e) => (str(e?.subnet) ? `/network/subnets/${idPath(str(e?.subnet))}/general` : '/network/subnets')}>
	{#snippet crumb(e, c)}
		{@const sid = subnetOf(e, c)}
		<a href="/network/subnets">Subnets</a> › {#if sid}<a href={`/network/subnets/${idPath(sid)}/general`}>{str(e?.subnet_label) || queuedNet(sid) || sid}</a> › {/if}
	{/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<PoolForm step={ctx.step} initial={ctx.entity as unknown as Pool} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</PoolForm>
			<OtherItems items={ctx.entity.other ?? []} />
		{:else if ctx.created}
			<PoolForm initial={{ ranges: (ctx.created.ranges as Pool['ranges']) ?? [], permits: (ctx.created.permits as Pool['permits']) ?? [], failover_peer: str(ctx.created.failover_peer) }} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>
