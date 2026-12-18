<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [{ key: 'name', label: 'Name' }, { key: 'primary', label: 'Primary', mono: true }, { key: 'key_name', label: 'Key' }];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/zones', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.zones ?? []).map((z) => ({ id: z.id, name: z.name, primary: (z.primary ?? []).join(', '), key_name: z.key_name ?? '' }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/zones/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Zones" noun="zones" {fields} {columns} {load} exportPath="zones" exportConf {rowHref} newHref="/config/zones/new" newLabel="New zone" />
