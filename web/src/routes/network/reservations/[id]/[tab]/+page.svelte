<script lang="ts">
	import EntityPage from '../../../../../lib/components/EntityPage.svelte';
	import type { Entity, GeneralCtx, TabCtx } from '../../../../../lib/components/EntityPage.svelte';
	import OtherItems from '../../../../../lib/components/OtherItems.svelte';
	import ReservationForm from '../../../../../lib/components/ReservationForm.svelte';
	import HostLeases from '../../../../../lib/components/HostLeases.svelte';
	import HostDns from '../../../../../lib/components/HostDns.svelte';
	import LifecycleBlock from '../../../../../lib/components/LifecycleBlock.svelte';
	import StatusChip from '../../../../../lib/components/StatusChip.svelte';
	import { page } from '$app/state';
	import ReservationCrumb from '../../../../../lib/components/ReservationCrumb.svelte';
	import { fromQuery, reservationsHref, subnetParam } from '../../../../../lib/fromsubnet';
	import { bodyOf } from '../../../../../lib/stepedit';
	import type { LifecycleStatus } from '../../../../../lib/stores/lifecycle';

	type Created = Record<string, unknown> | null;
	const tabs = ['general', 'options', 'statements', 'blocks', 'leases', 'dns', 'lifecycle', 'history'];
	const str = (v: unknown) => (typeof v === 'string' ? v : '');
	const id = $derived(page.params.id ?? '');
	// The subnet whose page opened this one (?from=).
	const from = $derived(subnetParam(page.url, 'from'));
	const title = (e: Entity | null, c: Created) => str(e?.name) || str(c?.name);
	const fixed = (e: Entity) => (e.fixed_addresses as string[] | undefined) ?? [];
</script>

<EntityPage collection="reservations" uiBase="/network/reservations" noun="reservation" scope="host" {tabs} tabLabels={{ dns: 'DNS' }} {title} headerDelete editsQueued deleteTo={() => reservationsHref(from)} keep={fromQuery(from)}>
	{#snippet crumb()}
		<ReservationCrumb {from} />
	{/snippet}
	{#snippet badge(e: Entity)}
		{@const state = (e.lifecycle as LifecycleStatus | null | undefined)?.state}
		{#if state}<StatusChip>{state}</StatusChip>{/if}
	{/snippet}
	{#snippet subtitle(e: Entity)}
		<p class="muted sub">{[str(e.mac), fixed(e).join(', ')].filter(Boolean).join(' · ')}</p>
	{/snippet}
	{#snippet tab(ctx: TabCtx)}
		{@const e = ctx.entity}
		{#if ctx.tab === 'leases'}
			<HostLeases hostId={id} />
		{:else if ctx.tab === 'dns'}
			<HostDns hostId={id} />
		{:else if ctx.tab === 'lifecycle'}
			{#if e?.lifecycle}<LifecycleBlock hostId={e.id} name={str(e.name) || e.id} status={e.lifecycle as LifecycleStatus} onchange={ctx.refresh} />{:else}<p class="muted">Not tracked.</p>{/if}
		{/if}
	{/snippet}
	{#snippet general(ctx: GeneralCtx)}
		{#if ctx.entity}
			<ReservationForm step={ctx.step} initial={ctx.entity as never} onapply={ctx.apply} onqueue={ctx.patchOp} onreload={ctx.reload} />
			<OtherItems items={ctx.entity.other ?? []} />
		{:else if ctx.step}
			<!-- A queued PATCH of a host that is only in the batch: filled from the queued body, the name from the queued create. -->
			<ReservationForm initial={null} step={{ ...ctx.step, op: { ...ctx.step.op, body: { ...(ctx.created?.name ? { name: ctx.created.name } : {}), ...bodyOf(ctx.step) } } }} onapply={ctx.apply} onqueue={ctx.patchOp} />
		{:else if ctx.created}
			<ReservationForm initial={null} seed={ctx.created} onapply={ctx.apply} onqueue={ctx.patchOp} />
		{/if}
	{/snippet}
</EntityPage>

<style>
	.muted { color: var(--muted); }
	.sub { margin: 0 0 0.6rem; }
</style>
