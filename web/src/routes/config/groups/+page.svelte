<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [
		{ key: 'name', label: 'Name' },
		{ key: 'parent', label: 'Parent', mono: true },
		{ key: 'members', label: 'Members' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/groups', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.groups ?? []).map((g) => ({ id: g.id, name: g.name || '(anonymous)', parent: g.parent ?? '', members: g.members ? g.members.length : 0 }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/groups/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Groups" noun="groups" {fields} {columns} {load} exportPath="groups" exportConf {rowHref} newHref="/config/groups/new" newLabel="New group" />
