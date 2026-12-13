<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import { idPath } from '../../../lib/api/paths';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Name', kind: 'text' as const }];
	const columns = [
		{ key: 'name', label: 'Name' },
		{ key: 'code_width', label: 'Code width' },
		{ key: 'length_width', label: 'Length width' },
		{ key: 'hash_size', label: 'Hash size' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/option-spaces', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.option_spaces ?? []).map((s) => ({ id: s.id, name: s.name, code_width: s.code_width, length_width: s.length_width, hash_size: s.hash_size }))
		};
	}
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/option-spaces/${idPath(String(r.id))}/general` : null);
</script>

<ListPage title="Option spaces" noun="option spaces" {fields} {columns} {load} {rowHref} newHref="/config/option-spaces/new" newLabel="New option space">
	{#snippet intro()}<p><a href="/config/option-defs">Option definitions</a></p>{/snippet}
</ListPage>
