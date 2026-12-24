<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { api, problemOf } from '../../../lib/api/client';
	import ListPage from '../../../lib/components/ListPage.svelte';

	const fields = [{ name: 'q', label: 'Id, status, revision or backup', kind: 'text' as const }];
	const columns = [
		{ key: 'started', label: 'Started' },
		{ key: 'status', label: 'Status' },
		{ key: 'revision', label: 'Revision', mono: true },
		{ key: 'backup', label: 'Backup', mono: true },
		{ key: 'id', label: 'Id', mono: true }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		const { data, response, error } = await api.GET('/v1/deployments', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.deployments ?? []).map((d) => ({ id: d.id, started: d.started, status: d.status + (d.record_only ? ' (record only)' : ''), revision: d.revision_id, backup: d.backup ?? '' }))
		};
	}
</script>

<ListPage title="Deployments" noun="deployments" {fields} {columns} {load} rowHref={(r) => `/operations/deployments/${r.id}`} format={(k, v) => (k === 'started' ? fmtTime(String(v), $mooring) : String(v))} />
