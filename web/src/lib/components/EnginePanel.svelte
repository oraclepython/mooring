<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, problemOf } from '../api/client';
	import { ENGINE_KIND_WORDS, ENGINE_STATUS_WORDS } from '../operationwords';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import DataTable from './DataTable.svelte';
	import type { components } from '../api/schema';

	// What DBOS has open or left over, read when shown and again when `changes` moves.
	let { changes }: { changes: number } = $props();

	const unread = 'DBOS could not be read, so it is not known whether anything is left over';
	let status = $state<components['schemas']['EngineStatus'] | null>(null);
	let failure = $state('');

	// One read at a time. A change during a read makes its answer old: it is
	// dropped and one more read follows, however many changes there were.
	let reading = false;
	let again = false;
	let gone = false;
	onDestroy(() => (gone = true));
	async function read() {
		if (reading) {
			again = true;
			return;
		}
		reading = true;
		do {
			again = false;
			const a = await api
				.GET('/v1/engine')
				.then(({ data, error, response }) => {
					const problem = problemOf(response, error);
					return problem || !data ? { status: null, failure: problem?.title ?? unread } : { status: data, failure: '' };
				})
				.catch(() => ({ status: null, failure: unread }));
			if (!again && !gone) ({ status, failure } = a);
		} while (again && !gone);
		reading = false;
	}
	$effect(() => {
		void changes;
		void read();
	});

	const at = (t: string) => fmtTime(t, $mooring);
	const columns = [
		{ key: 'what', label: 'What' },
		{ key: 'status', label: 'Status' },
		{ key: 'started', label: 'Started' }
	];
	const rows = $derived((status?.open ?? []).map((w) => ({ what: ENGINE_KIND_WORDS[w.kind], status: ENGINE_STATUS_WORDS[w.status], started: at(w.started) })));
	const troubled = $derived((status?.problems_total ?? 0) > 0);
</script>

{#if failure}
	<p class="warn" role="alert">{failure}</p>
{:else if status}
	{#if troubled}
		<div class="warn left" role="alert">
			<h2>Work is left over in DBOS</h2>
			<ul>
				{#each status.problems as p}
					<li>
						{ENGINE_KIND_WORDS[p.kind]}: {p.message} since {at(p.since)} ·
						{#if p.operation_known}<a href={`/operations/activity/${encodeURIComponent(p.operation)}`}>Open the operation</a>{:else}{p.operation}{/if}
					</li>
				{/each}
			</ul>
			{#if status.problems_total > status.problems.length}<p>and {status.problems_total - status.problems.length} more</p>{/if}
		</div>
	{/if}
	{#if status.open_total > 0}
		<details>
			<summary>Background work: {status.open_total} open{troubled ? '' : ', nothing left over'}. Checked {at(status.checked)}.</summary>
			<DataTable {columns} {rows} />
			{#if status.open_total > status.open.length}<p class="muted">and {status.open_total - status.open.length} more</p>{/if}
		</details>
	{:else if !troubled}
		<p class="muted">Background work: nothing open, nothing left over. Checked {at(status.checked)}.</p>
	{/if}
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); padding: 0.3rem 0.6rem; }
	.left h2 { margin: 0; font-size: 14px; }
	.left ul { margin: 4px 0; padding-left: 18px; }
	.left p { margin: 0; }
	details { margin: 6px 0 10px; }
	summary { color: var(--muted); cursor: pointer; }
</style>
