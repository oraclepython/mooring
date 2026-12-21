<script lang="ts">
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import DataTable from './DataTable.svelte';
	import ProblemList from './ProblemList.svelte';

	let { hostId }: { hostId: string } = $props();
	type DnsFinding = components['schemas']['DnsFinding'];
	let rows = $state<DnsFinding[]>([]);
	let total = $state(0);
	let next = $state('');
	let problem = $state<Problem | null>(null);
	let read = $state(false);
	let reading = $state(false);
	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		const host = hostId;
		const mine = ++seq;
		reading = true;
		void answered(api.GET('/v1/dns/findings', { params: { query: { host, open: 'false', limit: 25 } } }), noRead).then(({ data, response, error }) => {
			if (mine !== seq) return;
			reading = false;
			problem = problemOf(response, error);
			read = true;
			if (data) {
				rows = data.items;
				total = data.page.total;
				next = data.next;
			}
		});
	});
	async function more() {
		const mine = ++seq;
		reading = true;
		const { data, response, error } = await answered(api.GET('/v1/dns/findings', { params: { query: { host: hostId, open: 'false', limit: 25, before: next } } }), noRead);
		if (mine !== seq) return;
		reading = false;
		problem = problemOf(response, error);
		if (data) {
			rows = [...rows, ...data.items];
			next = data.next;
		}
	}
	const when = (v: unknown) => (typeof v === 'string' && v ? fmtTime(v, $mooring) : '');
</script>

<ProblemList {problem} />
{#if read && !(problem && rows.length === 0 && total === 0)}<p class="muted">{total} findings</p>{/if}
<DataTable
	columns={[{ key: 'name', label: 'Name', mono: true }, { key: 'type', label: 'Type' }, { key: 'value', label: 'Value', mono: true }, { key: 'kind', label: 'Kind' }, { key: 'since', label: 'Since' }, { key: 'resolved', label: 'Resolved' }]}
	rows={rows.map((f) => ({ name: f.name, type: f.type, value: f.value, kind: f.kind, since: when(f.first_seen), resolved: when(f.resolved_at) }))}
	empty={problem ? 'Could not be read.' : read ? 'No DNS findings for this reservation.' : 'Loading…'}
/>
{#if next}<button type="button" disabled={reading} onclick={() => void more()}>More</button>{/if}

<style>
	.muted { color: var(--muted); }
</style>
