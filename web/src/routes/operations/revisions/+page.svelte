<script lang="ts">
	import { api, problemOf } from '../../../lib/api/client';
	import ListPage from '../../../lib/components/ListPage.svelte';
	import type { ListQuery } from '../../../lib/listquery';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';

	const fields = [{ name: 'q', label: 'Id, cause or summary', kind: 'text' as const }];
	const columns = [
		{ key: 'id', label: 'Id', mono: true },
		{ key: 'cause', label: 'Cause' },
		{ key: 'summary', label: 'Summary' },
		{ key: 'created', label: 'Created' }
	];
	async function load(q: ListQuery) {
		const { data, response, error } = await api.GET('/v1/revisions', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.revisions ?? []).map((r) => ({ id: (r.id ?? '').slice(0, 8), cause: r.cause, summary: r.summary, created: r.created_at ?? '' }))
		};
	}
	const format = (k: string, v: unknown) => (k === 'created' && v ? fmtTime(String(v), $mooring) : String(v ?? ''));
</script>

<ListPage title="Revisions" noun="revisions" {fields} {columns} {load} {format} />
