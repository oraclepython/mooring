<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';
	import { subnetOptions } from '../../../lib/subnetoptions';

	let subnets = $state<{ value: string; label: string }[]>([]);
	$effect(() => {
		void subnetOptions().then((o) => (subnets = o));
	});
	const fields = $derived([
		{ name: 'q', label: 'Name, MAC or address', kind: 'text' as const },
		{ name: 'subnet', label: 'Subnet', kind: 'select' as const, options: subnets },
		{ name: 'origin', label: 'Origin', kind: 'select' as const, options: [{ value: 'hand', label: 'Set by hand' }, { value: 'mooring', label: 'Through Mooring' }] },
		{ name: 'lifecycle', label: 'Lifecycle', kind: 'select' as const, options: [{ value: 'active', label: 'Active' }, { value: 'stale', label: 'Stale' }, { value: 'not_tracked', label: 'Not tracked' }, { value: 'never_seen', label: 'Never seen' }] }
	]);
	const columns = [
		{ key: 'name', label: 'Name' },
		{ key: 'mac', label: 'MAC', mono: true },
		{ key: 'fixed', label: 'Fixed addresses', mono: true },
		{ key: 'subnet', label: 'Subnet', mono: true },
		{ key: 'origin', label: 'Origin' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/reservations', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.reservations ?? []).map((r) => ({ id: r.id, name: r.name, mac: r.mac ?? '', fixed: (r.fixed_addresses ?? []).join(', '), subnet: (r.subnet_label ?? '').replace('_', '/'), origin: r.last_change?.cause === 'reconcile' ? 'set by hand' : '' }))
		};
	}
</script>

<ListPage title="Reservations" noun="reservations" {fields} {columns} {load} exportPath="reservations" exportConf rowHref={(r) => `/network/reservations/${idPath(String(r.id))}/general`} newHref="/network/reservations/new" newLabel="+ Reservation" />
