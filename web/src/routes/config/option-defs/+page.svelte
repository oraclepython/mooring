<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Key', kind: 'text' as const }];
	const columns = [{ key: 'key', label: 'Key', mono: true }, { key: 'code', label: 'Code' }, { key: 'format', label: 'Format', mono: true }];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/option-definitions', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.option_definitions ?? []).map((d) => ({ id: d.id, key: d.key, code: d.code, format: d.format }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/option-defs/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Option definitions" noun="option definitions" {fields} {columns} {load} exportPath="option-definitions" {rowHref} newHref="/config/option-defs/new" newLabel="New option definition">
	{#snippet intro()}<p><a href="/config/option-spaces">Option spaces</a></p>{/snippet}
</ListPage>
