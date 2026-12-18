<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [{ key: 'name', label: 'Name' }, { key: 'algorithm', label: 'Algorithm', mono: true }];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/keys', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			// The secret is masked by the API and never listed.
			rows: (data?.keys ?? []).map((k) => ({ id: k.id, name: k.name, algorithm: k.algorithm }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/keys/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Keys" noun="keys" {fields} {columns} {load} exportPath="keys" exportConf {rowHref} newHref="/config/keys/new" newLabel="New key" />
