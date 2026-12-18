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
		{ name: 'q', label: 'Range', kind: 'text' as const },
		{ name: 'subnet', label: 'Subnet', kind: 'select' as const, options: subnets }
	]);
	const columns = [
		{ key: 'ranges', label: 'Range(s)', mono: true },
		{ key: 'subnet', label: 'Subnet', mono: true },
		{ key: 'peer', label: 'Failover peer' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/pools', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.pools ?? []).map((p) => ({
				id: p.id,
				ranges: (p.ranges ?? []).map((r) => `${r.low} – ${r.high ?? r.low}`).join(', '),
				subnet: (p.subnet_label ?? '').replace('_', '/'),
				peer: p.failover_peer_name ?? ''
			}))
		};
	}
</script>

<ListPage title="Pools" noun="pools" {fields} {columns} {load} exportPath="pools" exportConf rowHref={(r) => `/network/pools/${idPath(String(r.id))}/general`} newHref="/network/pools/new" newLabel="+ Pool" />
