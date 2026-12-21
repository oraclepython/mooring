<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { idPath } from '../../../../lib/api/paths';
	import type { components } from '../../../../lib/api/schema';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import ReservationForm from '../../../../lib/components/ReservationForm.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import { bodyOf, entityStep, stepState } from '../../../../lib/stepedit';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';

	type Reservation = components['schemas']['Reservation'];
	const st = stepState();
	const own = entityStep(st);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await answered(api.POST('/v1/ids', { body: { kind: 'host' } }), noRead);
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new reservation' };
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await answered(api.POST('/v1/reservations', { params: { header: { 'If-Match': etag } }, body: body as Reservation }));
		if (!data?.id) return problemOf(response, error);
		await goto(`/network/reservations/${idPath(data.id)}/general`);
		return null;
	}

	// A clicked grid cell opens the form with its IP filled in and the subnet as parent (not when a queued step is being edited).
	const address = own ? null : page.url.searchParams.get('address');
	const parent = own ? null : page.url.searchParams.get('parent');
	const leaseId = own ? null : page.url.searchParams.get('lease');
	const addrPrefill = address ? { fixed_addresses: [address], ...(parent ? { parent } : {}) } : null;

	// Reserve device: the lease and the free reservation-range addresses of its subnet.
	type Lease = components['schemas']['Lease'];
	let lease = $state<Lease | null>(null);
	let freeAddrs = $state<string[] | null>(null);
	let chosen = $state('');
	let carried = $state<{ name: string; mac: string } | null>(null);
	let loadError = $state('');
	$effect(() => {
		if (!leaseId) return;
		if (!parent || !/^subnet=[0-9a-f-]+$/.test(parent) || !/^lease=[0-9a-f-]+$/.test(leaseId)) {
			loadError = 'missing or malformed link';
			return;
		}
		const why = (r: { response: Response; error?: unknown }) => {
			const p = problemOf(r.response, r.error);
			return p?.detail || p?.title || `status ${r.response.status}`;
		};
		void Promise.all([
			api.GET('/v1/leases/{id}', { params: { path: { id: leaseId } } }),
			api.GET('/v1/subnets/{id}/grid', { params: { path: { id: parent } } })
		]).then(([l, g]) => {
			if (!l.data || !g.data) {
				loadError = why(l.data ? g : l);
				return;
			}
			const range = g.data.ranges.reservation;
			freeAddrs = g.data.cells
				.filter((c) => c.flags.includes('clickable') && (range ? c.state === 'unassigned' && c.flags.includes('reservation-range') : true))
				.map((c) => c.address);
			chosen = freeAddrs[0] ?? '';
			lease = l.data;
		}).catch((e: unknown) => {
			loadError = e instanceof Error ? e.message : String(e);
		});
	});
	// Changing the address re-seeds the form (keyed on it); the name and MAC typed so far are carried over.
	function pick(a: string) {
		const v = (i: string) => (document.getElementById(i) as HTMLInputElement | null)?.value ?? '';
		carried = { name: v('r-name'), mac: v('r-mac') };
		chosen = a;
	}
	const leasePrefill = $derived.by(() => {
		if (!lease) return null;
		const hardware = lease.hardware ?? '';
		const [type, addr] = hardware.split(' ');
		const hw = hardware.startsWith('ethernet ') ? { mac: carried?.mac || addr } : type && addr ? { hardware: { type, address: addr } } : {};
		const name = carried ? carried.name : lease.client_hostname;
		return { ...(name ? { name } : {}), ...hw, ...(parent ? { parent } : {}), fixed_addresses: chosen ? [chosen] : [] };
	});
	const prefill = $derived(leaseId ? leasePrefill : addrPrefill);
	let outside = $state(false);
	$effect(() => {
		if (!address || !parent || !/^subnet=[0-9a-f-]+$/.test(parent)) return;
		void api.GET('/v1/subnets/{id}/grid', { params: { path: { id: parent } } }).then(({ data }) => {
			outside = !!data?.cells.find((c) => c.address === address)?.flags.includes('static-range');
		});
	});
	const form = '/network/reservations/new';
	const op = (body: Record<string, unknown>): BatchOp => ({ form, method: 'POST', path: '/v1/reservations', body: { ...body, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`/network/reservations/${idPath(id)}/general`);
	};
</script>

<nav class="crumb"><a href="/network/reservations">Reservations</a> › <span>New</span></nav>
<h1>New reservation</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
{#if outside}<p class="warn" role="status">outside the reservation range</p>{/if}
{#if leaseId}
	{#if loadError}
		<p class="warn" role="alert">Could not load the lease or the subnet's addresses: {loadError}</p>
	{:else if !lease || !freeAddrs}
		<p class="muted">Loading the lease…</p>
	{:else}
		<p>From lease <span class="mono">{lease.address}</span>{#if lease.hardware} · MAC <span class="mono">{lease.hardware}</span>{/if}{#if lease.uid} · uid <span class="mono">{lease.uid}</span>{/if}</p>
		{#if freeAddrs.length}
			<p>
				<label for="lease-addr">Address from the reservation range</label>
				<select id="lease-addr" class="mono" value={chosen} onchange={(e) => pick(e.currentTarget.value)}>
					{#each freeAddrs as a (a)}<option value={a}>{a}</option>{/each}
				</select>
			</p>
		{:else}
			<p class="warn" role="status">No free address in the reservation range</p>
		{/if}
		{#key chosen}
			<ReservationForm initial={null} step={own} {prefill} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id} />
		{/key}
	{/if}
{:else}
	<ReservationForm initial={null} step={own} {prefill} applyLabel="Create in draft" onapply={create} onqueue={op} onadded={added} disabled={!id} />
{/if}

<style>
	.mono { font-family: ui-monospace, monospace; }
	.muted { color: var(--muted); }
	.crumb { color: var(--muted); }
	.warn { color: var(--warn-text); background: var(--warn-bg); padding: 0.25rem 0.5rem; }
</style>
