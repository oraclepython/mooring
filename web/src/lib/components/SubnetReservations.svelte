<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import { fromQuery } from '../fromsubnet';
	import { readQuery, writeQuery } from '../listquery';
	import { mooring } from '../stores/mooring';
	import DataTable from './DataTable.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	let { subnetId }: { subnetId: string } = $props();
	type Row = components['schemas']['Reservation'];
	let rows = $state<Row[]>([]);
	let total = $state(0);
	let problem = $state<Problem | null>(null);
	let read = $state(false);
	const q = $derived(readQuery(page.url, [], $mooring?.settings.page_size ?? 25));
	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		const { offset, limit } = q;
		const subnet = subnetId;
		const mine = ++seq;
		void answered(api.GET('/v1/reservations', { params: { query: { subnet, limit, offset } } }), noRead).then(({ data, response, error }) => {
			if (mine !== seq) return;
			problem = problemOf(response, error);
			read = true;
			if (data) {
				rows = data.reservations ?? [];
				total = data.page?.total ?? 0;
			}
		});
	});
	const goPage = (offset: number, limit: number) => goto(page.url.pathname + writeQuery({}, offset, limit, $mooring?.settings.page_size ?? 25), { reset: false });
</script>

<ProblemList {problem} />
<DataTable
	columns={[{ key: 'name', label: 'Name' }, { key: 'mac', label: 'MAC', mono: true }, { key: 'fixed', label: 'Fixed addresses', mono: true }]}
	rows={rows.map((r) => ({ id: r.id, name: r.name, mac: r.mac ?? '', fixed: (r.fixed_addresses ?? []).join(', ') }))}
	rowHref={(r) => `/network/reservations/${idPath(String(r.id))}/general${fromQuery(subnetId)}`}
	empty={problem ? 'Could not be read.' : read ? 'No reservations in this subnet.' : 'Loading…'}
/>
{#if total > 0}<Pager {total} offset={q.offset} limit={q.limit} onpage={(o) => goPage(o, q.limit)} onsize={(l) => goPage(0, l)} />{/if}
<a class="button" href={`/network/reservations/new?parent=${idPath(subnetId)}`}>+ Reservation</a>
