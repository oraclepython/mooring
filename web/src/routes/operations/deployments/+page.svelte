<script lang="ts">
	import { page } from '$app/state';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { api, problemOf } from '../../../lib/api/client';
	import CleanUp from '../../../lib/components/CleanUp.svelte';
	import ListPage from '../../../lib/components/ListPage.svelte';
	import PreservedList from '../../../lib/components/PreservedList.svelte';
	import { readQuery, writeQuery } from '../../../lib/listquery';

	// a restore of a preserved copy adds a deployment, a clean-up removes some
	let changes = $state(0);

	const fields = [{ name: 'q', label: 'Id, status, revision or backup', kind: 'text' as const }];
	// the list as shown, for the way back from a deployment
	const from = $derived.by(() => {
		const size = $mooring?.settings.page_size ?? 25;
		const q = readQuery(page.url, fields.map((f) => f.name), size);
		return writeQuery(q.filters, q.offset, q.limit, size).slice(1);
	});
	const rowHref = (r: Record<string, unknown>) => `/operations/deployments/${r.id}/details` + (from ? `?from=${encodeURIComponent(from)}` : '');
	const columns = [
		{ key: 'started', label: 'Started' },
		{ key: 'status', label: 'Status' },
		{ key: 'revision', label: 'Revision', mono: true },
		{ key: 'backup', label: 'Backup', mono: true },
		{ key: 'id', label: 'Id', mono: true }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		void changes; // read before the await, so ListPage reads again when it changes
		const { data, response, error } = await api.GET('/v1/deployments', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page?.total ?? 0,
			rows: (data?.deployments ?? []).map((d) => ({ id: d.id, started: d.started, status: d.status + (d.record_only ? ' (record only)' : ''), revision: d.revision_id, backup: d.backup ?? '' }))
		};
	}
</script>

{#snippet intro()}
	<PreservedList onrestored={() => changes++} />
	<CleanUp oncleaned={() => changes++} />
{/snippet}

<ListPage title="Deployments" noun="deployments" {fields} {columns} {load} {intro} {rowHref} format={(k, v) => (k === 'started' ? fmtTime(String(v), $mooring) : String(v))} />
