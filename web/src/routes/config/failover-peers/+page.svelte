<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [{ key: 'name', label: 'Name' }];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/failover-peers', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.failover_peers ?? []).map((p) => ({ id: p.id, name: p.name }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/failover-peers/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Failover peers" noun="failover peers" {fields} {columns} {load} exportPath="failover-peers" exportConf {rowHref} newHref="/config/failover-peers/new" newLabel="New failover peer" />
