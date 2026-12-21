<script lang="ts">
	import { page } from '$app/state';
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from '../../../../../lib/components/EntityPage.svelte';
	import OtherItems from '../../../../../lib/components/OtherItems.svelte';
	import SubnetForm from '../../../../../lib/components/SubnetForm.svelte';
	import SubnetPools from '../../../../../lib/components/SubnetPools.svelte';
	import SubnetReservations from '../../../../../lib/components/SubnetReservations.svelte';
	import SubnetMap from '../../../../../lib/components/SubnetMap.svelte';
	import { idPath } from '../../../../../lib/api/paths';
	import type { components } from '../../../../../lib/api/schema';

	type Subnet = components['schemas']['Subnet'];
	type Created = Record<string, unknown> | null;
	const tabs = ['general', 'pools', 'map', 'options', 'statements', 'blocks', 'reservations', 'history'];
	const str = (v: unknown) => (typeof v === 'string' ? v : '');
	const id = $derived(page.params.id ?? '');
	const title = (e: Entity | null, c: Created) => str(e?.network) || str(c?.network);
	const count = (t: string, e: Entity | null) => (t === 'pools' ? ((e?.pools as unknown[] | undefined)?.length ?? 0) : undefined);
</script>

<EntityPage collection="subnets" uiBase="/network/subnets" noun="subnet" scope="subnet" {tabs} tabLabels={{ map: 'Address map' }} {title} {count} deleteTo={() => '/network/subnets'}>
	{#snippet crumb()}
		<a href="/network/subnets">Subnets</a> › 
	{/snippet}
	{#snippet tab(ctx: TabCtx)}
		{#if ctx.tab === 'pools'}
			<SubnetPools subnetId={id} />
		{:else if ctx.tab === 'reservations'}
			<SubnetReservations subnetId={id} />
		{:else if ctx.tab === 'map' && ctx.entity}
			<SubnetMap subnetId={id} network={str(ctx.entity.network)} usage={(ctx.entity as unknown as Subnet).usage} />
		{/if}
	{/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			{@const sub = ctx.entity as unknown as Subnet}
			{#if sub.netmask}<p class="muted">Netmask <code>{sub.netmask}</code></p>{/if}
			{#if sub.usage}<p class="muted">{sub.usage.leased} leased · {sub.usage.reserved} reserved · {sub.usage.pool} in pools · {sub.usage.size} addresses</p>{/if}
			<SubnetForm step={ctx.step} initial={sub} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload}>
				{@render ctx.deleteControls()}
			</SubnetForm>
			<OtherItems items={ctx.entity.other ?? []} />
		{:else if ctx.created}
			<SubnetForm initial={{ network: str(ctx.created.network), parent: str(ctx.created.parent) || 'global' }} batchOnly onapply={ctx.apply} onqueue={ctx.patchOp} />
			<section>
				<h2>Pools</h2>
				<a class="button" href={`/network/pools/new?subnet=${idPath(id)}`}>+ Pool</a>
			</section>
		{/if}
	{/snippet}
</EntityPage>

<style>
	.muted { color: var(--muted); }
</style>
