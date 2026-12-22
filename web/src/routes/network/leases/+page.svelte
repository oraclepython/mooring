<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { api, problemOf } from '../../../lib/api/client';
	import ListPage from '../../../lib/components/ListPage.svelte';
	import { subnetOptions } from '../../../lib/subnetoptions';

	let subnets = $state<{ value: string; label: string }[]>([]);
	$effect(() => {
		void subnetOptions().then((o) => (subnets = o));
	});
	const states = [
		{ value: 'active', label: 'Active' },
		{ value: 'expired', label: 'Expired' }
	];
	const fields = $derived([
		{ name: 'q', label: 'Address, MAC or client name', kind: 'text' as const },
		{ name: 'subnet', label: 'Subnet', kind: 'select' as const, options: subnets },
		{ name: 'state', label: 'State', kind: 'select' as const, options: states }
	]);
	const columns = [
		{ key: 'address', label: 'Address', mono: true },
		{ key: 'mac', label: 'MAC', mono: true },
		{ key: 'name', label: 'Client name' },
		{ key: 'ends', label: 'Ends' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/leases', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } as { state?: 'active' | 'expired' } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.leases ?? []).map((l) => ({ id: l.id, address: l.address, mac: l.hardware ?? '', name: l.client_hostname ?? '', ends: l.ends ?? '' }))
		};
	}
</script>

<ListPage title="Leases" noun="leases" {fields} {columns} {load} exportPath="leases" format={(k, v) => (k === 'ends' ? (v ? fmtTime(String(v), $mooring) : 'never') : v == null ? '' : String(v))} />
