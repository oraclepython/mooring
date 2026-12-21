<script lang="ts">
	import { mooring } from '../../../../../lib/stores/mooring';
	import Subject from '../../../../../lib/components/Subject.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, problemOf, type Problem } from '../../../../../lib/api/client';
	import { draftEtag } from '../../../../../lib/api/etag';
	import { idPath } from '../../../../../lib/api/paths';
	import type { components } from '../../../../../lib/api/schema';
	import RangesPanel from '../../../../../lib/components/RangesPanel.svelte';
	import AddressGrid from '../../../../../lib/components/AddressGrid.svelte';
	import LeasesView from '../../../../../lib/components/LeasesView.svelte';
	import HandMark from '../../../../../lib/components/HandMark.svelte';
	import Confirm from '../../../../../lib/components/Confirm.svelte';
	import OptionsEditor from '../../../../../lib/components/OptionsEditor.svelte';
	import type { OptionBody } from '../../../../../lib/components/OptionsEditor.svelte';
	import ProblemList from '../../../../../lib/components/ProblemList.svelte';
	import SubnetForm from '../../../../../lib/components/SubnetForm.svelte';
	import StatementsEditor from '../../../../../lib/components/StatementsEditor.svelte';
	import type { StatementBody } from '../../../../../lib/components/StatementsEditor.svelte';
	import AddToBatch from '../../../../../lib/components/AddToBatch.svelte';
	import { batch, type BatchOp } from '../../../../../lib/stores/batch';
	import { bodyOf, entityStep, rowStep, stepState } from '../../../../../lib/stepedit';
	import StepBanner from '../../../../../lib/components/StepBanner.svelte';
	import BatchOnly from '../../../../../lib/components/BatchOnly.svelte';
	import HistoryList from '../../../../../lib/components/HistoryList.svelte';
	import Tabs from '../../../../../lib/components/Tabs.svelte';
	import DataTable from '../../../../../lib/components/DataTable.svelte';
	import Pager from '../../../../../lib/components/Pager.svelte';
	import BlocksView from '../../../../../lib/components/BlocksView.svelte';
	import { readQuery, writeQuery } from '../../../../../lib/listquery';

	type Subnet = components['schemas']['Subnet'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Written = Subnet & components['schemas']['WriteResult'];
	type Pool = components['schemas']['Pool'];
	type Reservation = components['schemas']['Reservation'];
	type Block = components['schemas']['Block'];

	const id = $derived(page.params.id ?? '');
	const base = $derived(`/v1/subnets/${idPath(id)}`);
	let sub = $state<Subnet | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let result = $state<{ effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let gridRevision = $state<'draft' | 'deployed'>('draft');
	let selectedLease = $state<string | null>(null);
	let leaseReloads = $state(0);
	let confirming = $state(false);
	const tab = $derived(page.params.tab ?? 'general');
	let deleteProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/subnets/{id}', { params: { path: { id } } });
		loadProblem = problemOf(response, error);
		if (data) sub = data;
	}
	$effect(() => {
		void id;
		void load();
	});
	function reload() {
		result = null;
		reloads++;
		void load();
	}
	const noEtag: Problem = { status: 0, title: 'The draft ETag could not be read; reload the page' };

	function take(data: Written | undefined, response: Response, error: unknown): Problem | null {
		if (!data) return problemOf(response, error);
		sub = data;
		result = { effects: data.effects, warnings: data.warnings };
		return null;
	}
	async function apply(body: Record<string, unknown>) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.PATCH('/v1/subnets/{id}', { params: { path: { id }, header: { 'If-Match': etag } }, body: body as Subnet }));
		const p = take(r.data, r.response, r.error);
		if (!p) reloads++; // the form shows the stored values again
		return p;
	}
	async function remove() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await answered(api.DELETE('/v1/subnets/{id}', { params: { path: { id }, header: { 'If-Match': etag } } }));
		deleteProblem = problemOf(r.response, r.error);
		if (!deleteProblem) await goto('/network/subnets');
	}
	async function setOption(name: string, body: OptionBody) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.PUT('/v1/subnets/{id}/options/{name}', { params: { path: { id, name }, header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error);
	}
	async function deleteOption(name: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.DELETE('/v1/subnets/{id}/options/{name}', { params: { path: { id, name }, header: { 'If-Match': etag } } }));
		return take(r.data, r.response, r.error);
	}
	async function addStatement(body: StatementBody, replace?: string) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.POST('/v1/subnets/{id}/statements', { params: { path: { id }, header: { 'If-Match': etag } }, body: { ...body, ...(replace ? { replace } : {}) } }));
		return take(r.data, r.response, r.error);
	}
	async function deleteStatement(body: StatementBody) {
		const etag = await draftEtag();
		if (!etag) return noEtag;
		const r = await answered(api.DELETE('/v1/subnets/{id}/statements', { params: { path: { id }, header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error);
	}

	// Pools, reservations and blocks are read when their tab is shown.
	let pools = $state<Pool[]>([]);
	let poolTotal = $state(0);
	let reservations = $state<Reservation[]>([]);
	let reservationTotal = $state(0);
	let blocks = $state<Block[] | null>(null);
	let tabProblem = $state<Problem | null>(null);
	const q = $derived(readQuery(page.url, [], $mooring?.settings.page_size ?? 25));
	$effect(() => {
		const t = tab;
		const subnet = id;
		const { offset, limit } = q;
		tabProblem = null;
		if (t === 'pools') {
			void api.GET('/v1/pools', { params: { query: { subnet, limit, offset } } }).then(({ data, response, error }) => {
				tabProblem = problemOf(response, error);
				if (data) {
					pools = data.pools ?? [];
					poolTotal = data.page?.total ?? 0;
				}
			});
		} else if (t === 'reservations') {
			void api.GET('/v1/reservations', { params: { query: { subnet, limit, offset } } }).then(({ data, response, error }) => {
				tabProblem = problemOf(response, error);
				if (data) {
					reservations = data.reservations ?? [];
					reservationTotal = data.page?.total ?? 0;
				}
			});
		} else if (t === 'blocks') {
			void api.GET('/v1/subnets/{id}/blocks', { params: { path: { id: subnet } } }).then(({ data, response, error }) => {
				tabProblem = problemOf(response, error);
				if (data) blocks = data.blocks ?? [];
			});
		}
	});
	const goPage = (offset: number, limit: number) => goto(page.url.pathname + writeQuery({}, offset, limit, $mooring?.settings.page_size ?? 25), { reset: false });
	const tabItems = $derived(
		(['general', 'pools', 'map', 'options', 'statements', 'blocks', 'reservations', 'history'] as const).map((t) => ({
			label: t === 'map' ? 'Address map' : t[0].toUpperCase() + t.slice(1),
			href: `/network/subnets/${id}/${t}`,
			...(t === 'pools' ? { count: sub?.pools?.length ?? 0 } : t === 'options' ? { count: sub?.options?.length ?? 0 } : t === 'statements' ? { count: sub?.statements?.length ?? 0 } : {})
		}))
	);

	const st = $derived(stepState());
	const own = $derived(entityStep(st));
	const row = $derived(rowStep(st));
	const form = $derived(`/network/subnets/${idPath(id)}/general`);
	// A subnet created by a queued step (POST with this id) has no GET yet; the page edits it through further steps.
	const created = $derived.by(() => {
		const n = $batch.findIndex((o) => o.method === 'POST' && o.path === '/v1/subnets' && (o.body as { id?: unknown } | undefined)?.id === id);
		return n < 0 ? null : { n, body: $batch[n].body as Record<string, unknown> };
	});
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
	function optionOp(kind: 'set' | 'delete', name: string, body?: OptionBody): BatchOp {
		const path = `${base}/options/${encodeURIComponent(name)}`;
		return kind === 'set' ? { method: 'PUT', path, body: { ...body }, form: `/network/subnets/${idPath(id)}/options?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', body: StatementBody, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: `${base}/statements`, body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body, ...(kind === 'add' ? { form: `/network/subnets/${idPath(id)}/statements?edit=statement` } : {}) };
	}
</script>

<nav class="crumb"><a href="/network/subnets">Subnets</a> › <span>{sub?.network ?? (created?.body.network as string | undefined) ?? id}</span></nav>
<h1>{sub?.network ?? (created?.body.network as string | undefined) ?? id} <HandMark change={sub?.last_change} href={`/network/subnets/${idPath(id)}/history`} /></h1>
<Tabs label="Sections" items={tabItems} active={`/network/subnets/${id}/${tab}`} />
<ProblemList problem={tabProblem} />
{#if result && (result.warnings.length || result.effects.length)}
	<section class="answer" role="status">
		{#if result.warnings.length}
			<ul class="warn">
				{#each result.warnings as w}<li>{w.check} · <Subject id={w.id} text={w.subject} />: {w.message}</li>{/each}
			</ul>
		{/if}
		{#if result.effects.length}
			<ul class="effects">
				{#each result.effects as e}<li><Subject id={e.id} text={e.subject} /> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}
			</ul>
		{/if}
	</section>
{/if}
{#if tab === 'pools'}
	<DataTable
		columns={[{ key: 'key', label: 'Range', mono: true }, { key: 'failover', label: 'Failover' }]}
		rows={pools.map((p) => ({ id: p.id, key: p.key, failover: p.failover_peer_name ?? '' }))}
		rowHref={(r) => `/network/pools/${idPath(String(r.id))}/general`}
		empty="No pools in this subnet."
	/>
	{#if poolTotal > 0}<Pager total={poolTotal} offset={q.offset} limit={q.limit} onpage={(o) => goPage(o, q.limit)} onsize={(l) => goPage(0, l)} />{/if}
	<a class="button" href={`/network/pools/new?subnet=${idPath(id)}`}>+ Pool</a>
{:else if tab === 'map'}
	{#if sub}
		{#if sub.network && sub.network.includes('/')}<RangesPanel subnetId={id} network={sub.network} />{/if}
		<AddressGrid subnetId={id} bind:revision={gridRevision} onselectlease={(l) => (selectedLease = l)} onsynced={() => leaseReloads++} />
		<LeasesView subnetId={id} selected={selectedLease} reloads={leaseReloads} />
	{/if}
{:else if tab === 'blocks'}
	<BlocksView blocks={blocks ?? []} />
{:else if tab === 'reservations'}
	<DataTable
		columns={[{ key: 'name', label: 'Name' }, { key: 'mac', label: 'MAC', mono: true }, { key: 'fixed', label: 'Fixed addresses', mono: true }]}
		rows={reservations.map((r) => ({ id: r.id, name: r.name, mac: r.mac ?? '', fixed: (r.fixed_addresses ?? []).join(', ') }))}
		rowHref={(r) => `/network/reservations/${idPath(String(r.id))}/general`}
		empty="No reservations in this subnet."
	/>
	{#if reservationTotal > 0}<Pager total={reservationTotal} offset={q.offset} limit={q.limit} onpage={(o) => goPage(o, q.limit)} onsize={(l) => goPage(0, l)} />{/if}
	<a class="button" href={`/network/reservations/new?parent=${idPath(id)}`}>+ Reservation</a>
{:else if tab === 'history'}
	{#key id}<HistoryList entity={id} />{/key}
{:else if tab === 'options' && sub}
	{#key reloads}
		<StepBanner {st} />
		<OptionsEditor scope="subnet" options={sub.options ?? []} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
	{/key}
{:else if tab === 'statements' && sub}
	{#key reloads}
		<StepBanner {st} />
		<StatementsEditor scope="subnet" statements={sub.statements ?? []} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
	{/key}
{/if}
<!-- The details stay mounted (only hidden) so unsaved edits survive a look at another tab. -->
<div hidden={tab !== 'general'}>
{#if !row}<StepBanner {st} />{/if}
<!-- A step on a subnet that exists only in the batch: the GET is a 404, the form is filled from the queued body. -->
<ProblemList problem={(st.kind === 'edit' || created) && loadProblem?.status === 404 ? null : loadProblem} />
{#if st.kind === 'edit' && loadProblem?.status === 404}<BatchOnly />{/if}
{#if !sub && !own && !row && loadProblem?.status === 404 && created}
	<p class="muted" role="status">This subnet exists only in the batch (step {created.n + 1}); steps queued here apply after it</p>
	<SubnetForm initial={{ network: String(created.body.network ?? ''), parent: typeof created.body.parent === 'string' ? created.body.parent : 'global' }} batchOnly onapply={apply} onqueue={patchOp} />
	<section>
		<h2>Pools</h2>
		<a class="button" href={`/network/pools/new?subnet=${idPath(id)}`}>+ Pool</a>
	</section>
{/if}
{#if sub}
	{#if sub.netmask}<p class="muted">Netmask <code>{sub.netmask}</code></p>{/if}
	{#if sub.usage}<p class="muted">{sub.usage.leased} leased · {sub.usage.reserved} reserved · {sub.usage.pool} in pools · {sub.usage.size} addresses</p>{/if}
	{#key reloads}
		{#if !row}
		<SubnetForm step={own} initial={sub} onapply={apply} onqueue={patchOp} onreload={reload}>
			<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
			<button type="button" class="danger" onclick={() => (confirming = true)}>Delete…</button>
		</SubnetForm>
		{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
		{/if}
	{/key}
	<section class="other">
		<h2>Other</h2>
		<p class="muted">Not edited by Mooring</p>
		<ul class="rows muted">
			{#each sub.other ?? [] as o}
				<li><code>{o.kind}</code> <code class="mono">{o.text}</code></li>
			{/each}
		</ul>
	</section>
{/if}
{#if confirming}
	<Confirm message={`Delete subnet ${sub?.network ?? id}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}
</div>

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb, .muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
	.danger { color: var(--error); }
</style>
