<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { api, problemOf } from '../../../lib/api/client';
	import type { components } from '../../../lib/api/schema';
	import { onLogLine, onOpen } from '../../../lib/stores/drift';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import NewRows from '../../../lib/components/NewRows.svelte';
	import Pager from '../../../lib/components/Pager.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { pagedList } from '../../../lib/paged.svelte';

	type LogLine = components['schemas']['LogLine'];
	const list = pagedList<LogLine>({
		names: () => [],
		load: async (q) => {
			const { data, response, error } = await api.GET('/v1/log', { params: { query: { ...(q.offset && { offset: q.offset }), limit: q.limit } } });
			if (!data) return { rows: [], total: 0, problem: problemOf(response, error) };
			return { rows: data.lines, total: data.page.total, problem: null };
		},
		live: { id: (l) => String(l.seq), newer: (a, b) => b.seq - a.seq, max: 1000 }
	});

	let paused = $state(false);
	let held = $state<LogLine[]>([]);
	/** the stream was reopened while paused */
	let missed = false;

	const resume = () => {
		paused = false;
		held.forEach(list.arrived);
		held = [];
		if (missed) list.resync();
		missed = false;
	};
	// Another page or page size is read whole: the pause ends with it.
	const shown = $derived(`${list.query.offset}:${list.query.limit}`);
	$effect(() => {
		void shown;
		untrack(() => {
			paused = false;
			held = [];
			missed = false;
		});
	});
	onMount(() => {
		const offLine = onLogLine((l) => {
			if (paused) held = [...held.filter((h) => h.seq !== l.seq), l];
			else list.arrived(l);
		});
		const offOpen = onOpen(() => {
			if (paused) missed = true;
			// a later page only counts, and the missed lines come through onLogLine: asking the total too would count them twice
			else if (list.query.offset === 0) list.resync();
		});
		return () => {
			offLine();
			offOpen();
		};
	});
</script>

<h1>Live log</h1>
<ProblemList problem={list.problem} />
{#if list.query.offset === 0}
	<p>
		<button onclick={() => (paused ? resume() : (paused = true))}>{paused ? 'Resume' : 'Pause'}</button>
		{#if paused}<span>paused, {held.length} new lines</span>{/if}
	</p>
{/if}
<NewRows count={list.fresh} onshow={() => list.page(0)} />
<table>
	<thead><tr><th>Time</th><th>Line</th></tr></thead>
	<tbody>
		{#each list.rows as l (l.seq)}
			<tr><td>{fmtTime(l.time, $mooring)}</td><td class="mono">{l.line}</td></tr>
		{/each}
	</tbody>
</table>
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />

<style>
	.mono { font-family: ui-monospace, monospace; white-space: pre-wrap; }
</style>
