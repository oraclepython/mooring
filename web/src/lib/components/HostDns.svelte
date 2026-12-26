<script lang="ts">
	import { untrack } from 'svelte';
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import DataTable from './DataTable.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	let { hostId }: { hostId: string } = $props();
	type DnsFinding = components['schemas']['DnsFinding'];
	let rows = $state<DnsFinding[]>([]);
	let total = $state(0);
	let problem = $state<Problem | null>(null);
	let read = $state(false);
	// The window is not kept in the address: this list is inside another page.
	let offset = $state(0);
	let chosen = $state<number | null>(null);
	const pageSize = $derived($mooring?.settings.page_size ?? 25);
	const limit = $derived(chosen ?? pageSize);
	$effect.pre(() => {
		void hostId;
		untrack(() => {
			offset = 0;
			chosen = null;
			rows = [];
			total = 0;
			read = false;
		});
	});
	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		const query = { host: hostId, open: 'false' as const, limit, offset };
		const mine = ++seq;
		void answered(api.GET('/v1/dns/findings', { params: { query } }), noRead).then(({ data, response, error }) => {
			if (mine !== seq) return;
			problem = problemOf(response, error);
			read = true;
			if (!data) return;
			const all = data.page?.total ?? data.items.length;
			if (all > 0 && query.offset >= all) {
				offset = Math.floor((all - 1) / query.limit) * query.limit;
				return;
			}
			rows = data.items;
			total = all;
		});
	});
	const when = (v: unknown) => (typeof v === 'string' && v ? fmtTime(v, $mooring) : '');
</script>

<ProblemList {problem} />
<DataTable
	columns={[{ key: 'name', label: 'Name', mono: true }, { key: 'type', label: 'Type' }, { key: 'value', label: 'Value', mono: true }, { key: 'kind', label: 'Kind' }, { key: 'since', label: 'Since' }, { key: 'resolved', label: 'Resolved' }]}
	rows={rows.map((f) => ({ name: f.name, type: f.type, value: f.value, kind: f.kind, since: when(f.first_seen), resolved: when(f.resolved_at) }))}
	empty={problem ? 'Could not be read.' : read ? 'No DNS findings for this reservation.' : 'Loading…'}
/>
{#if total > 0}<Pager {total} {offset} {limit} onpage={(o) => (offset = o)} onsize={(s) => { chosen = s; offset = 0; }} />{/if}
