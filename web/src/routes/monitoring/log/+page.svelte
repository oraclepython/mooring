<script lang="ts">
	import { onMount } from 'svelte';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import type { components } from '../../../lib/api/schema';
	import { onLogLine } from '../../../lib/stores/drift';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import ProblemList from '../../../lib/components/ProblemList.svelte';

	type LogLine = components['schemas']['LogLine'];
	let lines = $state<LogLine[]>([]);
	let next = $state<number | undefined>();
	let first = $state(true);
	let paused = $state(false);
	let held = $state<LogLine[]>([]);
	let problem = $state<Problem | null>(null);

	async function load(before?: number) {
		problem = null;
		try {
			const { data, response, error } = await api.GET('/v1/log', {
				params: { query: { limit: $mooring?.settings.page_size ?? 25, ...(before === undefined ? {} : { before }) } }
			});
			if (!data) {
				problem = problemOf(response, error);
				return;
			}
			lines = data.lines;
			next = data.page.next;
			first = before === undefined;
			held = [];
		} catch {
			problem = { status: 0, title: 'No answer from the API' };
		}
	}
	const prepend = (ls: LogLine[]) => {
		const seen = new Set(lines.map((l) => l.seq));
		const fresh = ls.filter((l) => !seen.has(l.seq));
		lines = [...fresh.reverse(), ...lines];
	};
	const resume = () => {
		paused = false;
		prepend(held);
		held = [];
	};
	onMount(() => {
		void load();
		return onLogLine((l) => {
			if (!first) return;
			if (paused) held = [...held.filter((h) => h.seq !== l.seq), l];
			else prepend([l]);
		});
	});
</script>

<h1>Live log</h1>
<ProblemList {problem} />
<p>
	{#if first}
		<button onclick={() => (paused ? resume() : (paused = true))}>{paused ? 'Resume' : 'Pause'}</button>
		{#if paused}<span>paused, {held.length} new lines</span>{/if}
	{:else}
		<button onclick={() => void load()}>Newest</button>
	{/if}
	{#if next !== undefined}<button onclick={() => void load(next)}>Older</button>{/if}
</p>
<table>
	<thead><tr><th>Time</th><th>Line</th></tr></thead>
	<tbody>
		{#each lines as l (l.seq)}
			<tr><td>{fmtTime(l.time, $mooring)}</td><td class="mono">{l.line}</td></tr>
		{/each}
	</tbody>
</table>

<style>
	.mono { font-family: ui-monospace, monospace; white-space: pre-wrap; }
</style>
