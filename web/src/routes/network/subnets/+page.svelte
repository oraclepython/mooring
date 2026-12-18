<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Network', kind: 'text' as const }];
	const columns = [
		{ key: 'network', label: 'Network', mono: true },
		{ key: 'netmask', label: 'Netmask', mono: true },
		{ key: 'pools', label: 'Pools' },
		{ key: 'parent', label: 'Parent' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/subnets', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.subnets ?? []).map((s) => ({ id: s.id, network: s.network, netmask: s.netmask ?? '', pools: s.pools ? s.pools.length : '', parent: s.parent ?? '' }))
		};
	}
</script>

<ListPage title="Subnets" noun="subnets" {fields} {columns} {load} exportPath="subnets" exportConf rowHref={(r) => `/network/subnets/${idPath(String(r.id))}/general`} newHref="/network/subnets/new" newLabel="+ Subnet" />
