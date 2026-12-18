<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [
		{ key: 'name', label: 'Name' },
		{ key: 'keyword', label: 'Keyword' },
		{ key: 'subclasses', label: 'Subclasses' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/classes', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.classes ?? []).map((c) => ({ id: c.id, name: c.name, keyword: c.keyword ?? 'class', subclasses: c.subclasses ? c.subclasses.length : 0 }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/classes/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Classes" noun="classes" {fields} {columns} {load} exportPath="classes" exportConf {rowHref} newHref="/config/classes/new" newLabel="New class" />
