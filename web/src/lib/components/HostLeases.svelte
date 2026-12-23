<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import { subnetParam } from '../fromsubnet';
	import { readQuery, writeQuery } from '../listquery';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import DataTable from './DataTable.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	let { hostId }: { hostId: string } = $props();
	type Lease = components['schemas']['Lease'];
	let rows = $state<Lease[]>([]);
	let total = $state(0);
	let problem = $state<Problem | null>(null);
	let read = $state(false);
	const q = $derived(readQuery(page.url, [], $mooring?.settings.page_size ?? 25));
	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		const { offset, limit } = q;
		const host = hostId;
		const mine = ++seq;
		void answered(api.GET('/v1/leases', { params: { query: { host, limit, offset } } }), noRead).then(({ data, response, error }) => {
			if (mine !== seq) return;
			problem = problemOf(response, error);
			read = true;
			if (data) {
				rows = data.leases;
				total = data.page.total;
			}
		});
	});
	const goPage = (offset: number, limit: number) => goto(page.url.pathname + writeQuery({ from: subnetParam(page.url, 'from') ?? '' }, offset, limit, $mooring?.settings.page_size ?? 25), { reset: false });
	const when = (v: unknown) => (typeof v === 'string' && v ? fmtTime(v, $mooring) : '');
</script>

<ProblemList {problem} />
<DataTable
	columns={[{ key: 'address', label: 'Address', mono: true }, { key: 'starts', label: 'Starts' }, { key: 'ends', label: 'Ends' }, { key: 'client', label: 'Client' }]}
	rows={rows.map((l) => ({ address: l.address, starts: when(l.starts), ends: when(l.ends), client: l.client_hostname || l.hardware || l.client_key }))}
	empty={problem ? 'Could not be read.' : read ? 'No leases for this reservation.' : 'Loading…'}
/>
{#if total > 0}<Pager {total} offset={q.offset} limit={q.limit} onpage={(o) => goPage(o, q.limit)} onsize={(l) => goPage(0, l)} />{/if}
