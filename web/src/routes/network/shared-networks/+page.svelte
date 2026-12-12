<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [
		{ key: 'name', label: 'Name' },
		{ key: 'subnets', label: 'Subnets' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/shared-networks', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.shared_networks ?? []).map((s) => ({ id: s.id, name: s.name, subnets: s.subnets ? s.subnets.length : '' }))
		};
	}
</script>

<ListPage title="Shared networks" noun="shared networks" {fields} {columns} {load} />
