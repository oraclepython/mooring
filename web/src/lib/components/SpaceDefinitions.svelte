<script lang="ts">
	import { api, problemOf, type Problem } from '../api/client';
	import { idPath } from '../api/paths';
	import DataTable from './DataTable.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	let { spaceId }: { spaceId: string } = $props();
	const columns = [{ key: 'key', label: 'Key', mono: true }, { key: 'code', label: 'Code' }, { key: 'format', label: 'Format', mono: true }];
	let rows = $state<Record<string, unknown>[]>([]);
	let total = $state(0);
	let offset = $state(0);
	let limit = $state(50);
	let problem = $state<Problem | null>(null);

	// Only the answer to the latest request is shown.
	let seq = 0;
	$effect(() => {
		const id = spaceId;
		const o = offset;
		const l = limit;
		if (!id) return;
		const mine = ++seq;
		void (async () => {
			const { data, response, error } = await api.GET('/v1/option-definitions', { params: { query: { space: id, limit: l, offset: o } } });
			if (mine !== seq) return;
			problem = problemOf(response, error);
			if (data) {
				rows = (data.option_definitions ?? []).map((d) => ({ id: d.id, key: d.key, code: d.code, format: d.format }));
				total = data.page?.total ?? rows.length;
			}
		})();
	});
	const rowHref = (r: Record<string, unknown>) => (r.id ? `/config/option-defs/${idPath(String(r.id))}/general` : null);
</script>

<p><a class="button" href="/config/option-defs/new">New definition</a></p>
<ProblemList {problem} />
<DataTable {columns} {rows} {rowHref} empty="No definitions in this space." />
<Pager {total} {offset} {limit} onpage={(o) => (offset = o)} onsize={(s) => { limit = s; offset = 0; }} />
